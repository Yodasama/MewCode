package config

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config 是 MewCode 的顶层配置。
type Config struct {
	Providers []ProviderConfig `yaml:"providers"`
}

// ProviderConfig 描述一个 LLM 供应商配置。
type ProviderConfig struct {
	Name     string `yaml:"name"`
	Protocol string `yaml:"protocol"`
	Model    string `yaml:"model"`
	BaseURL  string `yaml:"base_url"`
	APIKey   string `yaml:"api_key"`
	Thinking bool   `yaml:"thinking"`
}

// Load 从 YAML 文件加载并校验配置。
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置 %q 失败: %w", path, err)
	}

	var cfg Config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("解析配置 %q 失败: %w", path, err)
	}
	if err := validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func validate(cfg *Config) error {
	if len(cfg.Providers) == 0 {
		return fmt.Errorf("providers 不能为空")
	}

	for i, provider := range cfg.Providers {
		prefix := fmt.Sprintf("providers[%d]", i)
		switch {
		case strings.TrimSpace(provider.Name) == "":
			return fmt.Errorf("%s.name 不能为空", prefix)
		case strings.TrimSpace(provider.Protocol) == "":
			return fmt.Errorf("%s.protocol 不能为空", prefix)
		case provider.Protocol != "anthropic" && provider.Protocol != "openai":
			return fmt.Errorf("%s.protocol 必须是 anthropic 或 openai", prefix)
		case strings.TrimSpace(provider.Model) == "":
			return fmt.Errorf("%s.model 不能为空", prefix)
		case strings.TrimSpace(provider.APIKey) == "":
			return fmt.Errorf("%s.api_key 不能为空", prefix)
		}
	}
	return nil
}
