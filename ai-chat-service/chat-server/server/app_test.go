package server

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestTextBatch(t *testing.T) {
	for _, input := range []string{"", strings.Repeat("a", 64), strings.Repeat("汉", 257), strings.Repeat("汉", 21) + "🙂a\n", strings.Repeat("🙂", 32)} {
		for _, single := range []bool{true, false} {
			var batch textBatch
			var out []string
			send := func(s string) error {
				if len(s) == 0 || len(s) > 64 || !utf8.ValidString(s) {
					t.Fatalf("bad delta %q", s)
				}
				out = append(out, s)
				return nil
			}
			parts := []string{input}
			if single {
				parts = strings.Split(input, "")
			}
			for _, p := range parts {
				if err := batch.add(p, send); err != nil {
					t.Fatal(err)
				}
			}
			if len(input) == 64 && len(out) != 1 {
				t.Fatal("full frame delayed")
			}
			if err := batch.flush(send); err != nil {
				t.Fatal(err)
			}
			if strings.Join(out, "") != input {
				t.Fatal("text changed")
			}
			if strings.HasPrefix(input, strings.Repeat("汉", 21)) && len(out[0]) != 63 {
				t.Fatal("wrong boundary")
			}
		}
	}
}

func TestBatchDeadline(t *testing.T) {
	var b textBatch
	var got string
	send := func(s string) error { got += s; return nil }
	b.add("问", send)
	ch := b.deadline
	b.add("题", send)
	if b.deadline != ch || got != "" {
		t.Fatal("timer reset or premature flush")
	}
	select {
	case <-ch:
		b.flush(send)
	case <-time.After(time.Second):
		t.Fatal("deadline missed")
	}
	if got != "问题" || b.deadline != nil {
		t.Fatal("bad flush")
	}
}
