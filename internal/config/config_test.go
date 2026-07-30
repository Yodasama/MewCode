package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name: "合法配置",
			content: `providers:
  - name: test
    protocol: anthropic
    model: claude-test
    base_url: ""
    api_key: secret-placeholder
    thinking: true
`,
		},
		{name: "非法 YAML", content: "providers: [", wantErr: "解析配置"},
		{name: "空列表", content: "providers: []", wantErr: "providers 不能为空"},
		{
			name: "缺少密钥",
			content: `providers:
  - name: test
    protocol: openai
    model: test-model
`,
			wantErr: "providers[0].api_key 不能为空",
		},
		{
			name: "非法协议",
			content: `providers:
  - name: test
    protocol: other
    model: test-model
    api_key: placeholder
`,
			wantErr: "providers[0].protocol 必须是 anthropic 或 openai",
		},
		{
			name: "未知字段",
			content: `providers:
  - name: test
    protocol: openai
    model: test-model
    api_key: placeholder
    extra: value
`,
			wantErr: "field extra not found",
		},
		{
			name: "权限未知字段",
			content: `providers:
  - name: test
    protocol: openai
    model: test-model
    api_key: placeholder
permissions:
  mode: default
  extra: value
`,
			wantErr: "field extra not found",
		},
		{
			name: "非法权限模式",
			content: `providers:
  - name: test
    protocol: openai
    model: test-model
    api_key: placeholder
permissions:
  mode: unsafe
`,
			wantErr: "permissions.mode",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Load() error = %v", err)
				}
				if len(cfg.Providers) != 1 {
					t.Fatalf("providers 数量 = %d，期望 1", len(cfg.Providers))
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Load() error = %v，期望包含 %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadMissingFile(t *testing.T) {
	t.Parallel()
	_, err := Load(filepath.Join(t.TempDir(), "missing.yaml"))
	if err == nil || !strings.Contains(err.Error(), "读取配置") {
		t.Fatalf("Load() error = %v，期望文件读取错误", err)
	}
}

func TestLoadLayeredUsesProjectProvidersAndKeepsPermissionScopes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	globalPath := filepath.Join(root, "global.yaml")
	projectPath := filepath.Join(root, "project.yaml")
	if err := os.WriteFile(globalPath, []byte(`providers:
  - name: global
    protocol: openai
    model: global-model
    api_key: placeholder
permissions:
  mode: strict
  rules:
    - tool: bash
      action: deny
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath, []byte(`providers:
  - name: project
    protocol: anthropic
    model: project-model
    api_key: placeholder
permissions:
  mode: permissive
  rules:
    - tool: read_file
      path: "docs/**"
      action: allow
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadLayered(projectPath, globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers[0].Name != "project" {
		t.Fatalf("provider = %s", cfg.Providers[0].Name)
	}
	if cfg.GlobalPermissions.Mode != "strict" ||
		cfg.ProjectPermissions.Mode != "permissive" {
		t.Fatalf("权限 scope 丢失: %#v", cfg)
	}
}

func TestLoadLayeredAllowsPermissionsOnlyProject(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	globalPath := filepath.Join(root, "global.yaml")
	projectPath := filepath.Join(root, "project.yaml")
	if err := os.WriteFile(globalPath, []byte(`providers:
  - name: global
    protocol: openai
    model: model
    api_key: placeholder
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath, []byte(`permissions:
  mode: strict
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadLayered(projectPath, globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers[0].Name != "global" || cfg.ProjectPermissions.Mode != "strict" {
		t.Fatalf("分层配置错误: %#v", cfg)
	}
}

func TestLoadMCPServersAndValidateTransportFields(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		server  string
		wantErr string
	}{
		{
			name: "stdio",
			server: `transport: stdio
    command: node
    args: ["server.js"]
    env:
      TOKEN: "${TOKEN}"
    timeout: 12s`,
		},
		{
			name: "streamable HTTP",
			server: `transport: streamable_http
    url: https://example.test/mcp
    headers:
      Authorization: "Bearer ${TOKEN}"
    timeout: 45s`,
		},
		{
			name: "未知 transport",
			server: `transport: websocket
    url: https://example.test/mcp`,
			wantErr: "transport 必须是",
		},
		{
			name: "stdio 混入 URL",
			server: `transport: stdio
    command: node
    url: https://example.test/mcp`,
			wantErr: "不支持 url",
		},
		{
			name: "HTTP 混入 command",
			server: `transport: streamable_http
    url: https://example.test/mcp
    command: node`,
			wantErr: "不支持 command",
		},
		{
			name: "非法 timeout",
			server: `transport: stdio
    command: node
    timeout: 0s`,
			wantErr: "timeout 必须大于零",
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			content := `providers:
  - name: test
    protocol: openai
    model: test
    api_key: placeholder
mcp_servers:
  example:
    ` + tt.server + "\n"
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Load() error = %v，期望包含 %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.MCPServers["example"].Timeout == nil {
				t.Fatal("timeout 未解析")
			}
		})
	}
}

func TestLoadLayeredMergesMCPServersByName(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	globalPath := filepath.Join(root, "global.yaml")
	projectPath := filepath.Join(root, "project.yaml")
	if err := os.WriteFile(globalPath, []byte(`providers:
  - name: global
    protocol: openai
    model: model
    api_key: placeholder
mcp_servers:
  shared:
    transport: stdio
    command: global-command
  global-only:
    transport: streamable_http
    url: https://global.example/mcp
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath, []byte(`mcp_servers:
  shared:
    transport: stdio
    command: project-command
  project-only:
    transport: stdio
    command: project-only-command
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadLayered(projectPath, globalPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.MCPServers) != 3 {
		t.Fatalf("MCP servers = %#v", cfg.MCPServers)
	}
	byName := make(map[string]MCPServerConfig)
	for _, server := range cfg.MCPServers {
		byName[server.Name] = server
	}
	if byName["shared"].Command != "project-command" ||
		byName["global-only"].URL != "https://global.example/mcp" ||
		byName["project-only"].Command != "project-only-command" {
		t.Fatalf("MCP merge = %#v", byName)
	}
}

func TestProviderContextWindow(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(`providers:
  - name: test
    protocol: openai
    model: model
    api_key: placeholder
    context_window: 128000
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers[0].ContextWindow != 128000 {
		t.Fatalf("context_window = %d", cfg.Providers[0].ContextWindow)
	}

	if err := os.WriteFile(path, []byte(`providers:
  - name: test
    protocol: openai
    model: model
    api_key: placeholder
    context_window: -1
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "context_window") {
		t.Fatalf("负 context_window error = %v", err)
	}
}
