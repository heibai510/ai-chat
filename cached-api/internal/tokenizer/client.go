package tokenizer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"cached-api/internal/config"
	"github.com/sashabaranov/go-openai"
)

type Client struct {
	baseURL string
	http    *http.Client
}

func New(c *config.Config) *Client {
	timeout := time.Duration(c.Tokenizer.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	return &Client{baseURL: strings.TrimRight(c.Tokenizer.URL, "/"), http: &http.Client{Timeout: timeout}}
}

func (c *Client) Count(ctx context.Context, message openai.ChatCompletionMessage, model string) (int, error) {
	body, err := json.Marshal(message)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/tokenizer/"+model, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	var out struct {
		Code   int    `json:"code"`
		Tokens int    `json:"num_tokens"`
		Msg    string `json:"msg"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	if resp.StatusCode/100 != 2 || out.Code != 200 {
		return 0, fmt.Errorf("tokenizer: %s", out.Msg)
	}
	return out.Tokens, nil
}
