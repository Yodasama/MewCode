package main

import (
	"fmt"
	"os"
	"path/filepath"

	"mewcode/internal/config"
	"mewcode/internal/prompt"
	"mewcode/internal/tool"
	"mewcode/internal/tui"
)

const version = "0.1.0"

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "MewCode: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	configPath, err := findConfigPath()
	if err != nil {
		return err
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("获取当前目录失败: %w", err)
	}
	workspace, err := tool.NewWorkspace(cwd)
	if err != nil {
		return fmt.Errorf("初始化工作区失败: %w", err)
	}
	registry := tool.NewRegistry()
	if err := tool.RegisterBuiltins(registry, workspace); err != nil {
		return fmt.Errorf("注册内置工具失败: %w", err)
	}
	if err := registry.Register(tool.NewSearchTools(registry)); err != nil {
		return fmt.Errorf("注册工具搜索失败: %w", err)
	}
	executor, err := tool.NewExecutor(registry)
	if err != nil {
		return fmt.Errorf("初始化工具执行器失败: %w", err)
	}

	model := tui.New(cfg.Providers, prompt.RenderBanner(version, cwd), registry, executor)
	return model.Run()
}

func findConfigPath() (string, error) {
	localPath := filepath.Join(".mewcode", "config.yaml")
	if _, err := os.Stat(localPath); err == nil {
		return localPath, nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("检查项目配置 %q 失败: %w", localPath, err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("获取用户目录失败: %w", err)
	}
	globalPath := filepath.Join(home, ".mewcode", "config.yaml")
	if _, err := os.Stat(globalPath); err == nil {
		return globalPath, nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("检查全局配置 %q 失败: %w", globalPath, err)
	}

	return "", fmt.Errorf(
		"未找到配置文件；请创建项目配置 %q，或全局配置 %q",
		localPath,
		globalPath,
	)
}
