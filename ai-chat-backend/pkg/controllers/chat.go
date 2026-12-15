package controllers

import (
	"ai-chat-backend/pkg/config"                               //保存模型参数、服务地址、访问令牌
	"ai-chat-backend/pkg/log"                                  //项目自己的日志接口
	"ai-chat-backend/services"                                 //服务调用公共功能，例如添加认证令牌
	ai_chat_service "ai-chat-backend/services/ai-chat-service" //管理到chat-service的gRPC连接池
	"encoding/json"
	"errors"
	"fmt"
	"google.golang.org/grpc/metadata"
	"io"
	"os"
	"time"

	"github.com/sirupsen/logrus"

	ai_chat_service_proto "ai-chat-backend/services/ai-chat-service/proto"
	"github.com/gin-gonic/gin" //第三方库
	"github.com/google/uuid"
	"k8s.io/klog/v2"
)

// 仅把请求计时输出到容器日志，避免将原有文件日志中的其他内容暴露到标准输出。
var requestTiming = func() *logrus.Logger {
	logger := logrus.New()
	logger.SetOutput(os.Stdout)
	logger.SetFormatter(&logrus.TextFormatter{
		DisableColors:   true,
		FullTimestamp:   true,
		TimestampFormat: "2006-01-02T15:04:05.000Z07:00",
		FieldMap: logrus.FieldMap{
			logrus.FieldKeyTime: "时间", logrus.FieldKeyLevel: "级别",
			logrus.FieldKeyMsg: "消息", logrus.FieldKeyFunc: "函数", logrus.FieldKeyFile: "文件",
		},
	})
	return logger
}()

type ChatService struct { //这个结构体是backend中聊天控制器的运行环境
	config *config.Config //模型参数、访问令牌、服务地址
	log    log.ILogger    //日志输出接口
}

// ChatMessageRequest 是网页调用聊天接口时唯一需要提交的业务字段。
// 模型、上下文长度等生成参数统一由 chat-service 的配置文件管理。
type ChatMessageRequest struct {
	Prompt          string `json:"prompt"`
	ThinkingEnabled *bool  `json:"thinkingEnabled"`
}

// ChatStreamEvent 是 HTTP NDJSON 流的一帧。正文只发送增量 delta，全文由前端累积，
// 防止每帧重复传输已经生成的回答。
type ChatStreamEvent struct {
	Type             string `json:"type"`
	ID               string `json:"id"`
	Source           string `json:"source,omitempty"`
	Role             string `json:"role,omitempty"`
	Delta            string `json:"delta,omitempty"`
	FinishReason     string `json:"finishReason,omitempty"`
	PromptTokens     int    `json:"promptTokens,omitempty"`
	CompletionTokens int    `json:"completionTokens,omitempty"`
	TotalTokens      int    `json:"totalTokens,omitempty"`
	SavedTokens      int    `json:"savedTokens,omitempty"`
}

// streamTokenUsage是chat-service在流结束时发送的统计控制帧。
// 该结构只用于更新页面会话汇总，不会把JSON追加到AI回答正文。
type streamTokenUsage struct {
	Source           string `json:"source"`
	PromptTokens     int    `json:"promptTokens"`
	CompletionTokens int    `json:"completionTokens"`
	TotalTokens      int    `json:"totalTokens"`
	SavedTokens      int    `json:"savedTokens"`
}

// 创建backend聊天控制器
func NewChatService(config *config.Config, log log.ILogger) (*ChatService, error) {
	return &ChatService{
		config: config,
		log:    log,
	}, nil
}

// 核心入口，收到聊天HTTP请求后的执行方法
func (chat *ChatService) ChatProcess(ctx *gin.Context) {
	requestStart := time.Now()
	payload := ChatMessageRequest{}
	if err := ctx.BindJSON(&payload); err != nil {
		klog.Error(err)
		ctx.JSON(200, gin.H{
			"status":  "Fail",
			"message": fmt.Sprintf("%v", err),
			"data":    nil,
		})
		return
	}

	responseID := uuid.New().String()
	aiChatServicePool := ai_chat_service.GetAiChatServiceClientPool()
	poolStart := time.Now()
	conn := aiChatServicePool.Get()
	poolMS := float64(time.Since(poolStart).Microseconds()) / 1000
	summary := logrus.Fields{"获取gRPC连接毫秒": poolMS, "正常结束": false}
	defer func() {
		summary["请求ID"] = responseID
		summary["总耗时毫秒"] = float64(time.Since(requestStart).Microseconds()) / 1000
		requestTiming.WithFields(summary).Info("后端耗时汇总")
	}()
	requestTiming.WithFields(logrus.Fields{"请求ID": responseID, "阶段": "获取gRPC连接", "耗时毫秒": poolMS}).Info("后端阶段完成")
	defer aiChatServicePool.Put(conn)
	ctx1 := services.AppendBearerTokenToContext(
		ctx.Request.Context(),
		chat.config.DependOn.AiChatService.AccessToken,
	)
	ctx1 = metadata.AppendToOutgoingContext(ctx1, "x-request-id", responseID)
	in := &ai_chat_service_proto.ChatCompletionRequest{Message: payload.Prompt, ThinkingEnabled: payload.ThinkingEnabled}
	aiChatServiceClient := ai_chat_service_proto.NewChatClient(conn)
	stream, err := aiChatServiceClient.ChatCompletionStream(ctx1, in)
	if err != nil {
		chat.log.Error(err)
		ctx.JSON(200, gin.H{
			"status":  "Fail",
			"message": fmt.Sprintf("%v", err),
			"data":    nil,
		})
		return
	}
	defer stream.CloseSend()

	ctx.Header("Content-Type", "application/x-ndjson; charset=utf-8")
	ctx.Header("Cache-Control", "no-cache")
	ctx.Header("X-Accel-Buffering", "no")
	started, wroteContent := false, false
	for {
		rsp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			summary["正常结束"] = true
			return
		}
		if err != nil {
			klog.Error(err)
			return
		}

		if rsp.Id != "" {
			responseID = rsp.Id
		}
		if rsp.Object == "chat.completion.usage" {
			if len(rsp.Choices) == 0 || rsp.Choices[0].Delta == nil {
				continue
			}
			usage := streamTokenUsage{}
			if err := json.Unmarshal([]byte(rsp.Choices[0].Delta.Content), &usage); err != nil {
				chat.log.Error(fmt.Errorf("token统计控制帧解析失败: %w", err))
				continue
			}
			if err := writeStreamEvent(ctx, ChatStreamEvent{
				Type: "usage", ID: responseID, Source: usage.Source,
				PromptTokens: usage.PromptTokens, CompletionTokens: usage.CompletionTokens,
				TotalTokens: usage.TotalTokens, SavedTokens: usage.SavedTokens,
			}); err != nil {
				chat.log.Error(err)
				return
			}
			continue
		}

		source := streamSource(rsp.Object)
		if !started {
			if err := writeStreamEvent(ctx, ChatStreamEvent{
				Type: "start", ID: responseID, Source: source, Role: "assistant",
			}); err != nil {
				chat.log.Error(err)
				return
			}
			started = true
		}
		if len(rsp.Choices) == 0 || rsp.Choices[0].Delta == nil {
			continue
		}
		choice := rsp.Choices[0]
		if content := choice.Delta.Content; content != "" {
			if rsp.Object == "chat.completion.reasoning" {
				if _, ok := summary["后端首次思考毫秒"]; !ok {
					summary["后端首次思考毫秒"] = float64(time.Since(requestStart).Microseconds()) / 1000
				}
				if err := writeStreamEvent(ctx, ChatStreamEvent{Type: "reasoning", ID: responseID, Delta: content}); err != nil {
					chat.log.Error(err)
					return
				}
				continue
			}
			if err := writeStreamEvent(ctx, ChatStreamEvent{Type: "delta", ID: responseID, Delta: content}); err != nil {
				chat.log.Error(err)
				return
			}
			if !wroteContent {
				wroteContent = true
				elapsed := time.Since(requestStart)
				sourceName := map[string]string{"cache": "缓存", "llm": "大模型", "system": "系统回复"}[source]
				summary["回答来源"] = sourceName
				summary["后端首次写出正文毫秒"] = float64(elapsed.Microseconds()) / 1000
				requestTiming.WithFields(logrus.Fields{
					"请求ID": responseID, "回答来源": sourceName, "阶段": "后端首次写出正文",
					"耗时毫秒": float64(elapsed.Microseconds()) / 1000, "首段正文字节数": len(content),
				}).Info("后端已写出并刷新首段正文")
			}
		}
		if choice.FinishReason != "" {
			if err := writeStreamEvent(ctx, ChatStreamEvent{Type: "done", ID: responseID, FinishReason: choice.FinishReason}); err != nil {
				chat.log.Error(err)
				return
			}
		}
	}
}

func streamSource(object string) string {
	switch object {
	case "chat.completion.cache":
		return "cache"
	case "chat.completion.system":
		return "system"
	default:
		return "llm"
	}
}

func writeStreamEvent(ctx *gin.Context, event ChatStreamEvent) error {
	bts, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if _, err := ctx.Writer.Write(append(bts, '\n')); err != nil {
		return err
	}
	ctx.Writer.Flush()
	return nil
}
