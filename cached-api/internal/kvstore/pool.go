package kvstore

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

var ErrNil = errors.New("kvstore: key does not exist")

type Config struct {
	Host, PortText                               string
	PoolSize                                     int
	DialTimeout, ReadTimeout, WriteTimeout, Wait time.Duration
}

type Pool struct {
	addr                                         string
	idle                                         chan *connection
	open                                         chan struct{}
	dialTimeout, readTimeout, writeTimeout, wait time.Duration
}

type connection struct {
	net.Conn
	reader *bufio.Reader
}

type reply struct {
	kind  byte
	value string
}
type serverError string

func (e serverError) Error() string { return "kvstore: " + string(e) }

func NewPool(c Config) (*Pool, error) {
	if strings.TrimSpace(c.Host) == "" || strings.TrimSpace(c.PortText) == "" {
		return nil, errors.New("kvstore address is empty")
	}
	if c.PoolSize <= 0 {
		c.PoolSize = 8
	}
	if c.DialTimeout <= 0 {
		c.DialTimeout = time.Second
	}
	if c.ReadTimeout <= 0 {
		c.ReadTimeout = 2 * time.Second
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 2 * time.Second
	}
	if c.Wait <= 0 {
		c.Wait = time.Second
	}
	return &Pool{
		addr: net.JoinHostPort(c.Host, c.PortText), idle: make(chan *connection, c.PoolSize),
		open: make(chan struct{}, c.PoolSize), dialTimeout: c.DialTimeout,
		readTimeout: c.ReadTimeout, writeTimeout: c.WriteTimeout, wait: c.Wait,
	}, nil
}

func (p *Pool) Get(ctx context.Context, key string) (string, error) {
	r, err := p.execute(ctx, "GET", key)
	if err != nil {
		return "", err
	}
	if r.kind != '$' {
		return "", fmt.Errorf("kvstore: invalid GET reply")
	}
	return r.value, nil
}

func (p *Pool) Set(ctx context.Context, key string, value []byte) error {
	r, err := p.execute(ctx, "SET", key, string(value))
	if err != nil {
		return err
	}
	if r.kind != '+' || r.value != "OK" {
		return fmt.Errorf("kvstore: invalid SET reply")
	}
	return nil
}

// Lookup发送一次VSEARCH，服务端在内部完成向量检索和答案查找。
// 命中响应为一个bulk string：<score><TAB><answer>。
func (p *Pool) Lookup(ctx context.Context, vector []byte) (string, float32, bool, error) {
	r, err := p.execute(ctx, "VSEARCH", string(vector))
	if errors.Is(err, ErrNil) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	pos := strings.IndexByte(r.value, '\t')
	if r.kind != '$' || pos <= 0 || pos == len(r.value)-1 {
		return "", 0, false, errors.New("kvstore: malformed VSEARCH lookup reply")
	}
	score, err := strconv.ParseFloat(r.value[:pos], 32)
	if err != nil {
		return "", 0, false, err
	}
	return r.value[pos+1:], float32(score), true, nil
}

func (p *Pool) execute(ctx context.Context, args ...string) (response reply, err error) {
	conn, err := p.acquire(ctx)
	if err != nil {
		return reply{}, err
	}
	reusable := false
	defer func() { p.release(conn, reusable) }()
	if err = conn.SetWriteDeadline(deadline(ctx, p.writeTimeout)); err != nil {
		return reply{}, err
	}
	if err = writeAll(conn, encode(args...)); err != nil {
		return reply{}, err
	}
	if err = conn.SetReadDeadline(deadline(ctx, p.readTimeout)); err != nil {
		return reply{}, err
	}
	response, err = readReply(conn.reader)
	if err != nil {
		var remote serverError
		if errors.Is(err, ErrNil) || errors.As(err, &remote) {
			reusable = true
		}
		return reply{}, err
	}
	reusable = true
	return response, nil
}

func (p *Pool) acquire(parent context.Context) (*connection, error) {
	select {
	case c := <-p.idle:
		return c, nil
	default:
	}
	ctx, cancel := context.WithTimeout(parent, p.wait)
	defer cancel()
	select {
	case c := <-p.idle:
		return c, nil
	case p.open <- struct{}{}:
		raw, err := (&net.Dialer{Timeout: p.dialTimeout}).DialContext(ctx, "tcp", p.addr)
		if err != nil {
			<-p.open
			return nil, fmt.Errorf("kvstore connect %s: %w", p.addr, err)
		}
		return &connection{Conn: raw, reader: bufio.NewReader(raw)}, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("kvstore pool wait: %w", ctx.Err())
	}
}

func (p *Pool) release(c *connection, reusable bool) {
	if !reusable {
		_ = c.Close()
		<-p.open
		return
	}
	_ = c.SetDeadline(time.Time{})
	p.idle <- c
}

func deadline(ctx context.Context, timeout time.Duration) time.Time {
	d := time.Now().Add(timeout)
	if cd, ok := ctx.Deadline(); ok && cd.Before(d) {
		return cd
	}
	return d
}

func encode(args ...string) []byte {
	b := []byte("*" + strconv.Itoa(len(args)) + "\r\n")
	for _, a := range args {
		b = append(b, []byte("$"+strconv.Itoa(len(a))+"\r\n"+a+"\r\n")...)
	}
	return b
}

func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrUnexpectedEOF
		}
		b = b[n:]
	}
	return nil
}

func readReply(r *bufio.Reader) (reply, error) {
	h, err := r.ReadString('\n')
	if err != nil {
		return reply{}, err
	}
	if len(h) < 3 || !strings.HasSuffix(h, "\r\n") {
		return reply{}, errors.New("kvstore: malformed RESP")
	}
	kind, value := h[0], h[1:len(h)-2]
	switch kind {
	case '+':
		return reply{kind: kind, value: value}, nil
	case '-':
		return reply{}, serverError(value)
	case '$':
		n, err := strconv.Atoi(value)
		if err != nil || n < -1 {
			return reply{}, errors.New("kvstore: bad bulk length")
		}
		if n == -1 {
			return reply{}, ErrNil
		}
		data := make([]byte, n+2)
		if _, err = io.ReadFull(r, data); err != nil {
			return reply{}, err
		}
		if data[n] != '\r' || data[n+1] != '\n' {
			return reply{}, errors.New("kvstore: bad bulk terminator")
		}
		return reply{kind: kind, value: string(data[:n])}, nil
	default:
		return reply{}, fmt.Errorf("kvstore: unsupported reply %q", kind)
	}
}
