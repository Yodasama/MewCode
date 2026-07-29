package tool

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestSearchTools(t *testing.T) {
	root, workspace := testWorkspace(t)
	_ = root
	registry := NewRegistry()
	if err := RegisterBuiltins(registry, workspace); err != nil {
		t.Fatal(err)
	}
	search := NewSearchTools(registry)
	if err := registry.Register(search); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(search.Description(), `"properties"`) {
		t.Fatal("轻量目录不应包含完整 Schema")
	}
	if !strings.Contains(search.Description(), "read_file") {
		t.Fatal("轻量目录缺少 read_file")
	}

	result, err := search.Execute(
		context.Background(),
		json.RawMessage(`{"query":"read_file grep"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	var output SearchToolsOutput
	if err := json.Unmarshal([]byte(result.Output), &output); err != nil {
		t.Fatal(err)
	}
	if len(output.Tools) < 2 || output.Tools[0].Name == SearchToolsName {
		t.Fatalf("搜索结果 = %+v", output.Tools)
	}
	names := make(map[string]bool)
	for _, summary := range output.Tools {
		names[summary.Name] = true
	}
	if !names["read_file"] || !names["grep"] || names[SearchToolsName] {
		t.Fatalf("搜索结果 = %+v", output.Tools)
	}

	result, err = search.Execute(
		context.Background(),
		json.RawMessage(`{"query":"完全无关能力xyz"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(result.Output), &output); err != nil {
		t.Fatal(err)
	}
	if len(output.Tools) != 0 {
		t.Fatalf("无匹配结果 = %+v", output.Tools)
	}

	_, err = search.Execute(context.Background(), json.RawMessage(`{"query":""}`))
	assertErrorKind(t, err, ErrInvalidInput)
}
