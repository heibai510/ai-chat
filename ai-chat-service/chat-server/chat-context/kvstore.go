package chat_context

import (
	kvstoredb "ai-chat-service/pkg/db/kvstore"
	"context"
	"errors"
)

type kvstoreCache struct {
	// pool由进程内所有请求共享，当前对象不独占任何TCP连接。
	pool *kvstoredb.Pool
}

// NewKVStoreCache创建一个实现ContextCache接口的KVStore缓存对象。
func NewKVStoreCache(pool *kvstoredb.Pool) ContextCache {
	return &kvstoreCache{pool: pool}
}

// GetAnswer使用回答命名空间加问题原文组成的key读取回答纯文本。
func (c *kvstoreCache) GetAnswer(question string) (string, bool, error) {
	str, err := c.pool.Get(context.Background(), getAnswerKey(question))
	if errors.Is(err, kvstoredb.ErrNil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return str, true, nil
}

// SetAnswer保存“回答命名空间+问题原文 -> 回答纯文本”，同一问题会覆盖旧回答。
func (c *kvstoreCache) SetAnswer(question, answer string) error {
	return c.pool.Set(context.Background(), getAnswerKey(question), answer)
}

// SetQuestionVector把float32编码后的原始字节保存到独立向量key。
func (c *kvstoreCache) SetQuestionVector(question string, vector []byte) error {
	return c.pool.SetBytes(context.Background(), getVectorKey(question), vector)
}

func (c *kvstoreCache) DeleteQuestionVector(question string) error {
	return c.pool.Delete(context.Background(), getVectorKey(question))
}

// Close用于满足ContextCache接口。
// KVStore缓存对象不独占连接，每条命令读取完整响应后已经把连接归还共享池，
// 因此请求结束时没有需要单独释放的资源。
func (c *kvstoreCache) Close() {}
