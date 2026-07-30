package compact

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"mewcode/internal/llm"
	"mewcode/internal/prompt"
)

type fakeProvider struct {
	mu       sync.Mutex
	requests []llm.StreamRequest
	events   [][]llm.StreamEvent
}

func (p *fakeProvider) Name() string  { return "fake" }
func (p *fakeProvider) Model() string { return "fake-model" }
func (p *fakeProvider) Stream(
	_ context.Context,
	request llm.StreamRequest,
) <-chan llm.StreamEvent {
	p.mu.Lock()
	index := len(p.requests)
	p.requests = append(p.requests, request)
	events := p.events[index]
	p.mu.Unlock()
	result := make(chan llm.StreamEvent, len(events))
	for _, event := range events {
		result <- event
	}
	close(result)
	return result
}

func TestPreventSpillsLargeToolResult(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	manager, err := NewManager(&fakeProvider{}, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat("猫a", ToolResultMaxBytes)
	messages := []llm.Message{{
		Role: llm.RoleTool,
		ToolResults: []llm.ToolResult{{
			ToolCallID: "call/1",
			Name:       "read_file",
			Output:     content,
		}},
	}}
	prepared, stats, err := manager.Prevent(messages)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Files != 1 || stats.Bytes != len(content) {
		t.Fatalf("spill stats = %#v", stats)
	}
	result := prepared[0].ToolResults[0]
	if result.StoredPath == "" || result.OriginalBytes != len(content) {
		t.Fatalf("存盘结果元数据 = %#v", result)
	}
	if len(result.Output) > PreviewMaxBytes || !strings.Contains(result.Output, result.StoredPath) {
		t.Fatalf("存盘预览非法: bytes=%d output=%q", len(result.Output), result.Output)
	}
	stored, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(result.StoredPath)))
	if err != nil {
		t.Fatal(err)
	}
	if string(stored) != content {
		t.Fatal("存盘内容与原始工具结果不一致")
	}
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(result.StoredPath)))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("结果文件权限 = %o", info.Mode().Perm())
	}
	directoryInfo, err := os.Stat(filepath.Dir(filepath.Join(root, result.StoredPath)))
	if err != nil {
		t.Fatal(err)
	}
	if directoryInfo.Mode().Perm() != 0o700 {
		t.Fatalf("session 目录权限 = %o", directoryInfo.Mode().Perm())
	}

	again, repeated, err := manager.Prevent(prepared)
	if err != nil {
		t.Fatal(err)
	}
	if repeated.Files != 0 || again[0].ToolResults[0].StoredPath != result.StoredPath {
		t.Fatalf("已存盘结果被重复处理: stats=%#v result=%#v", repeated, again)
	}
	if messages[0].ToolResults[0].StoredPath != "" || messages[0].ToolResults[0].Output != content {
		t.Fatal("Prevent 修改了调用方消息")
	}
}

func TestPreventSpillsLargestResultsUntilMessageFits(t *testing.T) {
	t.Parallel()
	manager, err := NewManager(&fakeProvider{}, t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	messages := []llm.Message{{
		Role: llm.RoleTool,
		ToolResults: []llm.ToolResult{
			{ToolCallID: "a", Name: "tool", Output: strings.Repeat("a", 30*1024)},
			{ToolCallID: "b", Name: "tool", Output: strings.Repeat("b", 25*1024)},
			{ToolCallID: "c", Name: "tool", Output: strings.Repeat("c", 20*1024)},
		},
	}}
	prepared, stats, err := manager.Prevent(messages)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Files != 1 || prepared[0].ToolResults[0].StoredPath == "" {
		t.Fatalf("未优先存盘最大结果: stats=%#v results=%#v", stats, prepared[0].ToolResults)
	}
	if prepared[0].ToolResults[1].StoredPath != "" ||
		prepared[0].ToolResults[2].StoredPath != "" {
		t.Fatal("消息回到合计上限后仍继续存盘")
	}
}

func TestPreventCapsCombinedStoredPreviews(t *testing.T) {
	t.Parallel()
	manager, err := NewManager(&fakeProvider{}, t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	message := llm.Message{Role: llm.RoleTool}
	for index := 0; index < 24; index++ {
		message.ToolResults = append(message.ToolResults, llm.ToolResult{
			ToolCallID: fmt.Sprintf("call-%d", index),
			Name:       "tool",
			Output:     strings.Repeat("x", ToolResultMaxBytes+1),
		})
	}
	prepared, stats, err := manager.Prevent([]llm.Message{message})
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, result := range prepared[0].ToolResults {
		total += len(result.Output)
		if result.StoredPath == "" || !strings.Contains(result.Output, result.StoredPath) {
			t.Fatalf("存盘预览缺少路径: %#v", result)
		}
	}
	if stats.Files != 24 || total > ToolMessageMaxBytes {
		t.Fatalf("files=%d combined previews=%d", stats.Files, total)
	}
}

func TestPreventWriteFailureKeepsCallerMessage(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(root, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(&fakeProvider{}, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat("x", ToolResultMaxBytes+1)
	messages := []llm.Message{{
		Role: llm.RoleTool,
		ToolResults: []llm.ToolResult{{
			ToolCallID: "call", Name: "tool", Output: content,
		}},
	}}
	if _, _, err := manager.Prevent(messages); err == nil {
		t.Fatal("存盘路径不可写时未报错")
	}
	if messages[0].ToolResults[0].Output != content ||
		messages[0].ToolResults[0].StoredPath != "" {
		t.Fatal("存盘失败修改了调用方原始结果")
	}
}

func TestCompactUsesDedicatedPromptAndPreservesUsers(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{events: [][]llm.StreamEvent{{{
		Done: &llm.Completion{
			Message: llm.Message{
				Role:    llm.RoleAssistant,
				Content: validSummaryResponse("LLM 改写的用户文本"),
			},
			Usage: llm.Usage{InputTokens: 100, OutputTokens: 20},
		},
	}}}}
	manager, err := NewManager(provider, t.TempDir(), 128000)
	if err != nil {
		t.Fatal(err)
	}
	result, err := manager.Compact(context.Background(), []llm.Message{
		{
			Role:          llm.RoleInstruction,
			Content:       "旧摘要",
			VerbatimUsers: []string{"第一条\n保持原样"},
		},
		{Role: llm.RoleUser, Content: "第二条 <原话>"},
		{Role: llm.RoleUser, Content: "内部批准消息", Synthetic: true},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(provider.requests) != 1 {
		t.Fatalf("摘要请求数 = %d", len(provider.requests))
	}
	request := provider.requests[0]
	if len(request.Tools) != 0 || request.SystemPrompt != prompt.CompactionSystemPrompt {
		t.Fatalf("摘要请求未禁用工具或未覆盖 System Prompt: %#v", request)
	}
	if !strings.HasPrefix(request.SystemPrompt, "禁止调用任何工具") ||
		!strings.HasSuffix(request.SystemPrompt, "禁止调用任何工具，只输出分析草稿和正式摘要。") {
		t.Fatal("摘要 Prompt 首尾没有重复禁止工具")
	}
	if len(result.Messages) != 2 || len(result.Messages[0].VerbatimUsers) != 2 {
		t.Fatalf("压缩消息 = %#v", result.Messages)
	}
	summary := result.Messages[0].Content
	for _, exact := range []string{"第一条\n保持原样", "第二条 <原话>"} {
		if !strings.Contains(summary, exact) {
			t.Fatalf("摘要未逐字保留 %q", exact)
		}
	}
	for _, unwanted := range []string{"LLM 改写的用户文本", "内部批准消息", "analysis draft"} {
		if strings.Contains(summary, unwanted) {
			t.Fatalf("摘要保留了不应出现的内容 %q", unwanted)
		}
	}
	if !strings.Contains(result.Messages[1].Content, "必须重新") ||
		!strings.Contains(result.Messages[1].Content, "不得根据摘要脑补") {
		t.Fatalf("boundary = %q", result.Messages[1].Content)
	}
}

func TestCompactionCircuitBreakerAndManualRecovery(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{events: [][]llm.StreamEvent{
		{{Err: errors.New("failure-1")}},
		{{Err: errors.New("failure-2")}},
		{{Err: errors.New("failure-3")}},
		{{Done: &llm.Completion{
			Message: llm.Message{Role: llm.RoleAssistant, Content: validSummaryResponse("unused")},
		}}},
	}}
	manager, err := NewManager(provider, t.TempDir(), 10)
	if err != nil {
		t.Fatal(err)
	}
	history := []llm.Message{{Role: llm.RoleUser, Content: "原始请求"}}
	for attempt := 1; attempt <= MaxFailures; attempt++ {
		_, compactErr := manager.Compact(context.Background(), history, false)
		var summaryErr *SummaryError
		if !errors.As(compactErr, &summaryErr) || summaryErr.Failures != attempt {
			t.Fatalf("第 %d 次错误 = %#v", attempt, compactErr)
		}
	}
	if manager.ShouldCompact(1000) {
		t.Fatal("三次失败后仍允许自动摘要")
	}
	if _, err := manager.Compact(context.Background(), history, false); err == nil {
		t.Fatal("熔断后自动摘要未拒绝")
	}
	if len(provider.requests) != MaxFailures {
		t.Fatalf("熔断后仍调用 Provider: %d", len(provider.requests))
	}
	if _, err := manager.Compact(context.Background(), history, true); err != nil {
		t.Fatalf("手动恢复失败: %v", err)
	}
	failures, disabled := manager.FailureState()
	if failures != 0 || disabled || !manager.ShouldCompact(1000) {
		t.Fatalf("成功后熔断未复位: failures=%d disabled=%t", failures, disabled)
	}
}

func TestCompactRejectsToolCalls(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{events: [][]llm.StreamEvent{{{
		Done: &llm.Completion{Message: llm.Message{
			Role: llm.RoleAssistant,
			ToolCalls: []llm.ToolCall{{
				ID: "forbidden", Name: "read_file",
			}},
		}},
	}}}}
	manager, err := NewManager(provider, t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = manager.Compact(
		context.Background(),
		[]llm.Message{{Role: llm.RoleUser, Content: "请求"}},
		true,
	)
	var summaryErr *SummaryError
	if !errors.As(err, &summaryErr) ||
		!strings.Contains(summaryErr.Error(), "工具调用") {
		t.Fatalf("工具调用摘要错误 = %v", err)
	}
}

func TestEstimateAndMissingContextWindow(t *testing.T) {
	t.Parallel()
	manager, err := NewManager(&fakeProvider{}, t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if manager.ShouldCompact(1_000_000) {
		t.Fatal("未配置 context_window 时触发了自动摘要")
	}
	configured, err := NewManager(&fakeProvider{}, t.TempDir(), 100)
	if err != nil {
		t.Fatal(err)
	}
	if configured.ShouldCompact(79) || !configured.ShouldCompact(80) {
		t.Fatal("80% 自动摘要阈值错误")
	}
	if EstimateTokens("abcd", []llm.Message{{Role: llm.RoleUser, Content: "猫"}}, nil) <= 0 {
		t.Fatal("token 估算为空")
	}
}

func TestParseSummaryRejectsInvalidStructures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		message llm.Message
	}{
		{name: "缺少草稿", message: llm.Message{
			Content: strings.Replace(validSummaryResponse("用户"), "<analysis_draft>analysis draft</analysis_draft>\n", "", 1),
		}},
		{name: "缺少正式摘要", message: llm.Message{
			Content: "<analysis_draft>草稿</analysis_draft>",
		}},
		{name: "缺少标题", message: llm.Message{
			Content: strings.Replace(validSummaryResponse("用户"), "## 下一步\n内容\n", "", 1),
		}},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if _, err := parseSummary(test.message); err == nil {
				t.Fatal("非法摘要结构未被拒绝")
			}
		})
	}
	message := llm.Message{
		Content:          strings.Replace(validSummaryResponse("用户"), "<analysis_draft>analysis draft</analysis_draft>\n", "", 1),
		ReasoningContent: "Provider 独立 reasoning draft",
	}
	if _, err := parseSummary(message); err != nil {
		t.Fatalf("独立 reasoning draft 未被接受: %v", err)
	}
}

func validSummaryResponse(userSection string) string {
	var builder strings.Builder
	builder.WriteString("<analysis_draft>analysis draft</analysis_draft>\n<summary>\n")
	for index, heading := range summaryHeadings {
		if index > 0 {
			builder.WriteString("\n")
		}
		builder.WriteString("## ")
		builder.WriteString(heading)
		builder.WriteString("\n")
		if heading == "用户原话" {
			builder.WriteString(userSection)
		} else {
			builder.WriteString("内容")
		}
		builder.WriteString("\n")
	}
	builder.WriteString("</summary>")
	return builder.String()
}
