package llm

import (
	"context"
	"encoding/json"
	"fmt"

	"mewcode/internal/config"
	"mewcode/internal/prompt"
)

const (
	RoleUser        = "user"
	RoleAssistant   = "assistant"
	RoleTool        = "tool"
	RoleInstruction = "instruction"
)

type ToolDefinition struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

type ToolResult struct {
	ToolCallID    string
	Name          string
	Output        string
	IsError       bool
	StoredPath    string
	OriginalBytes int
}

type ReasoningBlock struct {
	Text         string
	Signature    string
	RedactedData string
}

// Message 是协议无关的结构化消息。
type Message struct {
	Role             string
	Content          string
	ReasoningContent string
	Reasoning        []ReasoningBlock
	ToolCalls        []ToolCall
	ToolResults      []ToolResult
	Synthetic        bool
	VerbatimUsers    []string
}

type StreamRequest struct {
	Messages     []Message
	Tools        []ToolDefinition
	SystemPrompt string
	// AdditionalInstruction 为 ch04 兼容字段。新代码应使用 RoleInstruction 消息。
	AdditionalInstruction string
}

// Usage 是协议无关的 token 与 prompt cache 指标。
type Usage struct {
	InputTokens              int64
	OutputTokens             int64
	CacheReadInputTokens     int64
	CacheCreationInputTokens int64
}

func (u Usage) Add(other Usage) Usage {
	u.InputTokens += other.InputTokens
	u.OutputTokens += other.OutputTokens
	u.CacheReadInputTokens += other.CacheReadInputTokens
	u.CacheCreationInputTokens += other.CacheCreationInputTokens
	return u
}

func (u Usage) Empty() bool {
	return u == (Usage{})
}

type Completion struct {
	Message    Message
	StopReason string
	Usage      Usage
}

// StreamEvent 是 provider 向 TUI 输出的统一流事件。
type StreamEvent struct {
	TextDelta     string
	ThinkingDelta string
	Done          *Completion
	Err           error
}

// Provider 定义所有 LLM 后端必须实现的能力。
type Provider interface {
	Name() string
	Model() string
	Stream(context.Context, StreamRequest) <-chan StreamEvent
}

// ContextWindowProvider 可选暴露模型上下文窗口；零表示未配置。
type ContextWindowProvider interface {
	ContextWindow() int64
}

// New 根据配置创建对应协议的 provider。
func New(cfg config.ProviderConfig) (Provider, error) {
	switch cfg.Protocol {
	case "anthropic":
		return newAnthropicProvider(cfg), nil
	case "openai":
		return newOpenAIProvider(cfg), nil
	default:
		return nil, fmt.Errorf("不支持的 protocol %q", cfg.Protocol)
	}
}

func requestSystemPrompt(request StreamRequest) string {
	if request.SystemPrompt != "" {
		return request.SystemPrompt
	}
	return prompt.SystemPrompt
}

func sendEvent(ctx context.Context, ch chan<- StreamEvent, event StreamEvent) bool {
	select {
	case ch <- event:
		return true
	case <-ctx.Done():
		return false
	}
}
