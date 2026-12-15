package service

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"time"

	"github.com/sirupsen/logrus"
)

// 不预读、不改写 SDK 的字节流。只在读取时观察，日志延迟至请求结束。
type profileBody struct {
	io.ReadCloser
	p *sseProfile
}

func (b *profileBody) Read(buf []byte) (int, error) {
	n, err := b.ReadCloser.Read(buf)
	if n > 0 {
		b.p.feed(buf[:n], time.Now())
	}
	return n, err
}

const maxSSESize = 1 << 20

var safeKey = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,47}$")

type fieldCount struct {
	Count int `json:"出现"`
	Bytes int `json:"字节"`
}

type sseProfile struct {
	start                                         time.Time
	log                                           *logrus.Entry
	line, data                                    []byte
	skip, done                                    bool
	events, bad, large, preEmpty, preReason       int
	reasoning, content, reasonBytes, contentBytes int
	firstReason, lastReason, firstContent         time.Time
	fields                                        map[string]*fieldCount
	samples                                       []string
}

func newSSEProfile(start time.Time, l *logrus.Entry) *sseProfile {
	return &sseProfile{start: start, log: l, fields: make(map[string]*fieldCount)}
}

// 支持跨 Read 拆行、一次多帧、CRLF 和一个事件内多行 data。
func (p *sseProfile) feed(buf []byte, now time.Time) {
	for len(buf) > 0 && !p.done {
		i := bytes.IndexByte(buf, '\n')
		n := i
		if n < 0 {
			n = len(buf)
		}
		if len(p.line)+n > maxSSESize {
			p.skip = true
			p.line = []byte{'!'}
		} else {
			p.line = append(p.line, buf[:n]...)
		}
		if i < 0 {
			return
		}
		line := bytes.TrimSuffix(p.line, []byte("\r"))
		if len(line) == 0 {
			p.dispatch(now)
		} else if !p.skip && bytes.HasPrefix(line, []byte("data:")) {
			v := bytes.TrimPrefix(line[5:], []byte(" "))
			if len(p.data)+len(v)+1 > maxSSESize {
				p.skip = true
			} else {
				p.data = append(p.data, v...)
				p.data = append(p.data, '\n')
			}
		}
		p.line = p.line[:0]
		buf = buf[i+1:]
	}
}

func (p *sseProfile) dispatch(now time.Time) {
	raw := bytes.TrimSpace(p.data)
	p.data = p.data[:0]
	if p.skip {
		p.large++
		p.skip = false
		return
	}
	if len(raw) == 0 {
		return
	}
	if bytes.Equal(raw, []byte("[DONE]")) {
		p.done = true
		return
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		p.bad++
		return
	}
	p.events++
	shape := p.describe("", obj, 0)
	if p.events <= 3 {
		sample, _ := json.Marshal(shape)
		p.samples = append(p.samples, string(sample))
	}
	var hasR, hasC bool
	choices, _ := obj["choices"].([]any)
	for _, choice := range choices {
		m, _ := choice.(map[string]any)
		d, _ := m["delta"].(map[string]any)
		r, _ := d["reasoning_content"].(string)
		c, _ := d["content"].(string)
		if len(r) > 0 {
			hasR = true
			p.reasonBytes += len(r)
		}
		if len(c) > 0 {
			hasC = true
			p.contentBytes += len(c)
		}
	}
	if hasR {
		if p.reasoning == 0 {
			p.firstReason = now
		}
		p.reasoning++
		p.lastReason = now
	}
	if hasC {
		if p.content == 0 {
			p.firstContent = now
		}
		p.content++
	} else if p.content == 0 {
		p.preEmpty++
		if hasR {
			p.preReason++
		}
	}
}

// 仅保留字段路径与类型。字符串取解码后的 UTF-8 长度，非字符串按 JSON 值计。
func (p *sseProfile) describe(path string, v any, depth int) any {
	if depth > 6 {
		return "嵌套"
	}
	sample := p.events <= 3
	switch val := v.(type) {
	case map[string]any:
		var out map[string]any
		if sample {
			out = make(map[string]any)
		}
		for key, x := range val {
			if !safeKey.MatchString(key) {
				key = "已隐藏"
			}
			name := key
			if path != "" {
				name = path + "." + key
			}
			f := p.fields[name]
			if f == nil {
				if len(p.fields) >= 96 {
					continue
				}
				f = &fieldCount{}
				p.fields[name] = f
			}
			f.Count++
			switch value := x.(type) {
			case string:
				f.Bytes += len(value)
			case nil:
			default:
				encoded, _ := json.Marshal(value)
				f.Bytes += len(encoded)
			}
			entry := p.describe(name, x, depth+1)
			if sample {
				out[key] = entry
			}
		}
		return out
	case []any:
		var out []any
		for i, x := range val {
			entry := p.describe(path+"[]", x, depth+1)
			if sample && i == 0 {
				out = append(out, entry)
			}
		}
		return out
	case string:
		return "字符串"
	case bool:
		return "布尔"
	case nil:
		return "空值"
	default:
		return "数值"
	}
}

func (p *sseProfile) report() {
	if !p.done {
		p.feed([]byte("\n\n"), time.Now())
	}
	for i, s := range p.samples {
		p.log.WithFields(logrus.Fields{"序号": i + 1, "结构": s}).Info("SSE脱敏结构")
	}
	counts, _ := json.Marshal(p.fields)
	p.log.WithField("字段统计", string(counts)).Info("SSE字段分布")
	f := logrus.Fields{"SSE事件总数": p.events, "收到结束标记": p.done, "解析失败数": p.bad, "超限跳过数": p.large,
		"推理内容事件数": p.reasoning, "推理内容总字节数": p.reasonBytes, "正式正文事件数": p.content, "正式正文总字节数": p.contentBytes,
		"正文前空事件数": p.preEmpty, "正文前含推理事件数": p.preReason, "正文前其他空事件数": p.preEmpty - p.preReason}
	if p.reasoning > 0 {
		f["首次推理毫秒"] = millis(p.firstReason.Sub(p.start))
		f["最后推理毫秒"] = millis(p.lastReason.Sub(p.start))
	}
	if p.content > 0 {
		f["首次正文毫秒"] = millis(p.firstContent.Sub(p.start))
	}
	p.log.WithFields(f).Info("SSE统计汇总")
}
