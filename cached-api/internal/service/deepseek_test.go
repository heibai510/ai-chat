package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"cached-api/internal/config"
	"cached-api/internal/metrics"
	"cached-api/internal/tokenizer"
	"cached-api/proto"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
)

type thinkingStream struct {
	proto.Answer_AnswerStreamServer
	reason, body string
	total        int32
}

func (s *thinkingStream) Context() context.Context { return context.Background() }
func (s *thinkingStream) Send(e *proto.AnswerEvent) error {
	switch e.GetType() {
	case proto.AnswerEventType_ANSWER_EVENT_TYPE_REASONING:
		s.reason += e.Content
	case proto.AnswerEventType_ANSWER_EVENT_TYPE_CONTENT:
		s.body += e.Content
	case proto.AnswerEventType_ANSWER_EVENT_TYPE_USAGE:
		s.total = e.Usage.TotalTokens
	}
	return nil
}
func TestThinkingModes(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		def      bool
		override *bool
		want     bool
	}{{false, nil, false}, {true, nil, true}, {true, &no, false}, {false, &yes, true}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/chat/completions" {
				io.WriteString(w, `{"code":200,"num_tokens":3}`)
				return
			}
			var req deepSeekRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil || !req.Stream || !req.StreamOptions["include_usage"] {
				t.Error("request")
			}
			if tc.want && (req.Thinking["type"] != "enabled" || req.Effort != "high") || !tc.want && (req.Thinking["type"] != "disabled" || req.Effort != "") {
				t.Error("mode")
			}
			io.WriteString(w, `data: {"choices":[{"delta":{"reasoning_content":"R"}}]}

data: {"choices":[{"delta":{"content":"C"}}]}

data: {"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":20,"total_tokens":27}}

data: [DONE]

`)
		}))
		c := &config.Config{}
		c.Chat.ThinkingEnabled = tc.def
		c.Chat.ReasoningEffort = "high"
		c.Chat.BaseURL = srv.URL
		c.Chat.MaxTokens = 1024
		c.Tokenizer.URL = srv.URL
		l := logrus.New()
		l.SetOutput(io.Discard)
		s := New(c, logTestCache{}, logTestCache{}, tokenizer.New(c), l, metrics.New(prometheus.NewRegistry()))
		out := &thinkingStream{}
		err := s.AnswerStream(&proto.AnswerRequest{Question: "test", ThinkingEnabled: tc.override}, out)
		srv.Close()
		if err != nil || out.body != "C" || (out.reason == "R") != tc.want || out.total != 27 {
			t.Fatalf("mode=%t body=%s total=%d err=%v", tc.want, out.body, out.total, err)
		}
	}
}
