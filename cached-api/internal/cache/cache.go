package cache

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cached-api/internal/config"
	"cached-api/internal/kvstore"
)

type Match struct {
	Question string
	Score    float32
	Found    bool
}

// SemanticCache把上层问答流程与具体向量后端隔开，后续FAISS和pgvector只需实现此接口。
type SemanticCache interface {
	Search(context.Context, []float32) (Match, error)
	GetAnswer(context.Context, string) (string, bool, error)
	Put(context.Context, string, string, []float32) error
}

type Embedder interface {
	Embed(context.Context, string, string) ([]float32, error)
}

type kvstoreCache struct{ read, write *kvstore.Pool }

func NewKVStore(c *config.Config) (SemanticCache, error) {
	makePool := func(host string, port int) (*kvstore.Pool, error) {
		return kvstore.NewPool(kvstore.Config{
			Host: host, PortText: strconv.Itoa(port), PoolSize: c.KVStore.PoolSize,
			DialTimeout:  ms(c.KVStore.DialTimeoutMS, time.Second),
			ReadTimeout:  ms(c.KVStore.ReadTimeoutMS, 2*time.Second),
			WriteTimeout: ms(c.KVStore.WriteTimeoutMS, 2*time.Second),
			Wait:         ms(c.KVStore.PoolWaitTimeoutMS, time.Second),
		})
	}
	read, err := makePool(c.KVStore.ReadHost, c.KVStore.ReadPort)
	if err != nil {
		return nil, err
	}
	write, err := makePool(c.KVStore.WriteHost, c.KVStore.WritePort)
	if err != nil {
		return nil, err
	}
	return &kvstoreCache{read: read, write: write}, nil
}

func (k *kvstoreCache) Search(ctx context.Context, v []float32) (Match, error) {
	q, score, found, err := k.read.VectorSearch(ctx, encodeVector(v))
	return Match{Question: q, Score: score, Found: found}, err
}

func (k *kvstoreCache) GetAnswer(ctx context.Context, question string) (string, bool, error) {
	value, err := k.read.Get(ctx, "qa:answer:"+question)
	if errors.Is(err, kvstore.ErrNil) {
		return "", false, nil
	}
	return value, err == nil, err
}

func (k *kvstoreCache) Put(ctx context.Context, question, answer string, vector []float32) error {
	if err := k.write.Set(ctx, "qa:answer:"+question, []byte(answer)); err != nil {
		return err
	}
	return k.write.Set(ctx, "qa:vector:"+question, encodeVector(vector))
}

func encodeVector(v []float32) []byte {
	b := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(x))
	}
	return b
}

type HTTPEmbedder struct {
	url       string
	dimension int
	client    *http.Client
}

func NewEmbedder(c *config.Config) Embedder {
	return &HTTPEmbedder{url: strings.TrimRight(c.Embedding.URL, "/") + "/embed", dimension: c.Embedding.Dimension,
		client: &http.Client{Timeout: ms(c.Embedding.TimeoutMS, 3*time.Second)}}
}

func (e *HTTPEmbedder) Embed(ctx context.Context, text, kind string) ([]float32, error) {
	payload, _ := json.Marshal(map[string]interface{}{"texts": []string{text}, "type": kind})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("embedding status=%d body=%s", resp.StatusCode, body)
	}
	var out struct {
		Count   int         `json:"count"`
		Vectors [][]float32 `json:"vectors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Count != 1 || len(out.Vectors) != 1 || (e.dimension > 0 && len(out.Vectors[0]) != e.dimension) {
		return nil, errors.New("embedding response dimension mismatch")
	}
	return out.Vectors[0], nil
}

func ms(value int, fallback time.Duration) time.Duration {
	if value <= 0 {
		return fallback
	}
	return time.Duration(value) * time.Millisecond
}
