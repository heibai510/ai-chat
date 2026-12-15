package service

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func TestSSEProfile(t *testing.T) {
	raw := strings.Join([]string{
		":ping",
		"",
		`data: {"choices":[{"delta":{"role":"assistant","content":null}}]}`,
		"",
		`data: {"choices":[{"delta":{"reasoning_content":"SECRET汉","other_field":"SENSITIVE"}}]}`,
		"",
		`data: {"choices":[{"delta":{"reasoning_content":"测试","content":""}}]}`,
		"",
		`data: {"choices":[{"delta":{"content":"答🙂"}}]}`,
		"",
		"data: [DONE]", "",
	}, "\r\n")
	for _, size := range []int{1, 19, len(raw)} {
		logger := logrus.New()
		var out bytes.Buffer
		logger.SetOutput(&out)
		p := newSSEProfile(time.Now(), logrus.NewEntry(logger))
		b := profileBody{io.NopCloser(strings.NewReader(raw)), p}
		var copy bytes.Buffer
		buf := make([]byte, size)
		for {
			n, err := b.Read(buf)
			copy.Write(buf[:n])
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		p.report()
		if copy.String() != raw || p.events != 4 || p.reasoning != 2 || p.reasonBytes != 15 || p.content != 1 || p.contentBytes != 7 || p.preReason != 2 || p.preEmpty != 3 || p.bad != 0 || !p.done {
			t.Fatal("stream or totals", size)
		}
		if p.fields["choices[].delta.content"].Count != 3 || p.fields["choices[].delta.other_field"].Bytes != 9 {
			t.Fatal("field counts")
		}
		if strings.Contains(out.String(), "SECRET") || strings.Contains(out.String(), "SENSITIVE") || strings.Contains(out.String(), "assistant") || strings.Count(out.String(), "SSE脱敏结构") != 3 {
			t.Fatal("redaction")
		}
	}
}

func TestSSEInvalidAndOversize(t *testing.T) {
	p := newSSEProfile(time.Now(), logrus.NewEntry(logrus.New()))
	p.feed([]byte("data: bad\n\ndata: "+strings.Repeat("a", maxSSESize)+"\n\ndata: {\ndata: }\n\ndata: [DONE]\n\n"), time.Now())
	if p.bad != 1 || p.large != 1 || p.events != 1 || !p.done {
		t.Fatal("recovery")
	}
}
