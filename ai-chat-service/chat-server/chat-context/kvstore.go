package chat_context

import (
	kvstoredb "ai-chat-service/pkg/db/kvstore"
	"context"
	"encoding/json"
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

// Get读取一条聊天消息，并把JSON还原成ChatMessage。
func (c *kvstoreCache) Get(key string) (*ChatMessage, error) {
	// 加上统一业务前缀后，通过共享连接池向KVStore发送GET命令。
	str, err := c.pool.Get(context.Background(), getCacheKey(key))
	// 键不存在属于正常的缓存未命中，不应当中断聊天请求。
	if errors.Is(err, kvstoredb.ErrNil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	// KVStore只保存JSON字节，上层仍然使用原有ChatMessage结构。
	value := &ChatMessage{}
	if err := json.Unmarshal([]byte(str), value); err != nil {
		return nil, err
	}
	return value, nil
}

// Set把一条用户消息或AI回答序列化为JSON后写入KVStore。
func (c *kvstoreCache) Set(key string, value *ChatMessage, ttl int) error {
	// KVStore当前没有过期命令。这里保留ttl参数只是为了兼容统一接口，
	// 实际写入时不设置过期时间，也不伪装成已经实现了持久的过期语义。
	_ = ttl

	// JSON会同时保存消息ID、上一条消息ID、角色、正文和令牌数量。
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.pool.Set(context.Background(), getCacheKey(key), string(data))
}

// Close用于满足ContextCache接口。
// KVStore缓存对象不独占连接，每条命令读取完整响应后已经把连接归还共享池，
// 因此请求结束时没有需要单独释放的资源。
func (c *kvstoreCache) Close() {}
