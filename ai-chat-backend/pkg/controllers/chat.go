package controllers

import (
	"ai-chat-backend/pkg/config"                               //保存模型参数、服务地址、访问令牌
	"ai-chat-backend/pkg/log"                                  //项目自己的日志接口
	"ai-chat-backend/services"                                 //服务调用公共功能，例如添加认证令牌
	ai_chat_service "ai-chat-backend/services/ai-chat-service" //管理到chat-service的gRPC连接池
	"encoding/json"
	"errors"
	"fmt"
	"io"

	ai_chat_service_proto "ai-chat-backend/services/ai-chat-service/proto"
	"github.com/gin-gonic/gin" //第三方库
	"github.com/google/uuid"
	openai "github.com/sashabaranov/go-openai"
	"k8s.io/klog/v2"
)

type ChatService struct { //这个结构体是backend中聊天控制器的运行环境
	config *config.Config //模型参数、访问令牌、服务地址
	log    log.ILogger    //日志输出接口
}

// ChatMessageRequest 是网页调用聊天接口时唯一需要提交的业务字段。
// 模型、上下文长度等生成参数统一由 chat-service 的配置文件管理。
type ChatMessageRequest struct {
	Prompt string `json:"prompt"`
}

type ChatMessage struct { //backend 每次发给网页的数据
	ID         string                                              `json:"id"`   //当前回答的唯一ID
	Text       string                                              `json:"text"` //到目前为止已经收到的完整回答
	Role       string                                              `json:"role"`
	Name       string                                              `json:"name"`
	Delta      string                                              `json:"delta"`
	Detail     *ai_chat_service_proto.ChatCompletionStreamResponse `json:"detail"`
	TokenCount int                                                 `json:"tokenCount"`
	// Source标记回答来自KVStore缓存、大模型或系统拦截回复。
	Source           string `json:"source"`
	UsageFinal       bool   `json:"usageFinal"`
	PromptTokens     int    `json:"promptTokens"`
	CompletionTokens int    `json:"completionTokens"`
	TotalTokens      int    `json:"totalTokens"`
	SavedTokens      int    `json:"savedTokens"`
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
	payload := ChatMessageRequest{} //解析网页JSON
	if err := ctx.BindJSON(&payload); err != nil {
		klog.Error(err)
		ctx.JSON(200, gin.H{
			"status":  "Fail",
			"message": fmt.Sprintf("%v", err),
			"data":    nil,
		})
		return
	}

	result := ChatMessage{
		ID:   uuid.New().String(),
		Role: openai.ChatMessageRoleAssistant,
		Text: "",
	}

	aiChatServicePool := ai_chat_service.GetAiChatServiceClientPool() //从gRPC连接池获取连接
	conn := aiChatServicePool.Get()
	defer aiChatServicePool.Put(conn)
	//添加认证信息
	ctx1 := services.AppendBearerTokenToContext(
		ctx.Request.Context(),
		chat.config.DependOn.AiChatService.AccessToken,
	)
	//构造gRPC请求
	in := &ai_chat_service_proto.ChatCompletionRequest{
		Message: payload.Prompt,
	}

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

	firstChunk := true
	ctx.Header("Content-type", "application/octet-stream")
	for { //循环接收gRPC流
		rsp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return
		}

		if err != nil {
			klog.Error(err)
			ctx.JSON(200, gin.H{
				"status":  "Fail",
				"message": fmt.Sprintf("OpenAI Event Error %v", err),
				"data":    nil,
			})
			return
		}

		if rsp.Id != "" {
			result.ID = rsp.Id
		}
		result.UsageFinal = false //处理token统计帧
		if rsp.Object == "chat.completion.usage" {
			if len(rsp.Choices) > 0 && rsp.Choices[0].Delta != nil {
				usage := streamTokenUsage{}
				if err := json.Unmarshal([]byte(rsp.Choices[0].Delta.Content), &usage); err != nil {
					chat.log.Error(fmt.Errorf("token统计控制帧解析失败: %w", err))
					continue
				}
				result.Source = usage.Source
				result.PromptTokens = usage.PromptTokens
				result.CompletionTokens = usage.CompletionTokens
				result.TotalTokens = usage.TotalTokens
				result.TokenCount = usage.TotalTokens
				result.SavedTokens = usage.SavedTokens
				result.UsageFinal = true
				result.Delta = ""
			}
		} else {
			switch rsp.Object { //处理普通正文帧
			case "chat.completion.cache":
				result.Source = "cache"
			case "chat.completion.system":
				result.Source = "system"
			default:
				result.Source = "llm"
			}

			if len(rsp.Choices) > 0 && rsp.Choices[0].Delta != nil {
				content := rsp.Choices[0].Delta.Content
				result.Delta = content
				if len(content) > 0 {
					result.Text += content
				}
				result.Detail = rsp
			}
		}

		bts, err := json.Marshal(result) //序列化并发送给网页
		if err != nil {
			klog.Error(err)
			ctx.JSON(200, gin.H{
				"status":  "Fail",
				"message": fmt.Sprintf("OpenAI Event Marshal Error %v", err),
				"data":    nil,
			})
			return
		}

		if !firstChunk {
			ctx.Writer.Write([]byte("\n"))
		} else {
			firstChunk = false
		}

		if _, err := ctx.Writer.Write(bts); err != nil {
			klog.Error(err)
			return
		}

		ctx.Writer.Flush()
	}
}
