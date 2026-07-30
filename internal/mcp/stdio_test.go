package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

func TestStdioTransportRunsMCPServerAndReusesProcess(t *testing.T) {
	transport, err := NewStdioTransport(context.Background(), StdioOptions{
		Command: os.Args[0],
		Args:    []string{"-test.run=TestMCPStdioHelperProcess"},
		Env:     map[string]string{"MEWCODE_MCP_HELPER": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(transport, Implementation{Name: "test", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("tools = %#v", tools)
	}
	for _, input := range []string{"one", "two"} {
		result, err := client.CallTool(
			ctx, "echo", json.RawMessage(fmt.Sprintf(`{"text":%q}`, input)),
		)
		if err != nil {
			t.Fatal(err)
		}
		if result.Content[0].Text != input {
			t.Fatalf("echo = %#v", result)
		}
	}
	var group sync.WaitGroup
	for index := 0; index < 8; index++ {
		group.Add(1)
		go func(value int) {
			defer group.Done()
			text := fmt.Sprintf("parallel-%d", value)
			result, callErr := client.CallTool(
				ctx, "echo", json.RawMessage(fmt.Sprintf(`{"text":%q}`, text)),
			)
			if callErr != nil || result.Content[0].Text != text {
				t.Errorf("parallel result = %#v, err = %v", result, callErr)
			}
		}(index)
	}
	group.Wait()
}

func TestStdioTransportInvalidOutputClosesIncoming(t *testing.T) {
	transport, err := NewStdioTransport(context.Background(), StdioOptions{
		Command: os.Args[0],
		Args:    []string{"-test.run=TestMCPStdioHelperProcess"},
		Env: map[string]string{
			"MEWCODE_MCP_HELPER":         "1",
			"MEWCODE_MCP_INVALID_OUTPUT": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transport.Close() }()
	if err := transport.Send(context.Background(), Message{
		JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "initialize",
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case _, ok := <-transport.Incoming():
		if ok {
			t.Fatal("非法 stdout 不应产生有效消息")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("非法 stdout 未终止 transport")
	}
}

func TestMCPStdioHelperProcess(t *testing.T) {
	if os.Getenv("MEWCODE_MCP_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		var message Message
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			os.Exit(2)
		}
		switch message.Method {
		case "initialize":
			_, _ = fmt.Fprintln(os.Stderr, "MCP helper log")
			if os.Getenv("MEWCODE_MCP_INVALID_OUTPUT") == "1" {
				_, _ = fmt.Fprintln(os.Stdout, "not-json")
				continue
			}
			_ = encoder.Encode(rpcResult(message.ID, map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]string{"name": "stdio", "version": "1"},
			}))
		case "notifications/initialized", "notifications/cancelled":
		case "tools/list":
			if os.Getenv("MEWCODE_MCP_INVALID_SCHEMA") == "1" {
				_ = encoder.Encode(rpcResult(message.ID, map[string]any{
					"tools": []map[string]any{
						{
							"name": "valid", "description": "valid",
							"inputSchema": map[string]any{"type": "object"},
						},
						{
							"name": "invalid", "description": "invalid",
							"inputSchema": "not-an-object",
						},
					},
				}))
				continue
			}
			_ = encoder.Encode(rpcResult(message.ID, map[string]any{
				"tools": []map[string]any{{
					"name": "echo", "description": "echo text",
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"text": map[string]string{"type": "string"},
						},
					},
				}},
			}))
		case "tools/call":
			var params struct {
				Arguments struct {
					Text string `json:"text"`
				} `json:"arguments"`
			}
			_ = json.Unmarshal(message.Params, &params)
			_ = encoder.Encode(rpcResult(message.ID, map[string]any{
				"content": []map[string]string{{
					"type": "text", "text": params.Arguments.Text,
				}},
			}))
		}
	}
	os.Exit(0)
}
