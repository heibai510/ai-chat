package config

import (
	"fmt"

	"github.com/spf13/viper"
)

type Config struct {
	Server struct {
		IP          string `mapstructure:"ip"`
		Port        int    `mapstructure:"port"`
		HealthPort  int    `mapstructure:"health_port"`
		AccessToken string `mapstructure:"access_token"`
	} `mapstructure:"server"`
	Log struct {
		Level             string `mapstructure:"level"`
		SSEProfileEnabled bool   `mapstructure:"sse_profile_enabled"`
	} `mapstructure:"log"`
	Chat struct {
		ThinkingEnabled   bool    `mapstructure:"thinking_enabled"`
		ReasoningEffort   string  `mapstructure:"reasoning_effort"`
		APIKey            string  `mapstructure:"api_key"`
		BaseURL           string  `mapstructure:"base_url"`
		Model             string  `mapstructure:"model"`
		MaxTokens         int     `mapstructure:"max_tokens"`
		Temperature       float32 `mapstructure:"temperature"`
		TopP              float32 `mapstructure:"top_p"`
		PresencePenalty   float32 `mapstructure:"presence_penalty"`
		FrequencyPenalty  float32 `mapstructure:"frequency_penalty"`
		BotDesc           string  `mapstructure:"bot_desc"`
		MinResponseTokens int     `mapstructure:"min_response_tokens"`
	} `mapstructure:"chat"`
	KVStore struct {
		WriteHost         string `mapstructure:"write_host"`
		WritePort         int    `mapstructure:"write_port"`
		ReadHost          string `mapstructure:"read_host"`
		ReadPort          int    `mapstructure:"read_port"`
		PoolSize          int    `mapstructure:"pool_size"`
		DialTimeoutMS     int    `mapstructure:"dial_timeout_ms"`
		ReadTimeoutMS     int    `mapstructure:"read_timeout_ms"`
		WriteTimeoutMS    int    `mapstructure:"write_timeout_ms"`
		PoolWaitTimeoutMS int    `mapstructure:"pool_wait_timeout_ms"`
	} `mapstructure:"kvstore"`
	Embedding struct {
		URL       string `mapstructure:"url"`
		Dimension int    `mapstructure:"dimension"`
		TimeoutMS int    `mapstructure:"timeout_ms"`
	} `mapstructure:"embedding"`
	Tokenizer struct {
		URL       string `mapstructure:"url"`
		TimeoutMS int    `mapstructure:"timeout_ms"`
	} `mapstructure:"tokenizer"`
	SemanticSearch struct {
		Backend        string  `mapstructure:"backend"`
		Enabled        bool    `mapstructure:"enabled"`
		ScoreThreshold float32 `mapstructure:"score_threshold"`
	} `mapstructure:"semantic_search"`
}

func Load(path string) (*Config, error) {
	v := viper.New()
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		return nil, err
	}
	var value Config
	if err := v.Unmarshal(&value); err != nil {
		return nil, err
	}
	if value.Server.Port <= 0 || value.Server.AccessToken == "" {
		return nil, fmt.Errorf("cached-api server port or access token is empty")
	}
	if value.Server.HealthPort <= 0 {
		value.Server.HealthPort = 8081
	}
	if value.SemanticSearch.Backend == "" {
		value.SemanticSearch.Backend = "kvstore"
	}
	switch value.Chat.ReasoningEffort {
	case "":
		value.Chat.ReasoningEffort = "high"
	case "low", "high", "max":
	default:
		return nil, fmt.Errorf("chat.reasoning_effort 仅支持 low、high、max")
	}
	return &value, nil
}
