package vector_data

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"ai-chat-service/pkg/config"
	kvstoredb "ai-chat-service/pkg/db/kvstore"
)

// ChatRecord保存问题、Embedding向量和KVStore返回的相似度。
type ChatRecord struct {
	// Question是需要生成向量、参与相似度检索的用户问题。
	Question string

	// Vector保存Embedding服务返回的原始float32数组。
	// 生成后会以原始float32字节写入KVStore。
	Vector []float32

	// Score是KVStore VSEARCH返回的余弦相似度。
	Score float32
}

type IChatRecordsData interface {
	// EmbedData为记录生成文档向量并写入各自的Vector字段。
	EmbedData(ctx context.Context, list []*ChatRecord) error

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
	if !found {
		return nil, nil
	}
	return []*ChatRecord{{Question: questionMatch, Score: score}}, nil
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
