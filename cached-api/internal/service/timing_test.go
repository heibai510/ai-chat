package service

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cached-api/internal/cache"
	"cached-api/internal/config"
	"cached-api/internal/metrics"
	"cached-api/internal/tokenizer"
	"cached-api/proto"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"
)

type logTestCache struct{ cache.SemanticCache }

func (logTestCache) Embed(context.Context, string) ([]float32, error) {
	return []float32{1}, nil
}

func (logTestCache) Lookup(context.Context, []float32) (cache.LookupResult, error) {
	return cache.LookupResult{Answer: "测试正文", Found: true, Score: 1}, nil
}

type logTestStream struct {
	proto.Answer_AnswerStreamServer
	body strings.Builder
}

func (*logTestStream) Context() context.Context { return context.Background() }

func (s *logTestStream) Send(e *proto.AnswerEvent) error {
	s.body.WriteString(e.GetContent())
	return nil
}

func TestCacheTimingLog(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code":200,"num_tokens":3}`)
	}))
	defer ts.Close()
	c := &config.Config{}
	c.SemanticSearch.Enabled = true
	c.Chat.MaxTokens = 1024
	c.Tokenizer.URL = ts.URL
	var buf bytes.Buffer
	logger := logrus.New()
	logger.SetOutput(&buf)
	s := New(c, logTestCache{}, logTestCache{}, tokenizer.New(c), logger, metrics.New(prometheus.NewRegistry()))
	stream := &logTestStream{}
	if err := s.AnswerStream(&proto.AnswerRequest{Question: "测试问题", RequestId: "test-id"}, stream); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"请求ID=test-id", "是否命中=true", "耗时毫秒=", "缓存问答Token计算", "回答来源="} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q: %s", want, out)
		}
	}
	if stream.body.String() != "测试正文" || strings.Contains(out, "测试正文") || strings.Contains(out, "测试问题") {
		t.Fatal("unexpected response or logged message text")
	}
}
