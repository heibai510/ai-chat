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
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/metadata"
	"io"
	"os"
	"strings"
	"time"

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

var streamLog = func() *logrus.Logger {
	l := logrus.New()
	l.SetOutput(os.Stdout)
	l.SetFormatter(&logrus.TextFormatter{
		DisableColors:   true,
		FullTimestamp:   true,
		TimestampFormat: "2006-01-02T15:04:05.000Z07:00",
		FieldMap: logrus.FieldMap{
			logrus.FieldKeyTime: "时间", logrus.FieldKeyLevel: "级别",
			logrus.FieldKeyMsg: "消息", logrus.FieldKeyFunc: "函数", logrus.FieldKeyFile: "文件",
		},
	})
	return l
}()

type streamTiming struct {
	start  time.Time
	id     string
	fields logrus.Fields
}

func (t *streamTiming) record(stage string, elapsed time.Duration) {
	ms := float64(elapsed.Microseconds()) / 1000
	t.fields[stage+"毫秒"] = ms
	streamLog.WithFields(logrus.Fields{"请求ID": t.id, "阶段": stage, "耗时毫秒": ms}).Info("问答服务阶段完成")
}

// ChatCompletionStream是网页聊天使用的核心接口。
// 敏感词通过后只有cached-api一条回答路径，不再执行本地缓存或LLM回退。
func (s *chatService) ChatCompletionStream(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer) (err error) {
	start := time.Now()
	id := uuid.NewString()
	if values := metadata.ValueFromIncomingContext(stream.Context(), "x-request-id"); len(values) > 0 {
		if parsed, parseErr := uuid.Parse(values[0]); parseErr == nil {
			id = parsed.String()
		}
	}
	timing := &streamTiming{start: start, id: id, fields: logrus.Fields{"请求ID": id}}
	defer func() {
		timing.fields["总耗时毫秒"] = float64(time.Since(start).Microseconds()) / 1000
		timing.fields["正常结束"] = err == nil
		streamLog.WithFields(timing.fields).Info("问答服务耗时汇总")
	}()
	filterStart := time.Now()
	app := s.newApp()
	ok, msg, err := app.sensitive(in)
	timing.record("敏感词检测", time.Since(filterStart))
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	if !ok {
		s.busMetrics.SensitiveQuestionsTotalCounter.Inc()
		return app.sendTextStream(stream, id, msg, responseObjectSystem, streamTokenUsage{Source: "system"})
	}
	return s.chatCompletionStreamRemote(in, stream, timing)
}

// chatCompletionRemote把cached-api事件还原为现有Backend兼容的非流式响应。
func (s *chatService) chatCompletionRemote(ctx context.Context, in *proto.ChatCompletionRequest) (*proto.ChatCompletionResponse, error) {
	requestID := uuid.NewString()
	remote, err := s.answerClient.AnswerStream(ctx, requestID, "", in.Message, s.normalizer.Normalize(in.Message), in.ThinkingEnabled)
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

// chatCompletionStreamRemote 合并缓存和模型增量，统一控制网页正文帧大小。
func (s *chatService) chatCompletionStreamRemote(in *proto.ChatCompletionRequest, stream proto.Chat_ChatCompletionStreamServer, timing *streamTiming) error {
	requestID := timing.id
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	normalizeStart := time.Now()
	semantic := s.normalizer.Normalize(in.Message)
	timing.record("文本归一化", time.Since(normalizeStart))
	remote, err := s.answerClient.AnswerStream(ctx, requestID, "", in.Message, semantic, in.ThinkingEnabled)
	if err != nil {
		s.busMetrics.ErrQuestionsTotalCounter.Inc()
		return err
	}
	object := "chat.completion.chunk"
	sentStart := false
	// 仅此协程接收上游事件。发送端可在 Recv 阻塞时按时刷出尾段。
	type result struct {
		event *cached_proto.AnswerEvent
		err   error
	}
	events := make(chan result)
	go func() {
		for {
			event, err := remote.Recv()
			select {
			case events <- result{event, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	var batch textBatch
	defer batch.stop()
	var firstBatch time.Time
	reasoning := false
	sentBody := false
	send := func(text string) error {
		if reasoning {
			return stream.Send(s.newApp().buildChatCompletionStreamResponse(requestID, text, "", "chat.completion.reasoning"))
		}
		if !sentBody && !firstBatch.IsZero() {
			timing.record("首次聚合等待", time.Since(firstBatch))
			sentBody = true
		}
		return stream.Send(s.newApp().buildChatCompletionStreamResponse(requestID, text, "", object))
	}
	for {
		var item result
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-batch.deadline:
			if err := batch.flush(send); err != nil {
				return err
			}
			continue
		case item = <-events:
		}
		event, recvErr := item.event, item.err
		nextReasoning := event.GetType() == cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_REASONING
		if recvErr != nil || reasoning != nextReasoning || (!nextReasoning && event.GetType() != cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_CONTENT) {
			if err := batch.flush(send); err != nil {
				return err
			}
		}
		reasoning = nextReasoning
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
		case cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_CONTENT, cached_proto.AnswerEventType_ANSWER_EVENT_TYPE_REASONING:
			if !sentStart {
				if reasoning {
					timing.record("问答服务收到首段思考", time.Since(timing.start))
				}
				if err := stream.Send(s.newApp().buildChatCompletionStreamResponse(requestID, "", "", object)); err != nil {
					return err
				}
				sentStart = true
			}
			if !reasoning && firstBatch.IsZero() && event.GetContent() != "" {
				timing.record("问答服务收到首段正文", time.Since(timing.start))
				firstBatch = time.Now()
			}
			if err := batch.add(event.GetContent(), send); err != nil {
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
	var batch textBatch
	send := func(delta string) error {
		return stream.Send(a.buildChatCompletionStreamResponse(id, delta, "", object))
	}
	if err := batch.add(text, send); err != nil {
		return err
	}
	if err := batch.flush(send); err != nil {
		return err
	}
	if err := stream.Send(a.buildChatCompletionStreamResponse(id, "", "stop", object)); err != nil {
		return err
	}
	return a.sendTokenUsage(stream, id, usage)
}
