package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mewcode/internal/config"
	"mewcode/internal/prompt"
)

func TestOpenAIStream(t *testing.T) {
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
		fmt.Fprint(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[]}`+"\n\n")
		fmt.Fprint(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"你好"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"世界"},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"gpt-test","choices":[],"usage":{"prompt_tokens":120,"completion_tokens":8,"total_tokens":128,"prompt_tokens_details":{"cached_tokens":90,"cache_write_tokens":10}}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	provider := newOpenAIProvider(config.ProviderConfig{
		Name: "test", Protocol: "openai", Model: "gpt-test",
		BaseURL: server.URL + "/v1", APIKey: "placeholder", Thinking: true,
	})
	events := collectEvents(t, provider.Stream(context.Background(), StreamRequest{
		Messages: []Message{
			{Role: RoleInstruction, Content: `<system-reminder type="environment">env</system-reminder>`},
			{Role: "user", Content: "第一问"},
			{Role: "assistant", Content: "第一答"},
			{Role: "user", Content: "第二问"},
		},
		Tools: []ToolDefinition{{
			Name: "search_tools", Description: "搜索工具",
			InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`),
		}},
	}))

	if got := eventText(events); got != "你好世界" {
		t.Fatalf("正文 = %q，期望 %q", got, "你好世界")
	}
	if len(events) == 0 || events[len(events)-1].Done == nil {
		t.Fatalf("最后事件 = %#v，期望 Done", events)
	}
	if usage := events[len(events)-1].Done.Usage; usage.InputTokens != 120 ||
		usage.OutputTokens != 8 || usage.CacheReadInputTokens != 90 ||
		usage.CacheCreationInputTokens != 10 {
		t.Fatalf("usage = %#v", usage)
	}

	body := <-requestBody
	if body["model"] != "gpt-test" {
		t.Fatalf("model = %#v", body["model"])
	}
	if stream, ok := body["stream"].(bool); !ok || !stream {
		t.Fatalf("stream = %#v", body["stream"])
	}
	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 5 {
		t.Fatalf("messages = %#v", body["messages"])
	}
	first, ok := messages[0].(map[string]any)
	if !ok || first["role"] != "system" {
		t.Fatalf("首条消息 = %#v", messages[0])
	}
	if content, ok := first["content"].(string); !ok || content != prompt.SystemPrompt {
		t.Fatalf("固定系统提示词错误: %#v", first["content"])
	}
	instruction, ok := messages[1].(map[string]any)
	if !ok || instruction["role"] != "system" ||
		!strings.Contains(instruction["content"].(string), `type="environment"`) {
		t.Fatalf("instruction 映射错误: %#v", messages[1])
	}
	if _, exists := body["thinking"]; exists {
		t.Fatalf("OpenAI 请求不应包含 thinking: %#v", body)
	}
	if body["tool_choice"] != "auto" {
		t.Fatalf("tool_choice = %#v", body["tool_choice"])
	}
	if tools, ok := body["tools"].([]any); !ok || len(tools) != 1 {
		t.Fatalf("tools = %#v", body["tools"])
	}
	streamOptions, ok := body["stream_options"].(map[string]any)
	if !ok || streamOptions["include_usage"] != true {
		t.Fatalf("stream_options = %#v", body["stream_options"])
	}
}

func TestOpenAIPreservesDeepSeekReasoningAndToolCalls(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"deepseek","choices":[{"index":0,"delta":{"reasoning_content":"分析"}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"deepseek","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call-1","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}]}}]}`+"\n\n")
		fmt.Fprint(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"deepseek","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"README.md\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	provider := newOpenAIProvider(config.ProviderConfig{
		Name: "deepseek", Protocol: "openai", Model: "deepseek-chat",
		BaseURL: server.URL + "/v1", APIKey: "placeholder",
	})
	events := collectEvents(t, provider.Stream(context.Background(), StreamRequest{
		Messages: []Message{{Role: "user", Content: "读取 README"}},
	}))
	completion := events[len(events)-1].Done
	if completion == nil {
		t.Fatalf("缺少完成事件: %#v", events)
	}
	if completion.Message.ReasoningContent != "分析" {
		t.Fatalf("reasoning_content = %q", completion.Message.ReasoningContent)
	}
	if got := eventThinking(events); got != "分析" {
		t.Fatalf("thinking 事件 = %q", got)
	}
	if len(completion.Message.ToolCalls) != 1 {
		t.Fatalf("tool_calls = %#v", completion.Message.ToolCalls)
	}
	call := completion.Message.ToolCalls[0]
	if call.ID != "call-1" || call.Name != "read_file" || string(call.Arguments) != `{"path":"README.md"}` {
		t.Fatalf("tool call = %#v", call)
	}

	encoded, err := json.Marshal(openAIMessages(Message{
		Role: "assistant", ReasoningContent: "分析", ToolCalls: []ToolCall{call},
	})[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"reasoning_content":"分析"`) {
		t.Fatalf("assistant 消息没有回传 reasoning_content: %s", encoded)
	}
}

func TestOpenAIStreamHTTPError(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":{"message":"bad key","type":"invalid_request_error"}}`, http.StatusUnauthorized)
	}))
	defer server.Close()

	provider := newOpenAIProvider(config.ProviderConfig{
		Name: "test", Protocol: "openai", Model: "gpt-test",
		BaseURL: server.URL + "/v1", APIKey: "placeholder",
	})
	events := collectEvents(t, provider.Stream(context.Background(), StreamRequest{
		Messages: []Message{{Role: "user", Content: "hi"}},
	}))
	if len(events) != 1 || events[0].Err == nil || events[0].Done != nil {
		t.Fatalf("错误事件 = %#v", events)
	}
}

func TestOpenAIParsesDeepSeekCacheUsage(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"deepseek","choices":[{"index":0,"delta":{"content":"完成"},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, `data: {"id":"chatcmpl-test","object":"chat.completion.chunk","created":1,"model":"deepseek","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":5,"total_tokens":105,"prompt_cache_hit_tokens":70,"prompt_cache_miss_tokens":30}}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	provider := newOpenAIProvider(config.ProviderConfig{
		Name: "deepseek", Protocol: "openai", Model: "deepseek-chat",
		BaseURL: server.URL + "/v1", APIKey: "placeholder",
	})
	events := collectEvents(t, provider.Stream(context.Background(), StreamRequest{
		Messages: []Message{{Role: RoleUser, Content: "测试"}},
	}))
	usage := events[len(events)-1].Done.Usage
	if usage.CacheReadInputTokens != 70 || usage.CacheCreationInputTokens != 30 {
		t.Fatalf("DeepSeek cache usage = %#v", usage)
	}
}
