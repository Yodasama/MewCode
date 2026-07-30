package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRemoteToolAdapterAndPublicName(t *testing.T) {
	transport := newFakeTransport()
	client, err := NewClient(transport, Implementation{Name: "test", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	remote, err := NewRemoteTool("server-one", ToolDefinition{
		Name:        "get.weather/current",
		Description: "Get weather",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}}}`),
	}, client, 12*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if remote.Name() != "mcp__server-one__get_weather_current" {
		t.Fatalf("public name = %q", remote.Name())
	}
	if remote.Timeout() != 12*time.Second ||
		!strings.Contains(remote.Description(), "[MCP server-one]") {
		t.Fatalf("adapter metadata 不完整")
	}
	go func() {
		request := <-transport.sent
		transport.incoming <- rpcResult(request.ID, map[string]any{
			"content": []map[string]string{{"type": "text", "text": "sunny"}},
		})
	}()
	result, err := remote.Execute(context.Background(), json.RawMessage(`{"city":"SZ"}`))
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "sunny" {
		t.Fatalf("output = %q", result.Output)
	}
}

func TestPublicToolNameIsStableAndBounded(t *testing.T) {
	name := PublicToolName(
		"server",
		strings.Repeat("very-long-tool-name.", 10),
	)
	if len(name) > maxPublicToolNameLength || !strings.HasPrefix(name, "mcp__server__") {
		t.Fatalf("name = %q len=%d", name, len(name))
	}
	if name != PublicToolName("server", strings.Repeat("very-long-tool-name.", 10)) {
		t.Fatal("工具名称不稳定")
	}
}

func TestRemoteToolOutputIsBoundedAndUTF8(t *testing.T) {
	output := strings.Repeat("界", maxRemoteToolOutput)
	limited := limitRemoteOutput(output)
	if len(limited) > maxRemoteToolOutput+64 ||
		!strings.HasSuffix(limited, "[output truncated]") {
		t.Fatalf("截断结果长度 = %d", len(limited))
	}
}

func TestFormatToolResultPreservesStructuredAndMultimodalContent(t *testing.T) {
	structured := CallToolResult{
		Content:           []Content{{Type: "image", Data: "placeholder", MIMEType: "image/png"}},
		StructuredContent: json.RawMessage(`{"value":42}`),
	}
	output, err := formatToolResult(structured)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, `"structuredContent":{"value":42}`) ||
		!strings.Contains(output, `"type":"image"`) {
		t.Fatalf("output = %s", output)
	}
}

func TestRemoteToolConvertsMCPIsError(t *testing.T) {
	transport := newFakeTransport()
	client, err := NewClient(transport, Implementation{Name: "test", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	remote, err := NewRemoteTool("server", ToolDefinition{
		Name: "fails", InputSchema: json.RawMessage(`{"type":"object"}`),
	}, client, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		request := <-transport.sent
		transport.incoming <- rpcResult(request.ID, map[string]any{
			"content": []map[string]string{{"type": "text", "text": "remote failure"}},
			"isError": true,
		})
	}()
	if _, err := remote.Execute(context.Background(), json.RawMessage(`{}`)); err == nil ||
		!strings.Contains(err.Error(), "remote failure") {
		t.Fatalf("error = %v", err)
	}
}
