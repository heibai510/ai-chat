package chat_context

import (
	"ai-chat-service/pkg/config"
	kvstoredb "ai-chat-service/pkg/db/kvstore"
	predis "ai-chat-service/pkg/db/redis"
	"fmt"
	"strings"
	"time"
)

// 主库连接池负责写，从库连接池负责GET和VSEARCH；两者不做自动回退。
var writeContextCacheFactory func() ContextCache
var readContextCacheFactory func() ContextCache
var readKVStorePool *kvstoredb.Pool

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
		writeContextCacheFactory = NewRedisCache
		readContextCacheFactory = NewRedisCache
		readKVStorePool = nil
		return nil
	case "kvstore":
		writeHost := cnf.KVStore.WriteHost
		writePort := cnf.KVStore.WritePort
		readHost := cnf.KVStore.ReadHost
		readPort := cnf.KVStore.ReadPort
		if strings.TrimSpace(writeHost) == "" {
			writeHost = cnf.KVStore.Host
		}
		if writePort == 0 {
			writePort = cnf.KVStore.Port
		}
		if strings.TrimSpace(readHost) == "" {
			readHost = cnf.KVStore.Host
		}
		if readPort == 0 {
			readPort = cnf.KVStore.Port
		}
		writePool, err := kvstoredb.NewPool(kvstoredb.Config{
			Host:            writeHost,
			Port:            writePort,
			PoolSize:        cnf.KVStore.PoolSize,
			DialTimeout:     milliseconds(cnf.KVStore.DialTimeoutMs),
			ReadTimeout:     milliseconds(cnf.KVStore.ReadTimeoutMs),
			WriteTimeout:    milliseconds(cnf.KVStore.WriteTimeoutMs),
			PoolWaitTimeout: milliseconds(cnf.KVStore.PoolWaitTimeoutMs),
		})
		if err != nil {
			return fmt.Errorf("initialize kvstore write pool: %w", err)
		}
		readPool, err := kvstoredb.NewPool(kvstoredb.Config{
			Host:            readHost,
			Port:            readPort,
			PoolSize:        cnf.KVStore.PoolSize,
			DialTimeout:     milliseconds(cnf.KVStore.DialTimeoutMs),
			ReadTimeout:     milliseconds(cnf.KVStore.ReadTimeoutMs),
			WriteTimeout:    milliseconds(cnf.KVStore.WriteTimeoutMs),
			PoolWaitTimeout: milliseconds(cnf.KVStore.PoolWaitTimeoutMs),
		})
		if err != nil {
			return fmt.Errorf("initialize kvstore read pool: %w", err)
		}
		writeContextCacheFactory = func() ContextCache {
			return NewKVStoreCache(writePool)
		}
		readContextCacheFactory = func() ContextCache {
			return NewKVStoreCache(readPool)
		}
		readKVStorePool = readPool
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
func NewWriteContextCache() ContextCache {
	// main函数会先初始化缓存；出现此错误说明程序启动顺序被破坏。
	if writeContextCacheFactory == nil {
		panic("context cache is not initialized")
	}
	return writeContextCacheFactory()
}

func NewReadContextCache() ContextCache {
	if readContextCacheFactory == nil {
		panic("context cache is not initialized")
	}
	return readContextCacheFactory()
}

// NewContextCache保留旧接口，默认返回写缓存对象。
func NewContextCache() ContextCache {
	return NewWriteContextCache()
}

// GetReadKVStorePool供语义检索模块复用从库连接池。
func GetReadKVStorePool() *kvstoredb.Pool {
	return readKVStorePool
}
