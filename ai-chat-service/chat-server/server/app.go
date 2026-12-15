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
	"unicode/utf8"

	"github.com/google/uuid"
)

const maxDeltaBytes = 64
const maxDeltaWait = 50 * time.Millisecond

type textBatch struct {
	pending  string
	timer    *time.Timer
	deadline <-chan time.Time
}

func (b *textBatch) stop() {
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
		b.deadline = nil
	}
}

func (b *textBatch) flush(send func(string) error) error {
	b.stop()
	if b.pending == "" {
		return nil
	}
	text := b.pending
	b.pending = ""
	return send(text)
}

// 按 UTF-8 字节数切分。计时从首个待发字符开始，后续增量不重置计时。
func (b *textBatch) add(text string, send func(string) error) error {
	for len(text) > 0 {
		n := maxDeltaBytes - len(b.pending)
		if n > len(text) {
			n = len(text)
		}
		for n > 0 && n < len(text) && !utf8.RuneStart(text[n]) {
			n--
		}
		b.pending += text[:n]
		text = text[n:]
		if len(text) > 0 || len(b.pending) == maxDeltaBytes {
			if err := b.flush(send); err != nil {
				return err
			}
		} else if b.timer == nil {
			b.timer = time.NewTimer(maxDeltaWait)
			b.deadline = b.timer.C
		}
	}
	return nil
}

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
