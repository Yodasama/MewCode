package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"mewcode/internal/permission"
)

// Config 是 MewCode 的顶层配置。
type Config struct {
	Providers   []ProviderConfig  `yaml:"providers,omitempty"`
	Permissions permission.Config `yaml:"permissions,omitempty"`
}

type LayeredConfig struct {
	Providers          []ProviderConfig
	GlobalPermissions  permission.Config
	ProjectPermissions permission.Config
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
	if err := permission.ValidateConfig(cfg.Permissions); err != nil {
		return err
	}
	return validateProviders(cfg.Providers)
}

func validateProviders(providers []ProviderConfig) error {
	if len(providers) == 0 {
		return fmt.Errorf("providers 不能为空")
	}

	for i, provider := range providers {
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

// LoadLayered 同时加载用户全局与项目配置，并保留两层权限规则。
func LoadLayered(projectPath, globalPath string) (*LayeredConfig, error) {
	project, projectExists, err := loadOptional(projectPath)
	if err != nil {
		return nil, err
	}
	global, globalExists, err := loadOptional(globalPath)
	if err != nil {
		return nil, err
	}
	if !projectExists && !globalExists {
		return nil, fmt.Errorf("未找到项目或全局配置文件")
	}
	providers := global.Providers
	if len(project.Providers) > 0 {
		providers = project.Providers
	}
	if err := validateProviders(providers); err != nil {
		return nil, err
	}
	return &LayeredConfig{
		Providers:          providers,
		GlobalPermissions:  global.Permissions,
		ProjectPermissions: project.Permissions,
	}, nil
}

func loadOptional(path string) (Config, bool, error) {
	if path == "" {
		return Config{}, false, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, false, nil
	}
	if err != nil {
		return Config{}, false, fmt.Errorf("读取配置 %q 失败: %w", path, err)
	}
	var cfg Config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, false, fmt.Errorf("解析配置 %q 失败: %w", path, err)
	}
	if err := permission.ValidateConfig(cfg.Permissions); err != nil {
		return Config{}, false, fmt.Errorf("配置 %q: %w", path, err)
	}
	return cfg, true, nil
}
