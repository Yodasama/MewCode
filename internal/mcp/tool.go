package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"mewcode/internal/tool"
)

const maxPublicToolNameLength = 64
const maxRemoteToolOutput = 1 << 20

var invalidToolNameCharacter = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// RemoteTool 将 MCP tool 包装为 MewCode 现有 Tool interface。
type RemoteTool struct {
	publicName string
	serverName string
	remote     ToolDefinition
	client     *Client
	timeout    time.Duration
}

func NewRemoteTool(
	serverName string,
	remote ToolDefinition,
	client *Client,
	timeout time.Duration,
) (*RemoteTool, error) {
	if client == nil {
		return nil, fmt.Errorf("MCP client 不能为空")
	}
	if strings.TrimSpace(remote.Name) == "" {
		return nil, fmt.Errorf("MCP server %q 返回空工具名", serverName)
	}
	if len(remote.InputSchema) == 0 {
		remote.InputSchema = json.RawMessage(`{"type":"object","properties":{}}`)
	}
	var schemaValue map[string]any
	if err := json.Unmarshal(remote.InputSchema, &schemaValue); err != nil {
		return nil, fmt.Errorf("MCP tool %q inputSchema 非法: %w", remote.Name, err)
	}
	return &RemoteTool{
		publicName: PublicToolName(serverName, remote.Name),
		serverName: serverName,
		remote:     remote,
		client:     client,
		timeout:    timeout,
	}, nil
}

func (t *RemoteTool) Name() string {
	return t.publicName
}

func (t *RemoteTool) Description() string {
	description := strings.TrimSpace(t.remote.Description)
	if description == "" {
		description = "远端 MCP 工具 " + t.remote.Name
	}
	return fmt.Sprintf("[MCP %s] %s", t.serverName, description)
}

func (t *RemoteTool) InputSchema() json.RawMessage {
	return append(json.RawMessage(nil), t.remote.InputSchema...)
}

func (t *RemoteTool) Timeout() time.Duration {
	return t.timeout
}

func (t *RemoteTool) Execute(
	ctx context.Context,
	input json.RawMessage,
) (tool.Result, error) {
	result, err := t.client.CallTool(ctx, t.remote.Name, input)
	if err != nil {
		return tool.Result{}, err
	}
	output, err := formatToolResult(result)
	if err != nil {
		return tool.Result{}, err
	}
	output = limitRemoteOutput(output)
	if result.IsError {
		return tool.Result{}, fmt.Errorf("MCP tool %q 返回错误: %s", t.remote.Name, output)
	}
	return tool.Result{Output: output}, nil
}

func limitRemoteOutput(output string) string {
	if len(output) <= maxRemoteToolOutput {
		return output
	}
	output = output[:maxRemoteToolOutput]
	for !utf8.ValidString(output) {
		output = output[:len(output)-1]
	}
	return output + "\n[output truncated]"
}

func PublicToolName(serverName, remoteName string) string {
	base := "mcp__" + sanitizeToolName(serverName) + "__" + sanitizeToolName(remoteName)
	if len(base) <= maxPublicToolNameLength {
		return base
	}
	sum := sha256.Sum256([]byte(serverName + "\x00" + remoteName))
	suffix := "__" + hex.EncodeToString(sum[:4])
	return strings.TrimRight(base[:maxPublicToolNameLength-len(suffix)], "_") + suffix
}

func sanitizeToolName(value string) string {
	value = invalidToolNameCharacter.ReplaceAllString(strings.TrimSpace(value), "_")
	value = strings.Trim(value, "_")
	if value == "" {
		return "tool"
	}
	return value
}

func formatToolResult(result CallToolResult) (string, error) {
	if len(result.StructuredContent) > 0 {
		value, err := json.Marshal(result)
		if err != nil {
			return "", fmt.Errorf("编码 MCP structuredContent 失败: %w", err)
		}
		return string(value), nil
	}
	texts := make([]string, 0, len(result.Content))
	allText := len(result.Content) > 0
	for _, content := range result.Content {
		if content.Type != "text" {
			allText = false
			break
		}
		texts = append(texts, content.Text)
	}
	if allText {
		return strings.Join(texts, "\n"), nil
	}
	value, err := json.Marshal(result)
	if err != nil {
		return "", fmt.Errorf("编码 MCP tool result 失败: %w", err)
	}
	return string(value), nil
}
