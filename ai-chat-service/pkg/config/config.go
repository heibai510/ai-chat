package config

import (
	"github.com/spf13/viper"
	"log"
)

type Config struct {
	Server struct {
		IP          string
		Port        int
		AccessToken string
	}
	Log struct {
		Level   string
		LogPath string `mapstructure:"logPath"`
	} `mapstructure:"log"`
	Chat struct {
		ApiKey            string  `mapstructure:"api_key"`
		BaseUrl           string  `mapstructure:"base_url"`
		Model             string  `mapstructure:"model"`
		MaxTokens         int     `mapstructure:"max_tokens"`
		Temperature       float32 `mapstructure:"temperature"`
		TopP              float32 `mapstructure:"top_p"`
		PresencePenalty   float32 `mapstructure:"presence_penalty"`
		FrequencyPenalty  float32 `mapstructure:"frequency_penalty"`
		BotDesc           string  `mapstructure:"bot_desc"`
		MinResponseTokens int     `mapstructure:"min_response_tokens"`
		ContextTTL        int     `mapstructure:"context_ttl"`
		ContextLen        int     `mapstructure:"context_len"`
	}
	Mysql struct {
		DSN         string
		MaxLifeTime int
		MaxOpenConn int
		MaxIdleConn int
	}
	Redis struct {
		Host string
		Port int
		Pwd  string `mapstructure:"pwd"`
	}
	// Cache用于选择聊天上下文实际使用的缓存后端。
	Cache struct {
		// Type可配置为redis或kvstore；为空时按redis处理。
		Type string `mapstructure:"type"`
	}
	// KVStore保存连接地址、连接池大小和各阶段超时时间。
	KVStore struct {
		Host              string // 旧版单节点地址，作为读写地址的兼容回退。
		Port              int    // 旧版单节点端口。
		WriteHost         string `mapstructure:"write_host"` // 主库地址，只发送SET/DEL。
		WritePort         int    `mapstructure:"write_port"`
		ReadHost          string `mapstructure:"read_host"` // 从库地址，发送GET/VSEARCH。
		ReadPort          int    `mapstructure:"read_port"`
		PoolSize          int    `mapstructure:"pool_size"`            // 进程内最多保留的TCP连接数。
		DialTimeoutMs     int    `mapstructure:"dial_timeout_ms"`      // 新建TCP连接的超时时间，单位为毫秒。
		ReadTimeoutMs     int    `mapstructure:"read_timeout_ms"`      // 等待KVStore响应的超时时间，单位为毫秒。
		WriteTimeoutMs    int    `mapstructure:"write_timeout_ms"`     // 发送请求的超时时间，单位为毫秒。
		PoolWaitTimeoutMs int    `mapstructure:"pool_wait_timeout_ms"` // 连接池繁忙时等待空闲连接的最长时间，单位为毫秒。
	}
	DependOn struct {
		Sensitive struct {
			Address     string
			AccessToken string
		}
		Keywords struct {
			Address     string
			AccessToken string
		}
		Tokenizer struct {
			Address string
		}
	}
	VectorDB struct {
		Url                string
		Username           string
		Pwd                string
		Database           string
		Timeout            int
		MaxIdleConnPerHost int
		ReadConsistency    string
		IdleConnTimeout    int
	}
	// Embedding配置文本向量生成服务。
	Embedding struct {
		URL       string `mapstructure:"url"`
		Model     string `mapstructure:"model"`
		Dimension int    `mapstructure:"dimension"`
		TimeoutMs int    `mapstructure:"timeout_ms"`
	}
	// SemanticSearch配置Qdrant全局语义检索。
	SemanticSearch struct {
		Enabled           bool    `mapstructure:"enabled"`
		Backend           string  `mapstructure:"backend"`       // qdrant或kvstore。
		ShadowQdrant      bool    `mapstructure:"shadow_qdrant"` // KVStore主查时是否旁路对比Qdrant。
		QdrantURL         string  `mapstructure:"qdrant_url"`
		Collection        string  `mapstructure:"collection"`
		TopK              int     `mapstructure:"top_k"`
		ScoreThreshold    float32 `mapstructure:"score_threshold"`
		TimeoutMs         int     `mapstructure:"timeout_ms"`
		MaxReferenceChars int     `mapstructure:"max_reference_chars"`
	} `mapstructure:"semantic_search"`
}

var conf *Config

func InitConfig(filePath string, typ ...string) {
	v := viper.New()
	v.SetConfigFile(filePath)
	if len(typ) > 0 {
		v.SetConfigType(typ[0])
	}
	err := v.ReadInConfig()
	if err != nil {
		log.Fatal(err)
	}
	conf = &Config{}
	err = v.Unmarshal(conf)
	if err != nil {
		log.Fatal(err)
	}

}

func GetConfig() *Config {
	return conf
}
