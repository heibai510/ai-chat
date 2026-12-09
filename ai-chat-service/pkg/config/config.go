package config

import (
	"log"

	"github.com/spf13/viper"
)

// SemanticAliasGroup定义一组语义等价的领域术语。
// Canonical是发送给cached-api的规范词，Aliases是需要替换的别名。
type SemanticAliasGroup struct {
	Canonical string   `mapstructure:"canonical"`
	Aliases   []string `mapstructure:"aliases"`
}

// SemanticNormalizationConfig配置发送给cached-api前的术语归一化。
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
	// AnswerProvider是AI-chat唯一的回答服务，不再提供本地回退路径。
	AnswerProvider struct {
		Address       string `mapstructure:"address"`
		AccessToken   string `mapstructure:"access_token"`
		DefaultDomain string `mapstructure:"default_domain"`
	} `mapstructure:"answer_provider"`
	DependOn struct {
		Sensitive struct {
			Address     string
			AccessToken string
		}
	}
	SemanticNormalization SemanticNormalizationConfig `mapstructure:"semantic_normalization"`
}

var conf *Config

func InitConfig(filePath string, typ ...string) {
	v := viper.New()
	v.SetConfigFile(filePath)
	if len(typ) > 0 {
		v.SetConfigType(typ[0])
	}
	if err := v.ReadInConfig(); err != nil {
		log.Fatal(err)
	}
	conf = &Config{}
	if err := v.Unmarshal(conf); err != nil {
		log.Fatal(err)
	}
}

func GetConfig() *Config {
	return conf
}
