package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func TestStats(t *testing.T) {
	var b bodyStats
	start := time.Now()
	for i, v := range []string{"", "", "甲", "", "b", "😊"} {
		b.add(v, start.Add(time.Duration(i)*time.Millisecond))
	}
	if b.empty != 2 || b.frames != 3 || b.bytes != 8 || b.gap != 2*time.Millisecond {
		t.Fatal(b)
	}
}

func TestTraceReuse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "data: ok\n\n") }))
	defer srv.Close()
	for _, reuse := range []bool{false, true} {
		trace := newModelTrace(time.Now(), logrus.NewEntry(logrus.New()))
		client := &http.Client{Transport: trace}
		res, err := client.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || string(data) != "data: ok\n\n" {
			t.Fatal("response changed")
		}
		trace.mu.Lock()
		fields := trace.snapshotLocked()
		trace.mu.Unlock()
		if fields["连接复用"] != reuse || fields["HTTP协议"] != "HTTP/1.1" || fields["HTTP首字节毫秒"] == nil || fields["请求发完毫秒"] == nil {
			t.Fatal(fields)
		}
	}
}
