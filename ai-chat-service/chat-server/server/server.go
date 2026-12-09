package server

import (
	metrics_bus "ai-chat-service/chat-server/metrics-bus"
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	cached_api "ai-chat-service/services/cached-api"
	cached_proto "cached-api/proto"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
)

const (
	responseObjectCache  = "chat.completion.cache"
	responseObjectSystem = "chat.completion.system"
	responseObjectUsage  = "chat.completion.usage"
)

// streamTokenUsage通过独立控制帧把本次请求的Token统计传给Backend。
type streamTokenUsage struct {
	Source           string `json:"source"`
	PromptTokens     int    `json:"promptTokens"`
	CompletionTokens int    `json:"completionTokens"`
	TotalTokens      int    `json:"totalTokens"`
	SavedTokens      int    `json:"savedTokens"`
}

type chatService struct {
	proto.UnimplementedChatServer
	log          log.ILogger
	busMetrics   *metrics_bus.BusMetrics
	normalizer   *semanticNormalizer
	answerClient *cached_api.Client
}

func NewChatService(conf *config.Config, logger log.ILogger, busMetrics *metrics_bus.BusMetrics, answerClient *cached_api.Client) proto.ChatServer {
	return &chatService{
		log:          logger,
		busMetrics:   busMetrics,
		normalizer:   newSemanticNormalizer(conf.SemanticNormalization),
		answerClient: answerClient,
	}
}

func (s *chatService) ChatCompletion(ctx context.Context, in *proto.ChatCompletionRequest) (*proto.ChatCompletionResponse, error) {
	app := s.newApp()
	ok, msg, err := app.sensitive(in)
	if err != nil {
		s.log.Error(err)
		return nil, err
	}
	if !ok {
		return app.buildChatCompletionResponse(msg, responseObjectSystem), nil
	}
	return s.chatCompletionRemote(ctx, in)
}

// ChatCompletionStream是网页聊天使用的核心接口。
// 敏感词通过后只有cached-api一条回答路径，不再执行本地缓存或LLM回退。
func (s *chatService) ChatCompletionStream(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) error {
	app := s.newApp()
	ok, msg, err := app.sensitive(in)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	if !ok {
		s.busMetrics.SensitiveQuestionsTotalCounter.Inc()
		return app.sendTextStream(stream, uuid.NewString(), msg, responseObjectSystem, streamTokenUsage{Source: "system"})
	}
	return s.chatCompletionStreamRemote(in, stream)
}

// chatCompletionRemote把cached-api事件还原为现有Backend兼容的非流式响应。
func (s *chatService) chatCompletionRemote(ctx context.Context, in *proto.ChatCompletionRequest) (*proto.ChatCompletionResponse, error) {
	requestID := uuid.NewString()
	remote, err := s.answerClient.AnswerStream(ctx, requestID, "", in.Message, s.normalizer.Normalize(in.Message))
	if err != nil {
		return nil, err
	}
	var content strings.Builder
	object := "chat.completion"
	usage := &proto.Usage{}
	for {
		event, recvErr := remote.Recv()
		if recvErr == io.EOF {
			return nil, fmt.Errorf("cached-api流结束前没有DONE事件")
		}
		if recvErr != nil {
			return nil, recvErr
		}
		switch event.GetType() {
		case cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_CONTENT:
			content.WriteString(event.GetContent())
			if event.GetSource() == cached_proto.AnswerSource_ANSWER_SOURCE_CACHE {
				object = responseObjectCache
			}
		case cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_USAGE:
			if value := event.GetUsage(); value != nil {
				usage.PromptTokens = value.PromptTokens
				usage.CompletionTokens = value.CompletionTokens
				usage.TotalTokens = value.TotalTokens
			}
		case cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_ERROR:
			if value := event.GetError(); value != nil {
				return nil, fmt.Errorf("cached-api[%s/%s]: %s", value.Stage, value.Code, value.Message)
			}
			return nil, fmt.Errorf("cached-api返回空错误")
		case cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_DONE:
			response := s.newApp().buildChatCompletionResponse(content.String(), object)
			response.Usage = usage
			return response, nil
		}
	}
}

// chatCompletionStreamRemote把cached-api事件逐帧翻译为现有网页协议。
func (s *chatService) chatCompletionStreamRemote(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) error {
	requestID := uuid.NewString()
	remote, err := s.answerClient.AnswerStream(stream.Context(), requestID, "", in.Message, s.normalizer.Normalize(in.Message))
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	object := "chat.completion.chunk"
	sentStart := false
	for {
		event, recvErr := remote.Recv()
		if recvErr == io.EOF {
			return fmt.Errorf("cached-api流结束前没有DONE事件")
		}
		if recvErr != nil {
			return recvErr
		}
		if event.GetSource() == cached_proto.AnswerSource_ANSWER_SOURCE_CACHE {
			object = responseObjectCache
		}
		switch event.GetType() {
		case cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_CONTENT:
			if !sentStart {
				if err := stream.Send(s.newApp().buildChatCompletionStreamResponse(requestID, "", "", object)); err != nil {
					return err
				}
				sentStart = true
			}
			if err := stream.Send(s.newApp().buildChatCompletionStreamResponse(requestID, event.GetContent(), "", object)); err != nil {
				return err
			}
		case cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_USAGE:
			value := event.GetUsage()
			if value == nil {
				continue
			}
			if err := s.newApp().sendTokenUsage(stream, requestID, streamTokenUsage{
				Source:           sourceName(event.GetSource()),
				PromptTokens:     int(value.PromptTokens),
				CompletionTokens: int(value.CompletionTokens),
				TotalTokens:      int(value.TotalTokens),
				SavedTokens:      int(value.SavedTokens),
			}); err != nil {
				return err
			}
		case cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_ERROR:
			value := event.GetError()
			if value != nil {
				return fmt.Errorf("cached-api[%s/%s]: %s", value.Stage, value.Code, value.Message)
			}
			return fmt.Errorf("cached-api返回空错误")
		case cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_DONE:
			if !sentStart {
				if err := stream.Send(s.newApp().buildChatCompletionStreamResponse(requestID, "", "", object)); err != nil {
					return err
				}
			}
			if event.GetSource() != cached_proto.AnswerSource_ANSWER_SOURCE_NONE {
				s.busMetrics.QuestionsTotalCounter.Inc()
			}
			return stream.Send(s.newApp().buildChatCompletionStreamResponse(requestID, "", "stop", object))
		}
	}
}

func sourceName(source cached_proto.AnswerSource) string {
	switch source {
	case cached_proto.AnswerSource_ANSWER_SOURCE_CACHE:
		return "cache"
	case cached_proto.AnswerSource_ANSWER_SOURCE_LLM:
		return "llm"
	default:
		return "none"
	}
}

func (a *app) sendTokenUsage(stream proto.Chat_ChatCompletionStreamServer, id string, usage streamTokenUsage) error {
	payload, err := json.Marshal(usage)
	if err != nil {
		return err
	}
	return stream.Send(a.buildChatCompletionStreamResponse(id, string(payload), "", responseObjectUsage))
}

func (a *app) sendTextStream(stream proto.Chat_ChatCompletionStreamServer, id, text, object string, usage streamTokenUsage) error {
	if err := stream.Send(a.buildChatCompletionStreamResponse(id, "", "", object)); err != nil {
		return err
	}
	for _, response := range a.buildChatCompletionStreamResponseList(id, text, object) {
		if err := stream.Send(response); err != nil {
			return err
		}
	}
	if err := stream.Send(a.buildChatCompletionStreamResponse(id, "", "stop", object)); err != nil {
		return err
	}
	return a.sendTokenUsage(stream, id, usage)
}
