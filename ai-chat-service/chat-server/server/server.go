package server

import (
	chat_context "ai-chat-service/chat-server/chat-context" //读写kvstore中的回答和向量
	metrics_bus "ai-chat-service/chat-server/metrics-bus"   //记录问题数，错误数，敏感问题数等指标
	vector_data "ai-chat-service/chat-server/vector-data"   //调用Embedding、执行KVStore的`VSEARCH`
	"ai-chat-service/pkg/config"                            //项目配置
	"ai-chat-service/pkg/log"                               //日志
	"ai-chat-service/proto"                                 //gRPC请求和响应类型
	"ai-chat-service/services/tokenizer"                    //统计token数
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"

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
	vectorData vector_data.IChatRecordsData
	busMetrics *metrics_bus.BusMetrics
	normalizer *semanticNormalizer
}

func NewChatService(vectorData vector_data.IChatRecordsData, config *config.Config, log log.ILogger, busMetrics *metrics_bus.BusMetrics) proto.ChatServer {
	return &chatService{
		config:     config,
		log:        log,
		vectorData: vectorData,
		busMetrics: busMetrics,
		normalizer: newSemanticNormalizer(config.SemanticNormalization),
	}
}

func (s *chatService) ChatCompletion(ctx context.Context, in *proto.ChatCompletionRequest) (*proto.ChatCompletionResponse, error) {
	answerCache := chat_context.NewReadContextCache()
	defer answerCache.Close()
	app := s.newApp()
	ok, msg, err := app.sensitive(in) //敏感词检测
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	if !ok { //如果命中敏感词，返回系统回答
		return app.buildChatCompletionResponse(msg, responseObjectSystem), nil
	}
	//查询语义缓存
	if answer, hit := s.loadCachedAnswer(ctx, answerCache, in.Message); hit {
		return app.buildChatCompletionResponse(answer, responseObjectCache), nil
	}

	client := app.getOpenaiClient() //调用大模型
	req, _, _, _, err := app.buildChatCompletionRequest(in, false)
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
	bytes, err := json.Marshal(resp) //OpenAI结构转Protobuf结构
	if err != nil {
		return nil, err
	}
	if err = jsonpb.UnmarshalString(string(bytes), res); err != nil {
		return nil, err
	}
	//异步保存回答和向量
	answer := resp.Choices[0].Message.Content
	go s.saveQuestionAnswerAndSemantic(in.Message, answer)
	return res, nil
}

// 网页聊天真正使用的核心接口
func (s *chatService) ChatCompletionStream(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) error {
	answerCache := chat_context.NewReadContextCache() //创建读缓存和请求环境
	defer answerCache.Close()
	app := s.newApp()
	ok, msg, err := app.sensitive(in) //敏感词检测
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	if !ok {
		s.busMetrics.SensitiveQuestionsTotalCounter.Inc()
		return app.sendTextStream(stream, uuid.New().String(), msg, responseObjectSystem, streamTokenUsage{Source: "system"})
	}
	//缓存命中分支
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
	//缓存未命中:构造大模型请求
	client := app.getOpenaiClient()
	req, tokens, _, _, err := app.buildChatCompletionRequest(in, true)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	//建立deepseek流式请求
	chatStream, err := client.CreateChatCompletionStream(stream.Context(), req)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	defer chatStream.Close()
	//读取deepseek流并转发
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
		if resultID == "" { //保存回答ID
			resultID = resp.ID
		}
		if len(resp.Choices) == 0 { //忽略没有choices的响应
			continue
		}
		completionContent += resp.Choices[0].Delta.Content
		res := &proto.ChatCompletionStreamResponse{} //OpenAI响应转Protobuf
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
	//计算大模型实际Token消耗
	resultMessage := openai.ChatCompletionMessage{Role: openai.ChatMessageRoleAssistant, Content: completionContent}
	model := s.config.Chat.Model
	//计算回答token
	resultTokens, err := tokenizer.GetTokens(&resultMessage, model)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	if resultID == "" {
		resultID = uuid.New().String()
	}
	if err := app.sendTokenUsage(stream, resultID, streamTokenUsage{ //发送token统计控制帧
		Source:           "llm",
		PromptTokens:     tokens,
		CompletionTokens: resultTokens,
		TotalTokens:      tokens + resultTokens,
	}); err != nil {
		return err
	}
	//回答完成后的两个后台任务  1.保存回答和向量   2.关键词统计
	go s.saveQuestionAnswerAndSemantic(in.Message, completionContent)
	go func() {
		keywords := app.keywords(in)
		if len(keywords) > 0 {
			s.busMetrics.KeywordsQuestionsTotalCounter.Inc()
		}
		s.busMetrics.QuestionsTotalCounter.Inc()
	}()
	return nil
}

// 向量后端查找相似问题，超过0.7时从从库读取回答。
func (s *chatService) loadCachedAnswer(ctx context.Context, cache chat_context.ContextCache, question string) (string, bool) {
	threshold := s.config.SemanticSearch.ScoreThreshold
	if threshold <= 0 {
		threshold = defaultCacheHitScoreThreshold
	}
	if !s.config.SemanticSearch.Enabled {
		return "", false
	}
	semanticQuestion := s.normalizer.Normalize(question)
	matches, err := s.vectorData.QueryData(ctx, semanticQuestion)
	if err != nil {
		s.log.Error(fmt.Errorf("语义缓存查询失败: %w", err))
		return "", false
	}
	if len(matches) == 0 || matches[0] == nil {
		s.log.InfoF("语义缓存无候选: original=%q normalized=%q",
			question, semanticQuestion)
		return "", false
	}
	candidate := matches[0]
	accepted := candidate.Score > threshold
	s.log.InfoF(
		"语义缓存候选: original=%q normalized=%q matched=%q score=%.4f threshold=%.4f accepted=%t",
		question, semanticQuestion, candidate.Question, candidate.Score, threshold, accepted,
	)
	if !accepted {
		return "", false
	}
	answer, found, err := cache.GetAnswer(candidate.Question)
	if err != nil {
		s.log.Error(fmt.Errorf("读取KVStore问答缓存失败: %w", err))
		return "", false
	}
	if !found {
		return "", false
	}
	return answer, true
}

// 保存问题、回答和向量
func (s *chatService) saveQuestionAnswerAndSemantic(question, answer string) {
	cache := chat_context.NewWriteContextCache()
	defer cache.Close()
	if !s.config.SemanticSearch.Enabled {
		if err := cache.SetAnswer(question, answer); err != nil {
			s.log.Error(fmt.Errorf("保存问题回答失败: %w", err))
		}
		return
	}
	semanticQuestion := s.normalizer.Normalize(question)
	record := &vector_data.ChatRecord{Question: semanticQuestion}
	if err := s.vectorData.EmbedData(context.Background(), []*vector_data.ChatRecord{record}); err != nil {
		s.log.Error(fmt.Errorf("生成问题向量失败: %w", err))
		return
	}
	if len(record.Vector) == 0 {
		s.log.Error(fmt.Errorf("生成问题向量失败: Embedding服务返回空向量"))
		return
	}
	if err := cache.SetAnswer(question, answer); err != nil { //先写回答
		s.log.Error(fmt.Errorf("保存问题回答失败: %w", err))
		return
	}
	if err := cache.SetQuestionVector(question, encodeFloat32Vector(record.Vector)); err != nil { //再写向量
		// 允许留下不可搜索的孤立回答；不能先暴露一个没有回答的向量。
		s.log.Error(fmt.Errorf("保存问题向量失败: %w", err))
		return
	}
}

// 向量编码
func encodeFloat32Vector(vector []float32) []byte {
	encoded := make([]byte, len(vector)*4)
	for index, value := range vector {
		binary.LittleEndian.PutUint32(encoded[index*4:], math.Float32bits(value))
	}
	return encoded
}

// 缓存命中时如何估算节省token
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

// 发送token控制帧
func (a *app) sendTokenUsage(stream proto.Chat_ChatCompletionStreamServer, id string, usage streamTokenUsage) error {
	payload, err := json.Marshal(usage)
	if err != nil {
		return err
	}
	return stream.Send(a.buildChatCompletionStreamResponse(id, string(payload), "", responseObjectUsage))
}

// 缓存回答如何模拟成流式响应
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
