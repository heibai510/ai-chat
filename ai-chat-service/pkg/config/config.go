package config

import (
	"github.com/spf13/viper"
	"log"
)

// SemanticAliasGroup定义一组语义等价的领域术语。
// Canonical是生成向量时使用的规范词，Aliases是需要替换的别名。
type SemanticAliasGroup struct {
	Canonical string   `mapstructure:"canonical"`
	Aliases   []string `mapstructure:"aliases"`
}

// SemanticNormalizationConfig配置生成向量前的术语归一化。
type SemanticNormalizationConfig struct {
	Enabled bool                 `mapstructure:"enabled"`
	Groups  []SemanticAliasGroup `mapstructure:"groups"`
}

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
	}
	// AnswerProvider决定回答由旧的进程内链路还是独立cached-api提供。
	// 只允许手动选择remote或legacy，不在运行时自动切换。
	AnswerProvider struct {
		Type          string `mapstructure:"type"`
		Address       string `mapstructure:"address"`
		AccessToken   string `mapstructure:"access_token"`
		DefaultDomain string `mapstructure:"default_domain"`
	} `mapstructure:"answer_provider"`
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
		Tokenizer struct {
			Address string
		}
	}
	// Embedding配置文本向量生成服务。
	Embedding struct {
		URL       string `mapstructure:"url"`
		Model     string `mapstructure:"model"`
		Dimension int    `mapstructure:"dimension"`
		TimeoutMs int    `mapstructure:"timeout_ms"`
	}
	// SemanticSearch配置KVStore从库上的HNSW语义检索。
	SemanticSearch struct {
		Enabled        bool    `mapstructure:"enabled"`
		ScoreThreshold float32 `mapstructure:"score_threshold"`
	} `mapstructure:"semantic_search"`
	// SemanticNormalization配置Embedding之前的领域术语归一化。
	SemanticNormalization SemanticNormalizationConfig `mapstructure:"semantic_normalization"`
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
