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
