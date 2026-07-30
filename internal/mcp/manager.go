package mcp

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"mewcode/internal/config"
	"mewcode/internal/tool"
)

const defaultServerTimeout = 30 * time.Second

type ServerStatus struct {
	Name      string
	Transport string
	ToolCount int
	Err       error
}

// Manager 为每个配置的 server 缓存一个已握手 Client。
type Manager struct {
	mu      sync.Mutex
	clients map[string]*Client
	closed  bool
}

func ConnectAndRegister(
	ctx context.Context,
	servers []config.MCPServerConfig,
	registry *tool.Registry,
	clientVersion string,
) (*Manager, []ServerStatus, error) {
	if registry == nil {
		return nil, nil, fmt.Errorf("MCP Registry 不能为空")
	}
	manager := &Manager{clients: make(map[string]*Client)}
	statuses := make([]ServerStatus, 0, len(servers))
	for _, server := range servers {
		status := ServerStatus{Name: server.Name, Transport: server.Transport}
		client, definitions, err := connectServer(ctx, server, clientVersion)
		if err != nil {
			status.Err = err
			statuses = append(statuses, status)
			continue
		}
		timeout := serverTimeout(server)
		remoteTools := make([]*RemoteTool, 0, len(definitions))
		seen := make(map[string]bool, len(definitions))
		for _, definition := range definitions {
			remoteTool, buildErr := NewRemoteTool(
				server.Name, definition, client, timeout,
			)
			if buildErr != nil {
				err = buildErr
				break
			}
			if seen[remoteTool.Name()] {
				err = fmt.Errorf(
					"MCP server %q 的工具名规范化后冲突: %s",
					server.Name, remoteTool.Name(),
				)
				break
			}
			if _, lookupErr := registry.Get(remoteTool.Name()); lookupErr == nil {
				err = fmt.Errorf("MCP tool 名称已注册: %s", remoteTool.Name())
				break
			}
			seen[remoteTool.Name()] = true
			remoteTools = append(remoteTools, remoteTool)
		}
		if err == nil {
			for _, remoteTool := range remoteTools {
				if registerErr := registry.Register(remoteTool); registerErr != nil {
					err = registerErr
					break
				}
			}
		}
		if err != nil {
			_ = client.Close()
			status.Err = err
			statuses = append(statuses, status)
			continue
		}
		manager.clients[server.Name] = client
		status.ToolCount = len(remoteTools)
		statuses = append(statuses, status)
	}
	return manager, statuses, nil
}

func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	clients := m.clients
	m.clients = make(map[string]*Client)
	m.mu.Unlock()

	names := make([]string, 0, len(clients))
	for name := range clients {
		names = append(names, name)
	}
	sort.Strings(names)
	var failures []string
	for _, name := range names {
		if err := clients[name].Close(); err != nil {
			failures = append(failures, name+": "+err.Error())
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("关闭 MCP server 失败: %s", strings.Join(failures, "; "))
	}
	return nil
}

func StatusSummary(statuses []ServerStatus) string {
	if len(statuses) == 0 {
		return "MCP: no servers configured"
	}
	parts := make([]string, 0, len(statuses))
	for _, status := range statuses {
		if status.Err != nil {
			parts = append(parts, fmt.Sprintf("%s unavailable (%v)", status.Name, status.Err))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s connected (%d tools)", status.Name, status.ToolCount))
	}
	return "MCP: " + strings.Join(parts, " · ")
}

func connectServer(
	parent context.Context,
	server config.MCPServerConfig,
	clientVersion string,
) (*Client, []ToolDefinition, error) {
	timeout := serverTimeout(server)
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	var transport Transport
	var err error
	switch server.Transport {
	case "stdio":
		environment, expandErr := expandValues(server.Env)
		if expandErr != nil {
			return nil, nil, fmt.Errorf("MCP server %q env: %w", server.Name, expandErr)
		}
		transport, err = NewStdioTransport(parent, StdioOptions{
			Command: server.Command,
			Args:    append([]string(nil), server.Args...),
			Env:     environment,
		})
	case "streamable_http":
		headers, expandErr := expandValues(server.Headers)
		if expandErr != nil {
			return nil, nil, fmt.Errorf("MCP server %q headers: %w", server.Name, expandErr)
		}
		transport, err = NewHTTPTransport(parent, HTTPOptions{
			URL:     server.URL,
			Headers: headers,
		})
	default:
		err = fmt.Errorf("未知 MCP transport %q", server.Transport)
	}
	if err != nil {
		return nil, nil, err
	}
	client, err := NewClient(transport, Implementation{
		Name: "mewcode", Version: clientVersion,
	})
	if err != nil {
		_ = transport.Close()
		return nil, nil, err
	}
	if _, err := client.Initialize(ctx); err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("MCP server %q: %w", server.Name, err)
	}
	definitions, err := client.ListTools(ctx)
	if err != nil {
		_ = client.Close()
		return nil, nil, fmt.Errorf("MCP server %q: %w", server.Name, err)
	}
	return client, definitions, nil
}

func serverTimeout(server config.MCPServerConfig) time.Duration {
	if server.Timeout != nil && server.Timeout.Value() > 0 {
		return server.Timeout.Value()
	}
	return defaultServerTimeout
}

func expandValues(values map[string]string) (map[string]string, error) {
	expanded := make(map[string]string, len(values))
	for key, value := range values {
		var expandErr error
		result := environmentReference.ReplaceAllStringFunc(value, func(reference string) string {
			name := reference[2 : len(reference)-1]
			resolved, ok := os.LookupEnv(name)
			if !ok && expandErr == nil {
				expandErr = fmt.Errorf("环境变量 %s 未设置", name)
			}
			return resolved
		})
		if expandErr != nil {
			return nil, expandErr
		}
		expanded[key] = result
	}
	return expanded, nil
}

var environmentReference = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)
