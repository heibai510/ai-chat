package chat_context

import (
	predis "ai-chat-service/pkg/db/redis"
	"context"
	"github.com/redis/go-redis/v9"
)

type redisCache struct {
	redisClient *redis.Client
}

func NewRedisCache() ContextCache {
	pool := predis.GetPool()
	return &redisCache{
		redisClient: pool.Get(),
	}
}

func (c *redisCache) GetAnswer(question string) (string, bool, error) {
	str, err := c.redisClient.Get(context.Background(), question).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return str, true, nil
}
func (c *redisCache) SetAnswer(question, answer string) error {
	return c.redisClient.Set(context.Background(), question, answer, 0).Err()
}
func (c *redisCache) Close() {
	pool := predis.GetPool()
	pool.Put(c.redisClient)
}
