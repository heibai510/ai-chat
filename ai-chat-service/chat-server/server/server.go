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
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/golang/protobuf/jsonpb"
	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
)

const (
	cacheHitScoreThreshold float32 = 0.7
	responseObjectCache            = "chat.completion.cache"
	responseObjectSystem           = "chat.completion.system"
)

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
	answerCache := chat_context.NewContextCache()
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
	answerCache := chat_context.NewContextCache()
	defer answerCache.Close()
	app := s.newApp(in)
	ok, msg, err := app.sensitive(in)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	if !ok {
		s.busMetrics.SensitiveQuestionsTotalCounter.Inc()
		return app.sendTextStream(stream, uuid.New().String(), msg, responseObjectSystem)
	}
	if answer, hit := s.loadCachedAnswer(stream.Context(), answerCache, in.Message); hit {
		return app.sendTextStream(stream, uuid.New().String(), answer, responseObjectCache)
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

// loadCachedAnswer先通过Qdrant定位相似问题，只有最高分严格大于0.7时才查KVStore。
func (s *chatService) loadCachedAnswer(ctx context.Context, cache chat_context.ContextCache, question string) (string, bool) {
	if !s.config.SemanticSearch.Enabled {
		return "", false
	}
	matches, err := s.vectorData.QueryData(ctx, question)
	if err != nil {
		s.log.Error(fmt.Errorf("语义缓存查询失败: %w", err))
		return "", false
	}
	if len(matches) == 0 || matches[0] == nil || matches[0].Score <= cacheHitScoreThreshold {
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

// saveQuestionAnswerAndSemantic先保存“问题原文 -> 回答纯文本”，再建立问题向量索引。
func (s *chatService) saveQuestionAnswerAndSemantic(pointID, question, answer string) {
	cache := chat_context.NewContextCache()
	defer cache.Close()
	if err := cache.SetAnswer(question, answer); err != nil {
		s.log.Error(fmt.Errorf("保存问题回答失败: %w", err))
		return
	}
	if !s.config.SemanticSearch.Enabled {
		return
	}
	if pointID == "" {
		pointID = uuid.New().String()
	}
	record := &vector_data.ChatRecord{ID: pointID, Question: question}
	if err := s.vectorData.UpsertData(context.Background(), []*vector_data.ChatRecord{record}); err != nil {
		s.log.Error(fmt.Errorf("写入语义索引失败: %w", err))
	}
}

// sendTextStream把缓存或系统文本包装成与大模型相同的流式响应。
func (a *app) sendTextStream(stream proto.Chat_ChatCompletionStreamServer, id, text, object string) error {
	if err := stream.Send(a.buildChatCompletionStreamResponse(id, "", "", object)); err != nil {
		return err
	}
	for _, res := range a.buildChatCompletionStreamResponseList(id, text, object) {
		if err := stream.Send(res); err != nil {
			return err
		}
	}
	return stream.Send(a.buildChatCompletionStreamResponse(id, "", "stop", object))
}
