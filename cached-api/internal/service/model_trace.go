package service

import (
	"crypto/tls"
	"net/http"
	"net/http/httptrace"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

func millis(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// 每次模型调用独立统计。httptrace 可能从多个 goroutine 回调，且可能晚于 RoundTrip 返回。
type modelTrace struct {
	profile *sseProfile
	start   time.Time
	mu      sync.Mutex
	starts  map[string]time.Time
	values  logrus.Fields
	log     *logrus.Entry
}

func newModelTrace(start time.Time, log *logrus.Entry) *modelTrace {
	return &modelTrace{start: start, starts: make(map[string]time.Time), values: logrus.Fields{}, log: log}
}

func (t *modelTrace) begin(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.starts[key] = time.Now()
}

func (t *modelTrace) finish(key, stage string, err error) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if start, ok := t.starts[key]; ok {
		delete(t.starts, key)
		if err != nil {
			stage += "失败"
		}
		t.values[stage+"毫秒"] = millis(now.Sub(start))
	}
}

func (t *modelTrace) hooks() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { t.begin("dns") },
		DNSDone:           func(i httptrace.DNSDoneInfo) { t.finish("dns", "DNS解析", i.Err) },
		ConnectStart:      func(network, addr string) { t.begin(network + addr) },
		ConnectDone:       func(network, addr string, err error) { t.finish(network+addr, "TCP建连", err) },
		TLSHandshakeStart: func() { t.begin("tls") },
		TLSHandshakeDone:  func(_ tls.ConnectionState, err error) { t.finish("tls", "TLS握手", err) },
		GotConn: func(i httptrace.GotConnInfo) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.values["连接复用"] = i.Reused
			t.values["取到连接毫秒"] = millis(time.Since(t.start))
			if i.WasIdle {
				t.values["连接空闲毫秒"] = millis(i.IdleTime)
			}
		},
		WroteRequest: func(i httptrace.WroteRequestInfo) {
			if i.Err != nil {
				return
			}
			t.mu.Lock()
			defer t.mu.Unlock()
			t.starts["written"] = time.Now()
			t.values["请求发完毫秒"] = millis(t.starts["written"].Sub(t.start))
		},
		GotFirstResponseByte: func() {
			now := time.Now()
			t.mu.Lock()
			defer t.mu.Unlock()
			t.values["HTTP首字节毫秒"] = millis(now.Sub(t.start))
			if w, ok := t.starts["written"]; ok && !now.Before(w) {
				t.values["发完至首字节毫秒"] = millis(now.Sub(w))
			}
		},
	}
}

// 继续共享默认 Transport 的连接池，开启统计时旁路观察 SDK 读取的响应字节。
func (t *modelTrace) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := httptrace.WithClientTrace(req.Context(), t.hooks())
	resp, err := http.DefaultTransport.RoundTrip(req.WithContext(ctx))
	t.mu.Lock()
	if resp != nil {
		if t.profile != nil && resp.StatusCode == http.StatusOK && resp.Body != nil {
			resp.Body = &profileBody{ReadCloser: resp.Body, p: t.profile}
		}
		t.values["HTTP协议"] = resp.Proto
		t.values["状态码"] = resp.StatusCode
	}
	fields := t.snapshotLocked()
	t.mu.Unlock()
	t.log.WithFields(fields).WithField("成功收到响应头", err == nil).Info("模型网络阶段")
	return resp, err
}

func (t *modelTrace) snapshotLocked() logrus.Fields {
	out := logrus.Fields{}
	for k, v := range t.values {
		out[k] = v
	}
	return out
}

type bodyStats struct {
	empty, frames, bytes int
	last                 time.Time
	gap                  time.Duration
}

func (b *bodyStats) add(text string, now time.Time) {
	if text == "" {
		if b.frames == 0 {
			b.empty++
		}
		return
	}
	if !b.last.IsZero() && now.Sub(b.last) > b.gap {
		b.gap = now.Sub(b.last)
	}
	b.last = now
	b.frames++
	b.bytes += len(text)
}

func (b *bodyStats) fields() logrus.Fields {
	return logrus.Fields{"正文前空事件数": b.empty, "正文帧数": b.frames, "正文字节数": b.bytes, "正文最大接收间隔毫秒": millis(b.gap)}
}
