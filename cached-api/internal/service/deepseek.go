package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"cached-api/internal/config"
	openai "github.com/sashabaranov/go-openai"
)

// 当前 SDK 的流式响应类型没有 reasoning_content。保留请求参数和共享的 HTTP Transport。
type deepSeekRequest struct {
	openai.ChatCompletionRequest
	Thinking      map[string]string `json:"thinking"`
	Effort        string            `json:"reasoning_effort,omitempty"`
	StreamOptions map[string]bool   `json:"stream_options"`
}

type deepSeekEvent struct {
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			Reasoning string `json:"reasoning_content"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *struct {
		Prompt     int `json:"prompt_tokens"`
		Completion int `json:"completion_tokens"`
		Total      int `json:"total_tokens"`
	} `json:"usage"`
	Error *json.RawMessage `json:"error"`
}

type deepSeekStream struct {
	io.Closer
	scanner *bufio.Scanner
}

func openDeepSeek(ctx context.Context, conf *config.Config, client *http.Client, req openai.ChatCompletionRequest, enabled bool) (*deepSeekStream, error) {
	payload := deepSeekRequest{ChatCompletionRequest: req, Thinking: map[string]string{"type": "disabled"}, StreamOptions: map[string]bool{"include_usage": true}}
	if enabled {
		payload.Thinking["type"] = "enabled"
		payload.Effort = conf.Chat.ReasoningEffort
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(conf.Chat.BaseURL, "/")+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+conf.Chat.APIKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("模型接口状态码 %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), maxSSESize)
	return &deepSeekStream{Closer: resp.Body, scanner: scanner}, nil
}

func (s *deepSeekStream) Recv() (event deepSeekEvent, err error) {
	var data []byte
	for s.scanner.Scan() {
		line := s.scanner.Bytes()
		if bytes.HasPrefix(line, []byte("data:")) {
			part := bytes.TrimPrefix(line[5:], []byte(" "))
			if bytes.Equal(bytes.TrimSpace(part), []byte("[DONE]")) && len(data) == 0 {
				return event, io.EOF
			}
			if len(data)+len(part) > maxSSESize {
				return event, fmt.Errorf("模型事件超限")
			}
			data = append(data, part...)
			data = append(data, '\n')
		}
		if len(data) == 0 || len(line) != 0 {
			continue
		}
		if json.Unmarshal(data, &event) != nil || event.Error != nil {
			return event, fmt.Errorf("模型事件异常")
		}
		return event, nil
	}
	if err = s.scanner.Err(); err != nil {
		return event, err
	}
	return event, io.ErrUnexpectedEOF
}
