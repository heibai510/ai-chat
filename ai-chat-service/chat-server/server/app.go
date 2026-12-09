package server

import (
	"ai-chat-service/pkg/config"
	"ai-chat-service/pkg/log"
	"ai-chat-service/proto"
	"ai-chat-service/services"
	keywords_filter "ai-chat-service/services/keywords-filter"
	keywords_proto "ai-chat-service/services/keywords-filter/proto"
	"context"
	"time"

	"github.com/google/uuid"
)

const responseModel = "cached-api"

// app只保留AI-chat自己的敏感词检查和前端协议封装，不再持有LLM配置。
type app struct {
	log log.ILogger
}

func (s *chatService) newApp() *app {
	return &app{log: s.log}
}

func (a *app) buildChatCompletionResponse(msg, object string) *proto.ChatCompletionResponse {
	if object == "" {
		object = "chat.completion"
	}
	return &proto.ChatCompletionResponse{
		Id:      uuid.New().String(),
		Object:  object,
		Created: time.Now().Unix(),
		Model:   responseModel,
		Choices: []*proto.ChatCompletionChoice{{
			Message:      &proto.ChatCompletionMessage{Role: "assistant", Content: msg},
			FinishReason: "stop",
		}},
		Usage: &proto.Usage{},
	}
}

func (a *app) buildChatCompletionStreamResponse(id, delta, finishReason, object string) *proto.ChatCompletionStreamResponse {
	if object == "" {
		object = "chat.completion.chunk"
	}
	return &proto.ChatCompletionStreamResponse{
		Id:      id,
		Object:  object,
		Created: time.Now().Unix(),
		Model:   responseModel,
		Choices: []*proto.ChatCompletionStreamChoice{{
			Delta:        &proto.ChatCompletionStreamChoiceDelta{Content: delta, Role: "assistant"},
			FinishReason: finishReason,
		}},
	}
}

func (a *app) buildChatCompletionStreamResponseList(id, msg, object string) []*proto.ChatCompletionStreamResponse {
	list := make([]*proto.ChatCompletionStreamResponse, 0, len([]rune(msg)))
	for _, delta := range msg {
		list = append(list, a.buildChatCompletionStreamResponse(id, string(delta), "", object))
	}
	return list
}

func (a *app) sensitive(in *proto.ChatCompletionRequest) (ok bool, msg string, err error) {
	pool := keywords_filter.GetSensitiveClientPool()
	conn := pool.Get()
	defer pool.Put(conn)
	accessToken := config.GetConfig().DependOn.Sensitive.AccessToken
	client := keywords_proto.NewFilterClient(conn)
	ctx := services.AppendBearerTokenToContext(context.Background(), accessToken)
	res, err := client.Validate(ctx, &keywords_proto.FilterReq{Text: in.Message})
	if err != nil {
		a.log.Error(err)
		return false, "", err
	}
	if !res.Ok {
		return false, "触发到了知识盲区，请换个问题再问", nil
	}
	return true, "", nil
}
