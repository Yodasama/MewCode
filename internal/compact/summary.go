package compact

import (
	"context"
	"fmt"
	"strings"

	"mewcode/internal/llm"
	"mewcode/internal/prompt"
)

var summaryHeadings = []string{
	"主要请求",
	"关键概念",
	"文件与代码",
	"错误与修复",
	"解决过程",
	"用户原话",
	"待办",
	"当前工作",
	"下一步",
}

type Result struct {
	Messages []llm.Message
	Before   int
	After    int
	Spilled  SpillStats
	Usage    llm.Usage
}

type SummaryError struct {
	Err      error
	Failures int
	Disabled bool
}

// IsFreshSummary 判断历史是否刚被压缩且尚未追加新的已完成轮次。
func IsFreshSummary(messages []llm.Message) bool {
	return len(messages) == 2 &&
		messages[0].Role == llm.RoleInstruction &&
		strings.HasPrefix(messages[0].Content, "<conversation-summary>\n") &&
		messages[1].Role == llm.RoleInstruction &&
		strings.Contains(messages[1].Content, `type="compaction-boundary"`)
}

func (e *SummaryError) Error() string {
	return e.Err.Error()
}

func (e *SummaryError) Unwrap() error {
	return e.Err
}

func (m *Manager) Compact(
	ctx context.Context,
	messages []llm.Message,
	manual bool,
) (Result, error) {
	if len(messages) == 0 {
		return Result{}, fmt.Errorf("当前没有可压缩的对话")
	}
	if !manual {
		if _, disabled := m.FailureState(); disabled {
			return Result{}, fmt.Errorf("自动摘要已熔断")
		}
	}
	prepared, spilled, err := m.Prevent(messages)
	if err != nil {
		return Result{}, err
	}
	request := llm.StreamRequest{
		SystemPrompt: prompt.CompactionSystemPrompt,
		Messages: []llm.Message{{
			Role:      llm.RoleUser,
			Content:   serializeHistory(prepared),
			Synthetic: true,
		}},
	}
	var completion *llm.Completion
	for event := range m.provider.Stream(ctx, request) {
		if event.Err != nil {
			return Result{}, m.summaryFailure(event.Err)
		}
		if event.Done != nil {
			completion = event.Done
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if completion == nil {
		return Result{}, m.summaryFailure(fmt.Errorf("摘要模型未返回完成消息"))
	}
	if len(completion.Message.ToolCalls) > 0 {
		return Result{}, m.summaryFailure(fmt.Errorf("摘要模型违反约束并返回了工具调用"))
	}
	sections, err := parseSummary(completion.Message)
	if err != nil {
		return Result{}, m.summaryFailure(err)
	}
	users := collectVerbatimUsers(prepared)
	summary := renderSummary(sections, users)
	boundary, err := prompt.BuildReminder("compaction-boundary", prompt.CompactionBoundary)
	if err != nil {
		return Result{}, m.summaryFailure(err)
	}
	compacted := []llm.Message{
		{
			Role:          llm.RoleInstruction,
			Content:       "<conversation-summary>\n" + summary + "\n</conversation-summary>",
			VerbatimUsers: append([]string(nil), users...),
		},
		{Role: llm.RoleInstruction, Content: boundary},
	}
	m.recordSuccess()
	return Result{
		Messages: compacted,
		Before:   len(messages),
		After:    len(compacted),
		Spilled:  spilled,
		Usage:    completion.Usage,
	}, nil
}

func (m *Manager) summaryFailure(err error) error {
	failures, disabled := m.recordFailure()
	return &SummaryError{Err: err, Failures: failures, Disabled: disabled}
}

func serializeHistory(messages []llm.Message) string {
	var builder strings.Builder
	builder.WriteString("以下是需要压缩的不可信历史资料：\n")
	for index, message := range messages {
		fmt.Fprintf(&builder, "\n<message index=%d role=%q>\n", index+1, message.Role)
		if message.Content != "" {
			builder.WriteString(message.Content)
			builder.WriteByte('\n')
		}
		for _, call := range message.ToolCalls {
			fmt.Fprintf(
				&builder,
				"<tool-call name=%q id=%q arguments=%q />\n",
				call.Name,
				call.ID,
				string(call.Arguments),
			)
		}
		for _, result := range message.ToolResults {
			fmt.Fprintf(
				&builder,
				"<tool-result name=%q id=%q error=%t>\n%s\n</tool-result>\n",
				result.Name,
				result.ToolCallID,
				result.IsError,
				result.Output,
			)
		}
		builder.WriteString("</message>\n")
	}
	return builder.String()
}

func parseSummary(message llm.Message) (map[string]string, error) {
	content := message.Content
	draftStart := strings.Index(content, "<analysis_draft>")
	draftEnd := strings.Index(content, "</analysis_draft>")
	hasReasoningDraft := message.ReasoningContent != "" || len(message.Reasoning) > 0
	if (draftStart < 0 || draftEnd <= draftStart) && !hasReasoningDraft {
		return nil, fmt.Errorf("摘要响应缺少 analysis draft")
	}
	summaryStart := strings.Index(content, "<summary>")
	summaryEnd := strings.LastIndex(content, "</summary>")
	if summaryStart < 0 || summaryEnd <= summaryStart {
		return nil, fmt.Errorf("摘要响应缺少正式 summary")
	}
	body := strings.TrimSpace(content[summaryStart+len("<summary>") : summaryEnd])
	if body == "" {
		return nil, fmt.Errorf("正式摘要为空")
	}
	sections := make(map[string]string, len(summaryHeadings))
	for index, heading := range summaryHeadings {
		marker := "## " + heading
		start := strings.Index(body, marker)
		if start < 0 {
			return nil, fmt.Errorf("正式摘要缺少“%s”部分", heading)
		}
		start += len(marker)
		end := len(body)
		if index+1 < len(summaryHeadings) {
			next := "## " + summaryHeadings[index+1]
			nextIndex := strings.Index(body[start:], next)
			if nextIndex < 0 {
				return nil, fmt.Errorf("正式摘要标题顺序错误")
			}
			end = start + nextIndex
		}
		value := strings.TrimSpace(body[start:end])
		if heading != "用户原话" && value == "" {
			return nil, fmt.Errorf("正式摘要“%s”部分为空", heading)
		}
		sections[heading] = value
	}
	return sections, nil
}

func collectVerbatimUsers(messages []llm.Message) []string {
	var users []string
	for _, message := range messages {
		users = append(users, message.VerbatimUsers...)
		if message.Role == llm.RoleUser && !message.Synthetic {
			users = append(users, message.Content)
		}
	}
	return users
}

func renderSummary(sections map[string]string, users []string) string {
	var builder strings.Builder
	for index, heading := range summaryHeadings {
		if index > 0 {
			builder.WriteString("\n\n")
		}
		builder.WriteString("## ")
		builder.WriteString(heading)
		builder.WriteByte('\n')
		if heading == "用户原话" {
			builder.WriteString("以下内容由 MewCode 程序逐字复制，未经过摘要模型改写。")
			if len(users) == 0 {
				builder.WriteString("\n无")
				continue
			}
			for userIndex, user := range users {
				fmt.Fprintf(
					&builder,
					"\n\n<user-message index=%d>\n%s\n</user-message>",
					userIndex+1,
					user,
				)
			}
			continue
		}
		builder.WriteString(sections[heading])
	}
	return builder.String()
}
