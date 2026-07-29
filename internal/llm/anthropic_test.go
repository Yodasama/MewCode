package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mewcode/internal/config"
)

func TestAnthropicStreamFiltersThinking(t *testing.T) {
	t.Parallel()

	requestBody := make(chan map[string]any, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		requestBody <- body
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, `data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"秘密思考"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, `data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"你好"}}`+"\n\n")
		fmt.Fprint(w, "event: content_block_delta\n")
		fmt.Fprint(w, `data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"世界"}}`+"\n\n")
		fmt.Fprint(w, "event: message_stop\n")
		fmt.Fprint(w, `data: {"type":"message_stop"}`+"\n\n")
	}))
	defer server.Close()

	provider := newAnthropicProvider(config.ProviderConfig{
		Name: "test", Protocol: "anthropic", Model: "claude-test",
		BaseURL: server.URL, APIKey: "placeholder", Thinking: true,
	})
	events := collectEvents(t, provider.Stream(context.Background(), StreamRequest{Messages: []Message{
		{Role: RoleInstruction, Content: `<system-reminder type="environment">env</system-reminder>`},
		{Role: "user", Content: "第一问"},
		{Role: "assistant", Content: "第一答"},
		{Role: "user", Content: "第二问"},
	}, Tools: []ToolDefinition{{
		Name: "search_tools", Description: "搜索工具",
		InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
	}}}))

	if got := eventText(events); got != "你好世界" {
		t.Fatalf("正文 = %q，期望 %q", got, "你好世界")
	}
	if strings.Contains(eventText(events), "秘密思考") {
		t.Fatal("thinking delta 被输出")
	}
	if len(events) == 0 || events[len(events)-1].Done == nil {
		t.Fatalf("最后事件 = %#v，期望 Done", events)
	}

	body := <-requestBody
	if body["model"] != "claude-test" || body["max_tokens"] != float64(anthropicMaxTokens) {
		t.Fatalf("请求参数错误: %#v", body)
	}
	thinking, ok := body["thinking"].(map[string]any)
	if !ok || thinking["type"] != "enabled" || thinking["budget_tokens"] != float64(anthropicThinkingBudget) {
		t.Fatalf("thinking 参数错误: %#v", body["thinking"])
	}
	if stream, ok := body["stream"].(bool); !ok || !stream {
		t.Fatalf("stream 参数 = %#v", body["stream"])
	}
	system, ok := body["system"].([]any)
	if !ok || len(system) != 1 {
		t.Fatalf("system 参数 = %#v", body["system"])
	}
	encodedSystem, _ := json.Marshal(body["system"])
	if !strings.Contains(string(encodedSystem), "你是 MewCode") ||
		!strings.Contains(string(encodedSystem), `"cache_control"`) ||
		!strings.Contains(string(encodedSystem), `"type":"ephemeral"`) {
		t.Fatalf("固定 system 或 cache breakpoint 错误: %s", encodedSystem)
	}
	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 4 {
		t.Fatalf("messages 参数 = %#v", body["messages"])
	}
	encodedInstruction, _ := json.Marshal(messages[0])
	if !strings.Contains(string(encodedInstruction), `system-reminder`) {
		t.Fatalf("instruction 映射错误: %s", encodedInstruction)
	}
	encodedTools, _ := json.Marshal(body["tools"])
	if !strings.Contains(string(encodedTools), `"cache_control"`) ||
		!strings.Contains(string(encodedTools), `"type":"ephemeral"`) {
		t.Fatalf("工具缺少 cache breakpoint: %s", encodedTools)
	}
}

func TestAnthropicStreamHTTPError(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"type":"error","error":{"type":"authentication_error","message":"bad key"}}`, http.StatusUnauthorized)
	}))
	defer server.Close()

	provider := newAnthropicProvider(config.ProviderConfig{
		Name: "test", Protocol: "anthropic", Model: "claude-test",
		BaseURL: server.URL, APIKey: "placeholder",
	})
	events := collectEvents(t, provider.Stream(context.Background(), StreamRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}))
	if len(events) != 1 || events[0].Err == nil || events[0].Done != nil {
		t.Fatalf("错误事件 = %#v", events)
	}
}

func TestAnthropicStructuredMessagesKeepThinkingAndToolBlocks(t *testing.T) {
	t.Parallel()
	assistant := anthropicMessages(Message{
		Role: "assistant",
		Reasoning: []ReasoningBlock{
			{Text: "分析", Signature: "signature"},
			{RedactedData: "redacted-data"},
		},
		Content: "准备读取",
		ToolCalls: []ToolCall{{
			ID: "call-1", Name: "read_file", Arguments: json.RawMessage(`{"path":"README.md"}`),
		}},
	})
	toolResult := anthropicMessages(Message{
		Role: "tool",
		ToolResults: []ToolResult{{
			ToolCallID: "call-1", Name: "read_file", Output: "读取失败", IsError: true,
		}},
	})
	encoded, err := json.Marshal(append(assistant, toolResult...))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		`"type":"thinking"`,
		`"signature":"signature"`,
		`"type":"redacted_thinking"`,
		`"type":"tool_use"`,
		`"name":"read_file"`,
		`"type":"tool_result"`,
		`"is_error":true`,
	} {
		if !strings.Contains(string(encoded), expected) {
			t.Fatalf("结构化消息缺少 %s: %s", expected, encoded)
		}
	}
}

func TestAnthropicAggregatesThinkingAndToolUse(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"message_start","message":{}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"分析"}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig123"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"redacted"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"call-1","name":"read_file","input":{}}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"README.md\"}"}}`,
			`{"type":"content_block_stop","index":2}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"input_tokens":100,"output_tokens":12,"cache_creation_input_tokens":20,"cache_read_input_tokens":80}}`,
			`{"type":"message_stop"}`,
		} {
			fmt.Fprintf(w, "event: message\n"+"data: %s\n\n", event)
		}
	}))
	defer server.Close()

	provider := newAnthropicProvider(config.ProviderConfig{
		Name: "test", Protocol: "anthropic", Model: "claude-test",
		BaseURL: server.URL, APIKey: "placeholder", Thinking: true,
	})
	events := collectEvents(t, provider.Stream(context.Background(), StreamRequest{
		Messages: []Message{{Role: "user", Content: "读取 README"}},
	}))
	completion := events[len(events)-1].Done
	if completion == nil {
		t.Fatalf("缺少完成事件: %#v", events)
	}
	if len(completion.Message.Reasoning) != 2 ||
		completion.Message.Reasoning[0].Text != "分析" ||
		completion.Message.Reasoning[0].Signature != "sig123" ||
		completion.Message.Reasoning[1].RedactedData != "redacted" {
		t.Fatalf("reasoning = %#v", completion.Message.Reasoning)
	}
	if got := eventThinking(events); got != "分析" {
		t.Fatalf("thinking 事件 = %q", got)
	}
	if len(completion.Message.ToolCalls) != 1 {
		t.Fatalf("tool calls = %#v", completion.Message.ToolCalls)
	}
	if usage := completion.Usage; usage.InputTokens != 100 || usage.OutputTokens != 12 ||
		usage.CacheCreationInputTokens != 20 || usage.CacheReadInputTokens != 80 {
		t.Fatalf("usage = %#v", usage)
	}
	call := completion.Message.ToolCalls[0]
	if call.ID != "call-1" || call.Name != "read_file" || string(call.Arguments) != `{"path":"README.md"}` {
		t.Fatalf("tool call = %#v", call)
	}
}

func collectEvents(t *testing.T, ch <-chan StreamEvent) []StreamEvent {
	t.Helper()
	var events []StreamEvent
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case event, ok := <-ch:
			if !ok {
				return events
			}
			events = append(events, event)
		case <-timer.C:
			t.Fatal("等待流结束超时")
		}
	}
}

func eventText(events []StreamEvent) string {
	var builder strings.Builder
	for _, event := range events {
		builder.WriteString(event.TextDelta)
	}
	return builder.String()
}

func eventThinking(events []StreamEvent) string {
	var builder strings.Builder
	for _, event := range events {
		builder.WriteString(event.ThinkingDelta)
	}
	return builder.String()
}
