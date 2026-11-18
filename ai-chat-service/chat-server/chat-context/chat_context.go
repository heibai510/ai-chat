package chat_context

import "github.com/sashabaranov/go-openai"

type ChatMessage struct {
	//当前记录ID
	ID string `json:"id,omitempty"`
	//上一条记录ID
	PID string `json:"pid,omitempty"`
	//消息内容
	Message openai.ChatCompletionMessage `json:"message"`
	//该消息tokens数
	Tokens int `json:"tokens,omitempty"`
}

type ContextCache interface {
	// GetAnswer以用户问题原文为key读取大模型回答纯文本。
	GetAnswer(question string) (answer string, found bool, err error)
	// SetAnswer以用户问题原文为key覆盖保存最新回答。
	SetAnswer(question, answer string) error
	Close()
}
