package mcp

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"mewcode/internal/config"
	"mewcode/internal/tool"
)

func TestManagerConnectsRegistersAndCachesStdioClient(t *testing.T) {
	timeout := config.Duration(3 * time.Second)
	registry := tool.NewRegistry()
	manager, statuses, err := ConnectAndRegister(
		context.Background(),
		[]config.MCPServerConfig{{
			Name:      "local",
			Transport: "stdio",
			Command:   os.Args[0],
			Args:      []string{"-test.run=TestMCPStdioHelperProcess"},
			Env:       map[string]string{"MEWCODE_MCP_HELPER": "1"},
			Timeout:   &timeout,
		}},
		registry,
		"test",
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	if len(statuses) != 1 || statuses[0].Err != nil || statuses[0].ToolCount != 1 {
		t.Fatalf("statuses = %#v", statuses)
	}
	registered, err := registry.Get("mcp__local__echo")
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"first", "second"} {
		result, err := registered.Execute(
			context.Background(),
			json.RawMessage(`{"text":"`+text+`"}`),
		)
		if err != nil {
			t.Fatal(err)
		}
		if result.Output != text {
			t.Fatalf("output = %q", result.Output)
		}
	}
}

func TestManagerIsolatesUnavailableServer(t *testing.T) {
	registry := tool.NewRegistry()
	manager, statuses, err := ConnectAndRegister(
		context.Background(),
		[]config.MCPServerConfig{{
			Name: "missing", Transport: "stdio",
			Command: "/definitely/missing/mcp-server",
		}},
		registry,
		"test",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.Close() }()
	if len(statuses) != 1 || statuses[0].Err == nil {
		t.Fatalf("statuses = %#v", statuses)
	}
	if summary := StatusSummary(statuses); !strings.Contains(summary, "missing unavailable") {
		t.Fatalf("summary = %q", summary)
	}
}

func TestExpandValuesRequiresReferencedEnvironment(t *testing.T) {
	t.Setenv("MCP_TEST_TOKEN", "placeholder")
	values, err := expandValues(map[string]string{
		"Authorization": "Bearer ${MCP_TEST_TOKEN}",
		"Literal":       "$NOT_EXPANDED",
	})
	if err != nil {
		t.Fatal(err)
	}
	if values["Authorization"] != "Bearer placeholder" ||
		values["Literal"] != "$NOT_EXPANDED" {
		t.Fatalf("expanded = %#v", values)
	}
	if _, err := expandValues(map[string]string{
		"Authorization": "${MCP_MISSING_TOKEN_FOR_TEST}",
	}); err == nil {
		t.Fatal("缺失环境变量未报错")
	}
}

func TestManagerDoesNotPartiallyRegisterInvalidServerTools(t *testing.T) {
	timeout := config.Duration(3 * time.Second)
	registry := tool.NewRegistry()
	manager, statuses, err := ConnectAndRegister(
		context.Background(),
		[]config.MCPServerConfig{{
			Name:      "invalid",
			Transport: "stdio",
			Command:   os.Args[0],
			Args:      []string{"-test.run=TestMCPStdioHelperProcess"},
			Env: map[string]string{
				"MEWCODE_MCP_HELPER":         "1",
				"MEWCODE_MCP_INVALID_SCHEMA": "1",
			},
			Timeout: &timeout,
		}},
		registry,
		"test",
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.Close() }()
	if len(statuses) != 1 || statuses[0].Err == nil {
		t.Fatalf("statuses = %#v", statuses)
	}
	if len(registry.List()) != 0 {
		t.Fatalf("留下半注册工具: %#v", registry.List())
	}
}
