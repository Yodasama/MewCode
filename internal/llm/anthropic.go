package llm

import (
	"context"
	"encoding/json"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"mewcode/internal/config"
)

const (
	anthropicMaxTokens      = 16000
	anthropicThinkingBudget = 10000
)

type anthropicProvider struct {
	cfg    config.ProviderConfig
	client anthropic.Client
}

func newAnthropicProvider(cfg config.ProviderConfig) *anthropicProvider {
	opts := []option.RequestOption{option.WithAPIKey(cfg.APIKey)}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	return &anthropicProvider{cfg: cfg, client: anthropic.NewClient(opts...)}
}

func (p *anthropicProvider) Name() string         { return p.cfg.Name }
func (p *anthropicProvider) Model() string        { return p.cfg.Model }
func (p *anthropicProvider) ContextWindow() int64 { return p.cfg.ContextWindow }

func (p *anthropicProvider) Stream(ctx context.Context, request StreamRequest) <-chan StreamEvent {
	events := make(chan StreamEvent)
	go func() {
		defer close(events)

		params := anthropic.MessageNewParams{
			Model:     anthropic.Model(p.cfg.Model),
			MaxTokens: anthropicMaxTokens,
			System: []anthropic.TextBlockParam{{
				Text:         requestSystemPrompt(request),
				CacheControl: anthropic.NewCacheControlEphemeralParam(),
			}},
		}
		if p.cfg.Thinking {
			params.Thinking = anthropic.ThinkingConfigParamOfEnabled(anthropicThinkingBudget)
		}
		if instruction := legacyInstruction(request.AdditionalInstruction); instruction != "" {
			params.Messages = append(params.Messages, anthropicMessages(Message{
				Role: RoleInstruction, Content: instruction,
			})...)
		}
		for _, message := range request.Messages {
			params.Messages = append(params.Messages, anthropicMessages(message)...)
		}
		for _, definition := range request.Tools {
			var schema anthropic.ToolInputSchemaParam
			if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
				sendEvent(ctx, events, StreamEvent{Err: err})
				return
			}
			toolParam := anthropic.ToolParam{
				Name:        definition.Name,
				Description: anthropic.String(definition.Description),
				InputSchema: schema,
			}
			params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfTool: &toolParam})
		}
		if len(params.Tools) > 0 && params.Tools[len(params.Tools)-1].OfTool != nil {
			params.Tools[len(params.Tools)-1].OfTool.CacheControl =
				anthropic.NewCacheControlEphemeralParam()
		}

		stream := p.client.Messages.NewStreaming(ctx, params)
		var accumulated anthropic.Message
		for stream.Next() {
			rawEvent := stream.Current()
			accumulated.Accumulate(rawEvent)
			event, ok := rawEvent.AsAny().(anthropic.ContentBlockDeltaEvent)
			if !ok {
				continue
			}
			switch delta := event.Delta.AsAny().(type) {
			case anthropic.TextDelta:
				if delta.Text != "" && !sendEvent(ctx, events, StreamEvent{TextDelta: delta.Text}) {
					return
				}
			case anthropic.ThinkingDelta:
				if delta.Thinking != "" && !sendEvent(ctx, events, StreamEvent{ThinkingDelta: delta.Thinking}) {
					return
				}
			}
		}
		if err := stream.Err(); err != nil {
			sendEvent(ctx, events, StreamEvent{Err: err})
			return
		}

		completion := Completion{
			Message:    Message{Role: RoleAssistant},
			StopReason: string(accumulated.StopReason),
			Usage: Usage{
				InputTokens:              accumulated.Usage.InputTokens,
				OutputTokens:             accumulated.Usage.OutputTokens,
				CacheReadInputTokens:     accumulated.Usage.CacheReadInputTokens,
				CacheCreationInputTokens: accumulated.Usage.CacheCreationInputTokens,
			},
		}
		for _, block := range accumulated.Content {
			switch value := block.AsAny().(type) {
			case anthropic.TextBlock:
				completion.Message.Content += value.Text
			case anthropic.ThinkingBlock:
				completion.Message.Reasoning = append(completion.Message.Reasoning, ReasoningBlock{
					Text: value.Thinking, Signature: value.Signature,
				})
			case anthropic.RedactedThinkingBlock:
				completion.Message.Reasoning = append(completion.Message.Reasoning, ReasoningBlock{
					RedactedData: value.Data,
				})
			case anthropic.ToolUseBlock:
				completion.Message.ToolCalls = append(completion.Message.ToolCalls, ToolCall{
					ID: value.ID, Name: value.Name, Arguments: json.RawMessage(value.JSON.Input.Raw()),
				})
			}
		}
		sendEvent(ctx, events, StreamEvent{Done: &completion})
	}()
	return events
}

func anthropicMessages(message Message) []anthropic.MessageParam {
	switch message.Role {
	case RoleAssistant:
		blocks := make([]anthropic.ContentBlockParamUnion, 0, len(message.Reasoning)+len(message.ToolCalls)+1)
		for _, reasoning := range message.Reasoning {
			if reasoning.RedactedData != "" {
				blocks = append(blocks, anthropic.NewRedactedThinkingBlock(reasoning.RedactedData))
			} else {
				blocks = append(blocks, anthropic.NewThinkingBlock(reasoning.Signature, reasoning.Text))
			}
		}
		if message.Content != "" {
			blocks = append(blocks, anthropic.NewTextBlock(message.Content))
		}
		for _, call := range message.ToolCalls {
			var input any
			if json.Unmarshal(call.Arguments, &input) != nil {
				input = map[string]any{}
			}
			blocks = append(blocks, anthropic.NewToolUseBlock(call.ID, input, call.Name))
		}
		return []anthropic.MessageParam{anthropic.NewAssistantMessage(blocks...)}
	case RoleTool:
		blocks := make([]anthropic.ContentBlockParamUnion, 0, len(message.ToolResults))
		for _, result := range message.ToolResults {
			blocks = append(blocks, anthropic.NewToolResultBlock(result.ToolCallID, result.Output, result.IsError))
		}
		return []anthropic.MessageParam{anthropic.NewUserMessage(blocks...)}
	case RoleInstruction:
		return []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(message.Content)),
		}
	default:
		return []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(message.Content))}
	}
}
