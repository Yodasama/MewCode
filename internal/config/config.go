package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"mewcode/internal/permission"
)

// Config 是 MewCode 的顶层配置。
type Config struct {
	Providers   []ProviderConfig           `yaml:"providers,omitempty"`
	Permissions permission.Config          `yaml:"permissions,omitempty"`
	MCPServers  map[string]MCPServerConfig `yaml:"mcp_servers,omitempty"`
}

type LayeredConfig struct {
	Providers          []ProviderConfig
	GlobalPermissions  permission.Config
	ProjectPermissions permission.Config
	MCPServers         []MCPServerConfig
}

// ProviderConfig 描述一个 LLM 供应商配置。
type ProviderConfig struct {
	Name          string `yaml:"name"`
	Protocol      string `yaml:"protocol"`
	Model         string `yaml:"model"`
	BaseURL       string `yaml:"base_url"`
	APIKey        string `yaml:"api_key"`
	Thinking      bool   `yaml:"thinking"`
	ContextWindow int64  `yaml:"context_window,omitempty"`
}

// Duration 支持在 YAML 中使用 30s、2m 等 Go duration 格式。
type Duration time.Duration

func (d *Duration) UnmarshalText(value []byte) error {
	parsed, err := time.ParseDuration(string(value))
	if err != nil {
		return fmt.Errorf("不是合法的 duration: %w", err)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) Value() time.Duration {
	return time.Duration(d)
}

// MCPServerConfig 描述一个标准 MCP server 连接。
type MCPServerConfig struct {
	Name      string            `yaml:"-"`
	Transport string            `yaml:"transport"`
	Command   string            `yaml:"command,omitempty"`
	Args      []string          `yaml:"args,omitempty"`
	Env       map[string]string `yaml:"env,omitempty"`
	URL       string            `yaml:"url,omitempty"`
	Headers   map[string]string `yaml:"headers,omitempty"`
	Timeout   *Duration         `yaml:"timeout,omitempty"`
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
	if err := validateMCPServers(cfg.MCPServers); err != nil {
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
		case provider.ContextWindow < 0:
			return fmt.Errorf("%s.context_window 不能为负数", prefix)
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
		MCPServers:         mergeMCPServers(global.MCPServers, project.MCPServers),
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
	if err := validateMCPServers(cfg.MCPServers); err != nil {
		return Config{}, false, fmt.Errorf("配置 %q: %w", path, err)
	}
	return cfg, true, nil
}

var mcpServerNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var environmentNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var headerNamePattern = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

func validateMCPServers(servers map[string]MCPServerConfig) error {
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		server := servers[name]
		prefix := fmt.Sprintf("mcp_servers[%q]", name)
		if !mcpServerNamePattern.MatchString(name) {
			return fmt.Errorf("%s 名称只能包含字母、数字、_ 或 -", prefix)
		}
		if server.Timeout != nil && server.Timeout.Value() <= 0 {
			return fmt.Errorf("%s.timeout 必须大于零", prefix)
		}
		for key := range server.Env {
			if !environmentNamePattern.MatchString(key) {
				return fmt.Errorf("%s.env 包含非法变量名 %q", prefix, key)
			}
		}
		for key := range server.Headers {
			if !headerNamePattern.MatchString(key) {
				return fmt.Errorf("%s.headers 包含非法 header 名 %q", prefix, key)
			}
		}
		switch server.Transport {
		case "stdio":
			if strings.TrimSpace(server.Command) == "" {
				return fmt.Errorf("%s.command 不能为空", prefix)
			}
			if server.URL != "" || len(server.Headers) > 0 {
				return fmt.Errorf("%s 的 stdio transport 不支持 url 或 headers", prefix)
			}
		case "streamable_http":
			parsed, err := url.ParseRequestURI(server.URL)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
				parsed.Host == "" || parsed.User != nil {
				return fmt.Errorf("%s.url 必须是合法的 http/https URL", prefix)
			}
			if server.Command != "" || len(server.Args) > 0 || len(server.Env) > 0 {
				return fmt.Errorf("%s 的 streamable_http transport 不支持 command、args 或 env", prefix)
			}
		default:
			return fmt.Errorf("%s.transport 必须是 stdio 或 streamable_http", prefix)
		}
	}
	return nil
}

func mergeMCPServers(
	global map[string]MCPServerConfig,
	project map[string]MCPServerConfig,
) []MCPServerConfig {
	merged := make(map[string]MCPServerConfig, len(global)+len(project))
	for name, server := range global {
		server.Name = name
		merged[name] = server
	}
	for name, server := range project {
		server.Name = name
		merged[name] = server
	}
	names := make([]string, 0, len(merged))
	for name := range merged {
		names = append(names, name)
	}
	sort.Strings(names)
	servers := make([]MCPServerConfig, 0, len(names))
	for _, name := range names {
		servers = append(servers, merged[name])
	}
	return servers
}
