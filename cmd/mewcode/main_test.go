package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindConfigPathPrefersLocal(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	chdir(t, workspace)

	local := filepath.Join(workspace, ".mewcode", "config.yaml")
	global := filepath.Join(home, ".mewcode", "config.yaml")
	writeTestFile(t, local)
	writeTestFile(t, global)

	got, err := findConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(".mewcode", "config.yaml") {
		t.Fatalf("findConfigPath() = %q", got)
	}
}

func TestFindConfigPathFallsBackToGlobal(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	chdir(t, workspace)

	global := filepath.Join(home, ".mewcode", "config.yaml")
	writeTestFile(t, global)

	got, err := findConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if got != global {
		t.Fatalf("findConfigPath() = %q，期望 %q", got, global)
	}
}

func TestFindConfigPathMissing(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	chdir(t, workspace)

	_, err := findConfigPath()
	if err == nil || !strings.Contains(err.Error(), "全局配置") {
		t.Fatalf("findConfigPath() error = %v", err)
	}
}

func chdir(t *testing.T, path string) {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(previous); err != nil {
			t.Errorf("恢复工作目录失败: %v", err)
		}
	})
}

func writeTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("providers: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
