package llm

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"

	"mewcode/internal/config"
	"mewcode/internal/prompt"
)

type openAIProvider struct {
	cfg    config.ProviderConfig
	client openai.Client
}

func newOpenAIProvider(cfg config.ProviderConfig) *openAIProvider {
	opts := []option.RequestOption{option.WithAPIKey(cfg.APIKey)}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	return &openAIProvider{cfg: cfg, client: openai.NewClient(opts...)}
}

func (p *openAIProvider) Name() string         { return p.cfg.Name }
func (p *openAIProvider) Model() string        { return p.cfg.Model }
func (p *openAIProvider) ContextWindow() int64 { return p.cfg.ContextWindow }

func (p *openAIProvider) Stream(ctx context.Context, request StreamRequest) <-chan StreamEvent {
	events := make(chan StreamEvent)
	go func() {
		defer close(events)

		params := openai.ChatCompletionNewParams{
			Model: openai.ChatModel(p.cfg.Model),
			Messages: []openai.ChatCompletionMessageParamUnion{
				openai.SystemMessage(requestSystemPrompt(request)),
			},
			StreamOptions: openai.ChatCompletionStreamOptionsParam{
				IncludeUsage: param.NewOpt(true),
			},
		}
		if instruction := legacyInstruction(request.AdditionalInstruction); instruction != "" {
			params.Messages = append(params.Messages, openai.SystemMessage(instruction))
		}
		for _, message := range request.Messages {
			params.Messages = append(params.Messages, openAIMessages(message)...)
		}
		for _, definition := range request.Tools {
			var schema shared.FunctionParameters
			if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
				sendEvent(ctx, events, StreamEvent{Err: err})
				return
			}
			params.Tools = append(params.Tools, openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
				Name:        definition.Name,
				Description: param.NewOpt(definition.Description),
				Parameters:  schema,
			}))
		}
		if len(params.Tools) > 0 {
			params.ToolChoice = openai.ChatCompletionToolChoiceOptionUnionParam{
				OfAuto: param.NewOpt("auto"),
			}
		}

		stream := p.client.Chat.Completions.NewStreaming(ctx, params)
		var accumulated openai.ChatCompletionAccumulator
		var reasoning strings.Builder
		var usage Usage
		for stream.Next() {
			chunk := stream.Current()
			accumulated.AddChunk(chunk)
			if chunk.Usage.JSON.PromptTokens.Valid() {
				usage.InputTokens = chunk.Usage.PromptTokens
				usage.OutputTokens = chunk.Usage.CompletionTokens
				usage.CacheReadInputTokens = chunk.Usage.PromptTokensDetails.CachedTokens
				usage.CacheCreationInputTokens = chunk.Usage.PromptTokensDetails.CacheWriteTokens
				mergeOpenAICompatibleCacheUsage(&usage, chunk.Usage)
			}
			if len(chunk.Choices) == 0 {
				continue
			}
			delta := chunk.Choices[0].Delta
			if delta.Content != "" && !sendEvent(ctx, events, StreamEvent{TextDelta: delta.Content}) {
				return
			}
			if field, ok := delta.JSON.ExtraFields["reasoning_content"]; ok {
				var text string
				if json.Unmarshal([]byte(field.Raw()), &text) == nil {
					reasoning.WriteString(text)
					if text != "" && !sendEvent(ctx, events, StreamEvent{ThinkingDelta: text}) {
						return
					}
				}
			}
		}
		if err := stream.Err(); err != nil {
			sendEvent(ctx, events, StreamEvent{Err: err})
			return
		}

		completion := Completion{
			Message: Message{Role: RoleAssistant, ReasoningContent: reasoning.String()},
			Usage:   usage,
		}
		if len(accumulated.Choices) > 0 {
			choice := accumulated.Choices[0]
			completion.Message.Content = choice.Message.Content
			completion.StopReason = choice.FinishReason
			for _, call := range choice.Message.ToolCalls {
				if call.Type != "function" {
					continue
				}
				completion.Message.ToolCalls = append(completion.Message.ToolCalls, ToolCall{
					ID:        call.ID,
					Name:      call.Function.Name,
					Arguments: json.RawMessage(call.Function.Arguments),
				})
			}
		}
		sendEvent(ctx, events, StreamEvent{Done: &completion})
	}()
	return events
}

func openAIMessages(message Message) []openai.ChatCompletionMessageParamUnion {
	switch message.Role {
	case RoleInstruction:
		return []openai.ChatCompletionMessageParamUnion{openai.UserMessage(message.Content)}
	case RoleAssistant:
		assistant := openai.AssistantMessage(message.Content)
		if assistant.OfAssistant != nil {
			if message.ReasoningContent != "" {
				assistant.OfAssistant.SetExtraFields(map[string]any{
					"reasoning_content": message.ReasoningContent,
				})
			}
			for _, call := range message.ToolCalls {
				assistant.OfAssistant.ToolCalls = append(assistant.OfAssistant.ToolCalls,
					openai.ChatCompletionMessageToolCallUnionParam{
						OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
							ID: call.ID,
							Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
								Name:      call.Name,
								Arguments: string(call.Arguments),
							},
						},
					},
				)
			}
		}
		return []openai.ChatCompletionMessageParamUnion{assistant}
	case RoleTool:
		result := make([]openai.ChatCompletionMessageParamUnion, 0, len(message.ToolResults))
		for _, toolResult := range message.ToolResults {
			result = append(result, openai.ToolMessage(toolResult.Output, toolResult.ToolCallID))
		}
		return result
	default:
		return []openai.ChatCompletionMessageParamUnion{openai.UserMessage(message.Content)}
	}
}

func legacyInstruction(content string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	reminder, err := prompt.BuildReminder(prompt.ReminderHint, content)
	if err != nil {
		return ""
	}
	return reminder
}

func mergeOpenAICompatibleCacheUsage(usage *Usage, value openai.CompletionUsage) {
	if field, ok := value.JSON.ExtraFields["prompt_cache_hit_tokens"]; ok {
		var tokens int64
		if json.Unmarshal([]byte(field.Raw()), &tokens) == nil {
			usage.CacheReadInputTokens = tokens
		}
	}
	if field, ok := value.JSON.ExtraFields["prompt_cache_miss_tokens"]; ok {
		var tokens int64
		if json.Unmarshal([]byte(field.Raw()), &tokens) == nil {
			usage.CacheCreationInputTokens = tokens
		}
	}
}
