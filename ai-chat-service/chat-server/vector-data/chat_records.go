package vector_data

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	stdlog "log"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ai-chat-service/pkg/config"
	kvstoredb "ai-chat-service/pkg/db/kvstore"
)

// ChatRecord既用于写入Qdrant，也用于返回语义检索结果。
type ChatRecord struct {
	// ID是Qdrant point ID，写入时使用用户问题的消息UUID。
	ID string

	// Question是需要生成向量、参与相似度检索的用户问题。
	Question string

	// Vector保存Embedding服务返回的原始float32数组。
	// 同一份数据会分别写入KVStore和Qdrant，避免重复请求Embedding服务。
	Vector []float32

	// Score是Qdrant返回的余弦相似度。
	Score float32
}

type IChatRecordsData interface {
	// EmbedData为记录生成文档向量并写入各自的Vector字段。
	EmbedData(ctx context.Context, list []*ChatRecord) error

	// UpsertData生成问题向量并写入Qdrant。
	UpsertData(ctx context.Context, list []*ChatRecord) error

	// QueryData生成查询向量并返回最相似的历史问题。
	QueryData(ctx context.Context, question string) ([]*ChatRecord, error)
}

type chatRecordsData struct {
	config      *config.Config
	client      *http.Client
	kvstorePool *kvstoredb.Pool
}

type embeddingRequest struct {
	Texts []string `json:"texts"`
	Type  string   `json:"type"`
}

type embeddingResponse struct {
	Model     string      `json:"model"`
	Dimension int         `json:"dimension"`
	Count     int         `json:"count"`
	Vectors   [][]float32 `json:"vectors"`
}

type qdrantPoint struct {
	ID      string            `json:"id"`
	Vector  []float32         `json:"vector"`
	Payload map[string]string `json:"payload"`
}

type qdrantUpsertRequest struct {
	Points []qdrantPoint `json:"points"`
}

type qdrantQueryRequest struct {
	Query          []float32 `json:"query"`
	Limit          int       `json:"limit"`
	WithPayload    bool      `json:"with_payload"`
	ScoreThreshold float32   `json:"score_threshold,omitempty"`
}

type qdrantQueryResponse struct {
	Result struct {
		Points []struct {
			ID      json.RawMessage `json:"id"`
			Score   float32         `json:"score"`
			Payload struct {
				Question string `json:"question"`
			} `json:"payload"`
		} `json:"points"`
	} `json:"result"`
}

func NewChatRecordsData(cnf *config.Config, kvstorePool *kvstoredb.Pool) IChatRecordsData {
	return &chatRecordsData{
		config:      cnf,
		kvstorePool: kvstorePool,
		client: &http.Client{
			// 具体阶段仍使用配置中的context超时。
			// 这里作为最终保护，防止连接永久挂起。
			Timeout: 10 * time.Second,
		},
	}
}

func (data *chatRecordsData) UpsertData(
	ctx context.Context,
	list []*ChatRecord,
) error {
	if !data.config.SemanticSearch.Enabled || len(list) == 0 {
		return nil
	}
	backend := strings.ToLower(strings.TrimSpace(data.config.SemanticSearch.Backend))
	if backend == "kvstore" && !data.config.SemanticSearch.ShadowQdrant {
		// 向量已经通过SET qa:vector:*写入KVStore，无需再次写远端索引。
		return nil
	}

	validRecords := make([]*ChatRecord, 0, len(list))

	for _, record := range list {
		if record == nil ||
			strings.TrimSpace(record.ID) == "" ||
			strings.TrimSpace(record.Question) == "" {
			continue
		}

		validRecords = append(validRecords, record)
	}

	if len(validRecords) == 0 {
		return nil
	}

	for _, record := range validRecords {
		if len(record.Vector) == 0 {
			if err := data.EmbedData(ctx, validRecords); err != nil {
				return err
			}
			break
		}
	}

	points := make([]qdrantPoint, 0, len(validRecords))
	for _, record := range validRecords {
		points = append(points, qdrantPoint{
			ID:     record.ID,
			Vector: record.Vector,
			Payload: map[string]string{
				"question":        record.Question,
				"embedding_model": data.config.Embedding.Model,
			},
		})
	}

	requestBody := qdrantUpsertRequest{Points: points}
	requestURL := fmt.Sprintf(
		"%s/collections/%s/points?wait=true",
		strings.TrimRight(data.config.SemanticSearch.QdrantURL, "/"),
		url.PathEscape(data.config.SemanticSearch.Collection),
	)

	qdrantCtx, cancel := context.WithTimeout(
		ctx,
		configuredDuration(data.config.SemanticSearch.TimeoutMs, time.Second),
	)
	defer cancel()

	if err := data.doJSON(
		qdrantCtx,
		http.MethodPut,
		requestURL,
		requestBody,
		nil,
	); err != nil {
		return fmt.Errorf("写入Qdrant失败: %w", err)
	}

	return nil
}

func (data *chatRecordsData) EmbedData(
	ctx context.Context,
	list []*ChatRecord,
) error {
	texts := make([]string, 0, len(list))
	validRecords := make([]*ChatRecord, 0, len(list))

	for _, record := range list {
		if record == nil || strings.TrimSpace(record.Question) == "" {
			continue
		}
		validRecords = append(validRecords, record)
		texts = append(texts, record.Question)
	}
	if len(validRecords) == 0 {
		return nil
	}

	vectors, err := data.embed(ctx, texts, "document")
	if err != nil {
		return fmt.Errorf("生成文档向量失败: %w", err)
	}
	if len(vectors) != len(validRecords) {
		return fmt.Errorf("向量数量不匹配: records=%d vectors=%d",
			len(validRecords), len(vectors))
	}
	for index := range validRecords {
		validRecords[index].Vector = vectors[index]
	}
	return nil
}

func (data *chatRecordsData) QueryData(
	ctx context.Context,
	question string,
) ([]*ChatRecord, error) {
	if !data.config.SemanticSearch.Enabled ||
		strings.TrimSpace(question) == "" {
		return nil, nil
	}

	vectors, err := data.embed(ctx, []string{question}, "query")
	if err != nil {
		return nil, fmt.Errorf("生成查询向量失败: %w", err)
	}

	if len(vectors) != 1 {
		return nil, fmt.Errorf("Embedding服务没有返回查询向量")
	}

	backend := strings.ToLower(strings.TrimSpace(data.config.SemanticSearch.Backend))
	if backend == "" {
		backend = "qdrant"
	}
	if backend == "kvstore" {
		if data.kvstorePool == nil {
			return nil, fmt.Errorf("KVStore语义检索未初始化从库连接池")
		}
		questionMatch, score, found, searchErr := data.kvstorePool.VectorSearch(
			ctx,
			encodeFloat32Vector(vectors[0]),
		)
		if searchErr != nil {
			return nil, fmt.Errorf("查询KVStore向量索引失败: %w", searchErr)
		}
		records := make([]*ChatRecord, 0, 1)
		if found {
			records = append(records, &ChatRecord{
				Question: questionMatch,
				Score:    score,
			})
		}
		if data.config.SemanticSearch.ShadowQdrant {
			shadow, shadowErr := data.queryQdrant(ctx, vectors[0])
			if shadowErr != nil {
				stdlog.Printf("[SEMANTIC-SHADOW] Qdrant查询失败: %v", shadowErr)
			} else {
				var kvQuestion, qdrantQuestion string
				var kvScore, qdrantScore float32
				if len(records) != 0 {
					kvQuestion, kvScore = records[0].Question, records[0].Score
				}
				if len(shadow) != 0 {
					qdrantQuestion, qdrantScore = shadow[0].Question, shadow[0].Score
				}
				stdlog.Printf(
					"[SEMANTIC-SHADOW] kvstore_question=%q kvstore_score=%.6f qdrant_question=%q qdrant_score=%.6f same=%t",
					kvQuestion, kvScore, qdrantQuestion, qdrantScore,
					kvQuestion != "" && kvQuestion == qdrantQuestion,
				)
			}
		}
		return records, nil
	}
	return data.queryQdrant(ctx, vectors[0])
}

func (data *chatRecordsData) queryQdrant(
	ctx context.Context,
	queryVector []float32,
) ([]*ChatRecord, error) {
	topK := data.config.SemanticSearch.TopK
	if topK <= 0 {
		topK = 3
	}

	requestBody := qdrantQueryRequest{
		Query:       queryVector,
		Limit:       topK,
		WithPayload: true,
	}

	requestURL := fmt.Sprintf(
		"%s/collections/%s/points/query",
		strings.TrimRight(data.config.SemanticSearch.QdrantURL, "/"),
		url.PathEscape(data.config.SemanticSearch.Collection),
	)

	qdrantCtx, cancel := context.WithTimeout(
		ctx,
		configuredDuration(data.config.SemanticSearch.TimeoutMs, time.Second),
	)
	defer cancel()

	var response qdrantQueryResponse
	if err := data.doJSON(
		qdrantCtx,
		http.MethodPost,
		requestURL,
		requestBody,
		&response,
	); err != nil {
		return nil, fmt.Errorf("查询Qdrant失败: %w", err)
	}

	records := make([]*ChatRecord, 0, len(response.Result.Points))
	for _, point := range response.Result.Points {
		if point.Payload.Question == "" {
			continue
		}

		records = append(records, &ChatRecord{
			Question: point.Payload.Question,
			Score:    point.Score,
		})
	}

	return records, nil
}

func encodeFloat32Vector(vector []float32) []byte {
	encoded := make([]byte, len(vector)*4)
	for index, value := range vector {
		binary.LittleEndian.PutUint32(encoded[index*4:], math.Float32bits(value))
	}
	return encoded
}

func (data *chatRecordsData) embed(
	ctx context.Context,
	texts []string,
	embeddingType string,
) ([][]float32, error) {
	requestBody := embeddingRequest{
		Texts: texts,
		Type:  embeddingType,
	}

	requestURL := strings.TrimRight(data.config.Embedding.URL, "/") + "/embed"

	embeddingCtx, cancel := context.WithTimeout(
		ctx,
		configuredDuration(data.config.Embedding.TimeoutMs, 3*time.Second),
	)
	defer cancel()

	var response embeddingResponse
	if err := data.doJSON(
		embeddingCtx,
		http.MethodPost,
		requestURL,
		requestBody,
		&response,
	); err != nil {
		return nil, err
	}

	if response.Count != len(texts) ||
		len(response.Vectors) != len(texts) {
		return nil, fmt.Errorf(
			"Embedding响应数量不匹配: request=%d response=%d",
			len(texts),
			len(response.Vectors),
		)
	}

	expectedDimension := data.config.Embedding.Dimension
	if expectedDimension > 0 {
		for index, vector := range response.Vectors {
			if len(vector) != expectedDimension {
				return nil, fmt.Errorf(
					"第%d个向量维度错误: expected=%d actual=%d",
					index,
					expectedDimension,
					len(vector),
				)
			}
		}
	}

	return response.Vectors, nil
}

func (data *chatRecordsData) doJSON(
	ctx context.Context,
	method string,
	requestURL string,
	requestValue interface{},
	responseValue interface{},
) error {
	body, err := json.Marshal(requestValue)
	if err != nil {
		return err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		method,
		requestURL,
		bytes.NewReader(body),
	)
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := data.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		errorBody, _ := io.ReadAll(io.LimitReader(response.Body, 16*1024))
		return fmt.Errorf(
			"HTTP状态码=%d 响应=%s",
			response.StatusCode,
			strings.TrimSpace(string(errorBody)),
		)
	}

	if responseValue == nil {
		_, _ = io.Copy(io.Discard, response.Body)
		return nil
	}

	decoder := json.NewDecoder(
		io.LimitReader(response.Body, 16*1024*1024),
	)
	if err := decoder.Decode(responseValue); err != nil {
		return err
	}

	return nil
}

func configuredDuration(milliseconds int, defaultValue time.Duration) time.Duration {
	if milliseconds <= 0 {
		return defaultValue
	}
	return time.Duration(milliseconds) * time.Millisecond
}
