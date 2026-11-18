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
	"github.com/golang/protobuf/jsonpb"
	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
	"io"
	"strings"
	"time"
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
	return &chatService{
		config:     config,
		log:        log,
		data:       data,
		vectorData: vectorData,
		busMetrics: busMetrics,
	}
}

func (s *chatService) ChatCompletion(ctx context.Context, in *proto.ChatCompletionRequest) (*proto.ChatCompletionResponse, error) {
	contextCache := chat_context.NewContextCache()
	defer contextCache.Close()

	app := s.newApp(in, contextCache)
	//敏感词过滤
	ok, msg, err := app.sensitive(in)
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	if !ok {
		res := app.buildChatCompletionResponse(msg)
		return res, nil
	}

	// 语义检索失败时只记录日志，不影响正常AI回答。
	semanticReference := s.loadSemanticReference(
		ctx,
		contextCache,
		in.Message,
	)

	client := app.getOpenaiClient()
	req, tokens, currTokens, currMessage, err :=
		app.buildChatCompletionRequest(in, false, semanticReference)
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	resp, err := client.CreateChatCompletion(ctx, req)
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	res := &proto.ChatCompletionResponse{}
	bytes, err := json.Marshal(resp)
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	err = jsonpb.UnmarshalString(string(bytes), res)
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	reqContext := &chat_context.ChatMessage{
		ID:      in.Id,
		PID:     in.Pid,
		Message: currMessage,
		Tokens:  currTokens,
	}
	resContext := &chat_context.ChatMessage{
		ID:      resp.ID,
		PID:     reqContext.ID,
		Message: resp.Choices[0].Message,
		Tokens:  resp.Usage.CompletionTokens,
	}
	go s.saveContextAndSemantic(reqContext, resContext, in.Message)

	go func() {
		keywords := app.keywords(in)
		records := &data.ChatRecord{
			UserMsg:         in.Message,
			UserMsgTokens:   currTokens,
			UserMsgKeywords: keywords,
			AIMsg:           resp.Choices[0].Message.Content,
			AIMsgTokens:     resp.Usage.CompletionTokens,
			ReqTokens:       tokens,
			CreateAt:        time.Now().Unix(),
		}
		err := s.data.Add(records)
		if err != nil {
			s.log.Error(err)
		}
	}()
	return res, err
}
func (s *chatService) ChatCompletionStream(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) error {
	contextCache := chat_context.NewContextCache()
	defer contextCache.Close()

	app := s.newApp(in, contextCache)
	//敏感词过滤
	ok, msg, err := app.sensitive(in)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		s.log.Error(err)
		return err
	}
	if !ok {
		s.busMetrics.SensitiveQuestionsTotalCounter.Inc()
		resId := uuid.New().String()
		startRes := app.buildChatCompletionStreamResponse(resId, "", "")
		endRes := app.buildChatCompletionStreamResponse(resId, "", "stop")
		err = stream.Send(startRes)
		if err != nil {
			s.log.Error(err)
			return err
		}
		resList := app.buildChatCompletionStreamResponseList(resId, msg)
		for _, res := range resList {
			err = stream.Send(res)
			if err != nil {
				s.log.Error(err)
				return err
			}
		}
		err = stream.Send(endRes)
		if err != nil {
			s.log.Error(err)
			return err
		}
		return nil
	}

	// 语义检索只提供参考资料，命中后仍然调用真实AI。
	semanticReference := s.loadSemanticReference(
		stream.Context(),
		contextCache,
		in.Message,
	)

	client := app.getOpenaiClient()

	req, tokens, currTokens, currMessage, err :=
		app.buildChatCompletionRequest(in, true, semanticReference)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		s.log.Error(err)
		return err
	}

	chatStream, err := client.CreateChatCompletionStream(stream.Context(), req)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		s.log.Error(err)
		return err
	}
	defer chatStream.Close()
	completionContent := ""
	resultID := ""
	for {
		resp, err := chatStream.Recv()
		if err != nil && err != io.EOF {
			s.log.Error(err)
			return err
		}
		if err == io.EOF {
			break
		}
		if resultID == "" {
			resultID = resp.ID
		}
		completionContent += resp.Choices[0].Delta.Content
		res := &proto.ChatCompletionStreamResponse{}
		bytes, err := json.Marshal(resp)
		if err != nil {
			s.log.Error(err)
			return err
		}
		err = jsonpb.UnmarshalString(string(bytes), res)
		if err != nil {
			s.log.Error(err)
			return err
		}
		err = stream.Send(res)
		if err != nil {
			s.log.Error(err)
			return err
		}
	}
	resultMessage := openai.ChatCompletionMessage{
		Role:    openai.ChatMessageRoleAssistant,
		Content: completionContent,
	}
	model := s.config.Chat.Model
	if in.ChatParam != nil && in.ChatParam.Model != "" {
		model = in.ChatParam.Model
	}
	resultTokens, err := tokenizer.GetTokens(&resultMessage, model)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		s.log.Error(err)
		return err
	}

	if resultID == "" {
		// 少数兼容接口可能不返回流式响应ID，生成本地ID避免空KV键。
		resultID = uuid.New().String()
	}
	reqContext := &chat_context.ChatMessage{
		ID:      in.Id,
		PID:     in.Pid,
		Message: currMessage,
		Tokens:  currTokens,
	}
	resContext := &chat_context.ChatMessage{
		ID:      resultID,
		PID:     reqContext.ID,
		Message: resultMessage,
		Tokens:  resultTokens,
	}
	go s.saveContextAndSemantic(reqContext, resContext, in.Message)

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
		err := s.data.Add(records)
		if err != nil {
			s.log.Error(err)
		}
	}()
	return nil
}

// loadSemanticReference执行全局语义检索。
// Qdrant只保存向量与answer_id，回答正文仍然以KVStore中的记录为准。
func (s *chatService) loadSemanticReference(
	ctx context.Context,
	cache chat_context.ContextCache,
	question string,
) string {
	if !s.config.SemanticSearch.Enabled {
		return ""
	}

	matches, err := s.vectorData.QueryData(ctx, question)
	if err != nil {
		// 语义检索属于增强功能，失败不能阻止本次AI请求。
		s.log.Error(fmt.Errorf("语义检索失败: %w", err))
		return ""
	}

	var builder strings.Builder
	validCount := 0
	for _, match := range matches {
		if match == nil || match.AnswerID == "" {
			continue
		}

		answerMessage, err := cache.Get(match.AnswerID)
		if err != nil {
			s.log.Error(fmt.Errorf(
				"读取历史回答失败 answer_id=%s: %w",
				match.AnswerID,
				err,
			))
			continue
		}
		if answerMessage == nil || answerMessage.Message.Content == "" {
			// Qdrant与KVStore可能短暂不一致，丢弃无正文的候选。
			continue
		}

		validCount++
		fmt.Fprintf(
			&builder,
			"[历史问答%d，相似度 %.4f]\n问题：%s\n回答：%s\n\n",
			validCount,
			match.Score,
			match.Question,
			answerMessage.Message.Content,
		)
	}

	reference := builder.String()
	maxChars := s.config.SemanticSearch.MaxReferenceChars
	if maxChars > 0 {
		runes := []rune(reference)
		if len(runes) > maxChars {
			reference = string(runes[:maxChars])
		}
	}
	return reference
}

// saveContextAndSemantic先把问题和回答写入KVStore，再创建Qdrant索引。
// 这样Qdrant不会指向一个尚未存在的answer_id。
func (s *chatService) saveContextAndSemantic(
	requestMessage *chat_context.ChatMessage,
	answerMessage *chat_context.ChatMessage,
	question string,
) {
	cache := chat_context.NewContextCache()
	defer cache.Close()

	if err := cache.Set(
		requestMessage.ID,
		requestMessage,
		s.config.Chat.ContextTTL,
	); err != nil {
		s.log.Error(fmt.Errorf("保存用户问题失败: %w", err))
		return
	}

	if err := cache.Set(
		answerMessage.ID,
		answerMessage,
		s.config.Chat.ContextTTL,
	); err != nil {
		s.log.Error(fmt.Errorf("保存AI回答失败: %w", err))
		return
	}

	if !s.config.SemanticSearch.Enabled {
		return
	}

	record := &vector_data.ChatRecord{
		ID:       requestMessage.ID,
		Question: question,
		AnswerID: answerMessage.ID,
	}
	if err := s.vectorData.UpsertData(
		context.Background(),
		[]*vector_data.ChatRecord{record},
	); err != nil {
		// 正文已经保存，索引失败只记录日志，不影响客户端结果。
		s.log.Error(fmt.Errorf("写入语义索引失败: %w", err))
	}
}
