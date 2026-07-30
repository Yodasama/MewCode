package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"mewcode/internal/config"
	"mewcode/internal/mcp"
	"mewcode/internal/permission"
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
	projectConfigPath, globalConfigPath, err := findConfigPaths()
	if err != nil {
		return err
	}
	cfg, err := config.LoadLayered(projectConfigPath, globalConfigPath)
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
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("获取用户目录失败: %w", err)
	}
	permissions, err := permission.NewManager(
		workspace,
		home,
		cfg.GlobalPermissions,
		cfg.ProjectPermissions,
		globalConfigPath,
		projectConfigPath,
	)
	if err != nil {
		return fmt.Errorf("初始化权限策略失败: %w", err)
	}
	registry := tool.NewRegistry()
	if err := tool.RegisterBuiltins(registry, workspace); err != nil {
		return fmt.Errorf("注册内置工具失败: %w", err)
	}
	mcpManager, mcpStatuses, err := mcp.ConnectAndRegister(
		context.Background(), cfg.MCPServers, registry, version,
	)
	if err != nil {
		return fmt.Errorf("初始化 MCP client 失败: %w", err)
	}
	if err := registry.Register(tool.NewSearchTools(registry)); err != nil {
		_ = mcpManager.Close()
		return fmt.Errorf("注册工具搜索失败: %w", err)
	}
	executor, err := tool.NewExecutor(registry)
	if err != nil {
		_ = mcpManager.Close()
		return fmt.Errorf("初始化工具执行器失败: %w", err)
	}
	executor.SetGuard(permissions)

	banner := prompt.RenderBanner(version, cwd)
	if len(mcpStatuses) > 0 {
		banner += "\n" + mcp.StatusSummary(mcpStatuses)
	}
	model := tui.New(
		cfg.Providers, banner, registry, executor, permissions,
	)
	runErr := model.Run()
	closeErr := mcpManager.Close()
	if runErr != nil {
		return runErr
	}
	return closeErr
}

func findConfigPath() (string, error) {
	localPath, globalPath, err := findConfigPaths()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(localPath); err == nil {
		return localPath, nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("检查项目配置 %q 失败: %w", localPath, err)
	}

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

func findConfigPaths() (string, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", fmt.Errorf("获取用户目录失败: %w", err)
	}
	return filepath.Join(".mewcode", "config.yaml"),
		filepath.Join(home, ".mewcode", "config.yaml"),
		nil
}
