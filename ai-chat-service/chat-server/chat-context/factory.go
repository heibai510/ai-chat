package chat_context

import (
	"ai-chat-service/pkg/config"
	kvstoredb "ai-chat-service/pkg/db/kvstore"
	predis "ai-chat-service/pkg/db/redis"
	"fmt"
	"strings"
	"time"
)

// contextCacheFactory保存进程启动时确定的缓存对象创建方法。
// 请求处理阶段只调用该方法，不再重复判断配置或初始化连接池。
var contextCacheFactory func() ContextCache

// InitContextCache在进程启动阶段选择聊天上下文缓存后端。
// 旧配置没有cache.type字段时仍使用Redis，避免升级后改变原有行为。
func InitContextCache(cnf *config.Config) error {
	// 统一转换成小写并去掉首尾空白，降低配置拼写差异带来的影响。
	backend := strings.ToLower(strings.TrimSpace(cnf.Cache.Type))
	if backend == "" {
		backend = "redis"
	}

	switch backend {
	case "redis":
		// Redis继续使用项目原有的客户端池，不改变原来的通信路径。
		predis.InitRedisPool(cnf)
		contextCacheFactory = NewRedisCache
		return nil
	case "kvstore":
		// KVStore连接池只创建一次，之后由所有聊天请求共同复用。
		pool, err := kvstoredb.NewPool(kvstoredb.Config{
			Host:            cnf.KVStore.Host,
			Port:            cnf.KVStore.Port,
			PoolSize:        cnf.KVStore.PoolSize,
			DialTimeout:     milliseconds(cnf.KVStore.DialTimeoutMs),
			ReadTimeout:     milliseconds(cnf.KVStore.ReadTimeoutMs),
			WriteTimeout:    milliseconds(cnf.KVStore.WriteTimeoutMs),
			PoolWaitTimeout: milliseconds(cnf.KVStore.PoolWaitTimeoutMs),
		})
		if err != nil {
			return fmt.Errorf("initialize kvstore context cache: %w", err)
		}
		// 每个缓存对象只保存共享池的引用，不独占某一条TCP连接。
		contextCacheFactory = func() ContextCache {
			return NewKVStoreCache(pool)
		}
		return nil
	default:
		return fmt.Errorf("unsupported cache.type %q: use redis or kvstore", cnf.Cache.Type)
	}
}

// milliseconds把配置文件中的毫秒整数转换成Go的时间类型。
// 非正数返回零，后续由连接池替换成默认超时时间。
func milliseconds(value int) time.Duration {
	if value <= 0 {
		return 0
	}
	return time.Duration(value) * time.Millisecond
}

// NewContextCache根据启动阶段选定的工厂创建请求级缓存对象。
func NewContextCache() ContextCache {
	// main函数会先初始化缓存；出现此错误说明程序启动顺序被破坏。
	if contextCacheFactory == nil {
		panic("context cache is not initialized")
	}
	return contextCacheFactory()
}
