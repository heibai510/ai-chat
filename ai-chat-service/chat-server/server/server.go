package server

import (
	chat_context "ai-chat-service/chat-server/chat-context"
	"ai-chat-service/chat-server/data"
	metrics_bus "ai-chat-service/chat-server/metrics-bus"
	vector_data "ai-chat-service/chat-server/vector-data"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	"ai-chat-service/services/tokenizer"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/golang/protobuf/jsonpb"
	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
)

const (
	defaultCacheHitScoreThreshold float32 = 0.7
	responseObjectCache                   = "chat.completion.cache"
	responseObjectSystem                  = "chat.completion.system"
	responseObjectUsage                   = "chat.completion.usage"
)

// streamTokenUsage通过一个独立控制帧把本次请求的token统计传给后端。
// 控制帧不会作为聊天正文展示；缓存命中时TotalTokens为0，SavedTokens为预计节省量。
type streamTokenUsage struct {
	Source           string `json:"source"`
	PromptTokens     int    `json:"promptTokens"`
	CompletionTokens int    `json:"completionTokens"`
	TotalTokens      int    `json:"totalTokens"`
	SavedTokens      int    `json:"savedTokens"`
}

type chatService struct {
	proto.UnimplementedChatServer
	config     *config.Config
	log        log.ILogger
	data       data.IChatRecordsData
	vectorData vector_data.IChatRecordsData
	busMetrics *metrics_bus.BusMetrics
}

func NewChatService(data data.IChatRecordsData, vectorData vector_data.IChatRecordsData, config *config.Config, log log.ILogger, busMetrics *metrics_bus.BusMetrics) proto.ChatServer {
	return &chatService{config: config, log: log, data: data, vectorData: vectorData, busMetrics: busMetrics}
}

func (s *chatService) ChatCompletion(ctx context.Context, in *proto.ChatCompletionRequest) (*proto.ChatCompletionResponse, error) {
	answerCache := chat_context.NewReadContextCache()
	defer answerCache.Close()
	app := s.newApp(in)
	ok, msg, err := app.sensitive(in)
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	if !ok {
		return app.buildChatCompletionResponse(msg, responseObjectSystem), nil
	}
	if answer, hit := s.loadCachedAnswer(ctx, answerCache, in.Message); hit {
		return app.buildChatCompletionResponse(answer, responseObjectCache), nil
	}

	client := app.getOpenaiClient()
	req, tokens, currTokens, _, err := app.buildChatCompletionRequest(in, false)
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	resp, err := client.CreateChatCompletion(ctx, req)
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("大模型没有返回回答")
	}
	res := &proto.ChatCompletionResponse{}
	bytes, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	if err = jsonpb.UnmarshalString(string(bytes), res); err != nil {
		return nil, err
	}

	answer := resp.Choices[0].Message.Content
	go s.saveQuestionAnswerAndSemantic(in.Id, in.Message, answer)
	go func() {
		keywords := app.keywords(in)
		records := &data.ChatRecord{
			UserMsg:         in.Message,
			UserMsgTokens:   currTokens,
			UserMsgKeywords: keywords,
			AIMsg:           answer,
			AIMsgTokens:     resp.Usage.CompletionTokens,
			ReqTokens:       tokens,
			CreateAt:        time.Now().Unix(),
		}
		if err := s.data.Add(records); err != nil {
			s.log.Error(err)
		}
	}()
	return res, nil
}

func (s *chatService) ChatCompletionStream(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) error {
	answerCache := chat_context.NewReadContextCache()
	defer answerCache.Close()
	app := s.newApp(in)
	ok, msg, err := app.sensitive(in)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	if !ok {
		s.busMetrics.SensitiveQuestionsTotalCounter.Inc()
		return app.sendTextStream(stream, uuid.New().String(), msg, responseObjectSystem, streamTokenUsage{Source: "system"})
	}
	if answer, hit := s.loadCachedAnswer(stream.Context(), answerCache, in.Message); hit {
		usage := streamTokenUsage{Source: "cache"}
		promptTokens, completionTokens, tokenErr := app.estimateResponseTokens(in, answer)
		if tokenErr != nil {
			s.log.Error(fmt.Errorf("计算缓存节省token失败: %w", tokenErr))
		} else {
			usage.PromptTokens = promptTokens
			usage.CompletionTokens = completionTokens
			usage.SavedTokens = promptTokens + completionTokens
		}
		return app.sendTextStream(stream, uuid.New().String(), answer, responseObjectCache, usage)
	}

	client := app.getOpenaiClient()
	req, tokens, currTokens, _, err := app.buildChatCompletionRequest(in, true)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	chatStream, err := client.CreateChatCompletionStream(stream.Context(), req)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	defer chatStream.Close()

	completionContent := ""
	resultID := ""
	for {
		resp, err := chatStream.Recv()
		if err != nil && err != io.EOF {
			return err
		}
		if err == io.EOF {
			break
		}
		if resultID == "" {
			resultID = resp.ID
		}
		if len(resp.Choices) == 0 {
			continue
		}
		completionContent += resp.Choices[0].Delta.Content
		res := &proto.ChatCompletionStreamResponse{}
		bytes, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		if err = jsonpb.UnmarshalString(string(bytes), res); err != nil {
			return err
		}
		if err = stream.Send(res); err != nil {
			return err
		}
	}

	resultMessage := openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: completionContent}
	model := s.config.Chat.Model
	if in.ChatParam != nil && in.ChatParam.Model != "" {
		model = in.ChatParam.Model
	}
	resultTokens, err := tokenizer.GetTokens(&resultMessage, model)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	if resultID == "" {
		resultID = uuid.New().String()
	}
	if err := app.sendTokenUsage(stream, resultID, streamTokenUsage{
		Source:           "llm",
		PromptTokens:     tokens,
		CompletionTokens: resultTokens,
		TotalTokens:      tokens + resultTokens,
	}); err != nil {
		return err
	}

	go s.saveQuestionAnswerAndSemantic(in.Id, in.Message, completionContent)
	go func() {
		keywords := app.keywords(in)
		if len(keywords) > 0 {
			s.busMetrics.KeywordsQuestionsTotalCounter.Inc()
		}
		s.busMetrics.QuestionsTotalCounter.Inc()
		records := &data.ChatRecord{
			UserMsg:         in.Message,
			UserMsgTokens:   currTokens,
			UserMsgKeywords: keywords,
			AIMsg:           completionContent,
			AIMsgTokens:     resultTokens,
			ReqTokens:       tokens,
			CreateAt:        time.Now().Unix(),
		}
		if err := s.data.Add(records); err != nil {
			s.log.Error(err)
		}
	}()
	return nil
}

// loadCachedAnswer先通过配置的向量后端定位相似问题，超过0.7时从从库读取回答。
func (s *chatService) loadCachedAnswer(ctx context.Context, cache chat_context.ContextCache, question string) (string, bool) {
	threshold := s.config.SemanticSearch.ScoreThreshold
	if threshold <= 0 {
		threshold = defaultCacheHitScoreThreshold
	}
	if !s.config.SemanticSearch.Enabled {
		return "", false
	}
	matches, err := s.vectorData.QueryData(ctx, question)
	if err != nil {
		s.log.Error(fmt.Errorf("语义缓存查询失败: %w", err))
		return "", false
	}
	if len(matches) == 0 || matches[0] == nil || matches[0].Score <= threshold {
		return "", false
	}
	answer, found, err := cache.GetAnswer(matches[0].Question)
	if err != nil {
		s.log.Error(fmt.Errorf("读取KVStore问答缓存失败: %w", err))
		return "", false
	}
	if !found {
		return "", false
	}
	return answer, true
}

// saveQuestionAnswerAndSemantic先写回答、再写向量。
// 向量是可检索标志，因此从库不会先搜索到一个尚未同步回答的问题。
func (s *chatService) saveQuestionAnswerAndSemantic(pointID, question, answer string) {
	cache := chat_context.NewWriteContextCache()
	defer cache.Close()
	if !s.config.SemanticSearch.Enabled {
		if err := cache.SetAnswer(question, answer); err != nil {
			s.log.Error(fmt.Errorf("保存问题回答失败: %w", err))
		}
		return
	}
	if pointID == "" {
		pointID = uuid.New().String()
	}
	record := &vector_data.ChatRecord{ID: pointID, Question: question}
	if err := s.vectorData.EmbedData(context.Background(), []*vector_data.ChatRecord{record}); err != nil {
		s.log.Error(fmt.Errorf("生成问题向量失败: %w", err))
		return
	}
	if len(record.Vector) == 0 {
		s.log.Error(fmt.Errorf("生成问题向量失败: Embedding服务返回空向量"))
		return
	}
	if err := cache.SetAnswer(question, answer); err != nil {
		s.log.Error(fmt.Errorf("保存问题回答失败: %w", err))
		return
	}
	if err := cache.SetQuestionVector(question, encodeFloat32Vector(record.Vector)); err != nil {
		// 允许留下不可搜索的孤立回答；不能先暴露一个没有回答的向量。
		s.log.Error(fmt.Errorf("保存问题向量失败: %w", err))
		return
	}
	if err := s.vectorData.UpsertData(context.Background(), []*vector_data.ChatRecord{record}); err != nil {
		s.log.Error(fmt.Errorf("写入语义索引失败: %w", err))
	}
}

// encodeFloat32Vector按固定小端序把float32数组编码为原始字节。
// 不写入JSON、Base64或模型元数据，512维向量的结果固定为2048字节。
func encodeFloat32Vector(vector []float32) []byte {
	encoded := make([]byte, len(vector)*4)
	for index, value := range vector {
		binary.LittleEndian.PutUint32(encoded[index*4:], math.Float32bits(value))
	}
	return encoded
}

// estimateResponseTokens计算如果本次缓存请求改走大模型，预计会使用的输入和输出token。
func (a *app) estimateResponseTokens(in *proto.ChatCompletionRequest, answer string) (int, int, error) {
	_, promptTokens, _, _, err := a.buildChatCompletionRequest(in, true)
	if err != nil {
		return 0, 0, err
	}
	answerMessage := openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleAssistant,
		Content: answer,
	}
	completionTokens, err := tokenizer.GetTokens(&answerMessage, a.openaiConf.Model)
	if err != nil {
		return 0, 0, err
	}
	return promptTokens, completionTokens, nil
}

// sendTokenUsage发送仅供后端统计使用的控制帧，不把统计JSON混入回答正文。
func (a *app) sendTokenUsage(stream proto.Chat_ChatCompletionStreamServer, id string, usage streamTokenUsage) error {
	payload, err := json.Marshal(usage)
	if err != nil {
		return err
	}
	return stream.Send(a.buildChatCompletionStreamResponse(id, string(payload), "", responseObjectUsage))
}

// sendTextStream把缓存或系统文本包装成与大模型相同的流式响应，并在结尾发送统计控制帧。
func (a *app) sendTextStream(stream proto.Chat_ChatCompletionStreamServer, id, text, object string, usage streamTokenUsage) error {
	if err := stream.Send(a.buildChatCompletionStreamResponse(id, "", "", object)); err != nil {
		return err
	}
	for _, res := range a.buildChatCompletionStreamResponseList(id, text, object) {
		if err := stream.Send(res); err != nil {
			return err
		}
	}
	if err := stream.Send(a.buildChatCompletionStreamResponse(id, "", "stop", object)); err != nil {
		return err
	}
	return a.sendTokenUsage(stream, id, usage)
}
