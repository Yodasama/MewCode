package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mewcode/internal/compact"
	"mewcode/internal/llm"
	"mewcode/internal/permission"
	"mewcode/internal/prompt"
	"mewcode/internal/tool"
)

type scriptedProvider struct {
	mu        sync.Mutex
	responses []llm.Completion
	requests  []llm.StreamRequest
}

type eventProvider struct {
	events []llm.StreamEvent
}

func (p *eventProvider) Name() string  { return "events" }
func (p *eventProvider) Model() string { return "events-model" }
func (p *eventProvider) Stream(context.Context, llm.StreamRequest) <-chan llm.StreamEvent {
	events := make(chan llm.StreamEvent, len(p.events))
	for _, event := range p.events {
		events <- event
	}
	close(events)
	return events
}

type repeatingProvider struct {
	mu                sync.Mutex
	calls             int
	toolCallsPerReply int
}

type compactingProvider struct {
	mu       sync.Mutex
	requests []llm.StreamRequest
}

func (p *compactingProvider) Name() string         { return "compact" }
func (p *compactingProvider) Model() string        { return "compact-model" }
func (p *compactingProvider) ContextWindow() int64 { return 1 }
func (p *compactingProvider) Stream(
	_ context.Context,
	request llm.StreamRequest,
) <-chan llm.StreamEvent {
	p.mu.Lock()
	p.requests = append(p.requests, request)
	p.mu.Unlock()
	completion := llm.Completion{
		Message: llm.Message{Role: llm.RoleAssistant, Content: "完成"},
		Usage:   llm.Usage{InputTokens: 20, OutputTokens: 2},
	}
	if request.SystemPrompt == prompt.CompactionSystemPrompt {
		completion = llm.Completion{
			Message: llm.Message{
				Role:    llm.RoleAssistant,
				Content: agentSummaryResponse(),
			},
			Usage: llm.Usage{InputTokens: 10, OutputTokens: 1},
		}
	}
	events := make(chan llm.StreamEvent, 1)
	events <- llm.StreamEvent{Done: &completion}
	close(events)
	return events
}

func (p *repeatingProvider) Name() string  { return "repeat" }
func (p *repeatingProvider) Model() string { return "repeat-model" }
func (p *repeatingProvider) Stream(_ context.Context, _ llm.StreamRequest) <-chan llm.StreamEvent {
	p.mu.Lock()
	p.calls++
	callNumber := p.calls
	p.mu.Unlock()

	calls := make([]llm.ToolCall, p.toolCallsPerReply)
	for index := range calls {
		calls[index] = llm.ToolCall{
			ID:   "search-" + string(rune(callNumber*100+index)),
			Name: "search_tools", Arguments: json.RawMessage(`{"query":"none"}`),
		}
	}
	events := make(chan llm.StreamEvent, 1)
	events <- llm.StreamEvent{Done: &llm.Completion{
		Message: llm.Message{Role: "assistant", ToolCalls: calls},
	}}
	close(events)
	return events
}

func (p *scriptedProvider) Name() string  { return "test" }
func (p *scriptedProvider) Model() string { return "test-model" }
func (p *scriptedProvider) Stream(_ context.Context, request llm.StreamRequest) <-chan llm.StreamEvent {
	p.mu.Lock()
	index := len(p.requests)
	p.requests = append(p.requests, request)
	response := p.responses[index]
	p.mu.Unlock()

	events := make(chan llm.StreamEvent, 2)
	if response.Message.Content != "" {
		events <- llm.StreamEvent{TextDelta: response.Message.Content}
	}
	events <- llm.StreamEvent{Done: &response}
	close(events)
	return events
}

type stubTool struct {
	name       string
	output     string
	executions int
}

func (t *stubTool) Name() string        { return t.name }
func (t *stubTool) Description() string { return "测试工具 " + t.name }
func (t *stubTool) InputSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false}`)
}
func (t *stubTool) Execute(context.Context, json.RawMessage) (tool.Result, error) {
	t.executions++
	return tool.Result{Output: t.output}, nil
}

func TestRunSearchesActivatesAndExecutesTool(t *testing.T) {
	registry := tool.NewRegistry()
	read := &stubTool{name: "read_file", output: "file content"}
	if err := registry.Register(read); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(tool.NewSearchTools(registry)); err != nil {
		t.Fatal(err)
	}
	executor, err := tool.NewExecutor(registry)
	if err != nil {
		t.Fatal(err)
	}
	provider := &scriptedProvider{responses: []llm.Completion{
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "search-1", Name: "search_tools", Arguments: json.RawMessage(`{"query":"read_file"}`)},
		}}},
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "read-1", Name: "read_file", Arguments: json.RawMessage(`{}`)},
		}}},
		{Message: llm.Message{Role: "assistant", Content: "完成"}},
	}}
	runner, err := New(provider, registry, executor)
	if err != nil {
		t.Fatal(err)
	}

	var final *TurnResult
	for event := range runner.Run(context.Background(), nil, "读取文件") {
		if event.Kind == EventFinalReply {
			final = event.Turn
		}
	}
	if final == nil || final.Reply != "完成" {
		t.Fatalf("最终结果 = %#v", final)
	}
	if read.executions != 1 {
		t.Fatalf("read_file 执行次数 = %d", read.executions)
	}
	if got := definitionNames(provider.requests[0]); len(got) != 1 || got[0] != "search_tools" {
		t.Fatalf("首次工具 = %v", got)
	}
	if got := definitionNames(provider.requests[1]); !contains(got, "read_file") {
		t.Fatalf("搜索后工具 = %v", got)
	}
	if len(final.Trace) != 6 {
		t.Fatalf("结构化 trace 长度 = %d", len(final.Trace))
	}
	if len(provider.requests) != 3 {
		t.Fatalf("Provider 请求数 = %d", len(provider.requests))
	}
	environment := provider.requests[0].Messages[0]
	if environment.Role != llm.RoleInstruction ||
		!strings.Contains(environment.Content, `type="environment"`) {
		t.Fatalf("首条环境消息 = %#v", environment)
	}
	if !hasReminder(provider.requests[0], prompt.ReminderHint, "仅 search_tools 已激活") {
		t.Fatalf("首次请求缺少工具激活提示: %#v", provider.requests[0].Messages)
	}
	for index, request := range provider.requests[1:] {
		if request.Messages[0].Role != environment.Role ||
			request.Messages[0].Content != environment.Content {
			t.Fatalf("第 %d 轮环境消息发生变化", index+2)
		}
	}
	if !hasReminder(provider.requests[1], prompt.ReminderToolsAvailable, "read_file") {
		t.Fatalf("搜索后的请求缺少工具上线提醒: %#v", provider.requests[1].Messages)
	}
	if hasReminder(provider.requests[2], prompt.ReminderToolsAvailable, "read_file") {
		t.Fatal("工具上线提醒被重复注入")
	}
}

func TestAutomaticCompactionReplacesHistoryAndKeepsCurrentTrace(t *testing.T) {
	registry := tool.NewRegistry()
	if err := registry.Register(tool.NewSearchTools(registry)); err != nil {
		t.Fatal(err)
	}
	executor, err := tool.NewExecutor(registry)
	if err != nil {
		t.Fatal(err)
	}
	provider := &compactingProvider{}
	runner, err := New(provider, registry, executor)
	if err != nil {
		t.Fatal(err)
	}
	history := []llm.Message{{
		Role: llm.RoleUser, Content: "必须逐字保留的旧请求",
	}}
	var terminal *TurnResult
	var compactionEvents int
	var compactionStats *CompactionStats
	for event := range runner.Run(context.Background(), history, "当前请求") {
		if event.Kind == EventCompaction {
			compactionEvents++
			if event.Compaction != nil {
				compactionStats = event.Compaction
			}
		}
		if event.Kind == EventFinalReply {
			terminal = event.Turn
		}
	}
	if terminal == nil || !terminal.HistoryChanged ||
		len(terminal.History) != 2 || len(terminal.Trace) != 2 {
		t.Fatalf("压缩终态 = %#v", terminal)
	}
	if terminal.Trace[0].Content != "当前请求" ||
		terminal.Trace[1].Content != "完成" {
		t.Fatalf("当前 trace 被摘要: %#v", terminal.Trace)
	}
	if !strings.Contains(terminal.History[0].Content, "必须逐字保留的旧请求") {
		t.Fatalf("旧用户原话未保留: %#v", terminal.History)
	}
	if terminal.Usage.InputTokens != 30 || compactionEvents != 2 {
		t.Fatalf("Usage=%#v compaction events=%d", terminal.Usage, compactionEvents)
	}
	if compactionStats == nil || compactionStats.BeforeTokens <= 0 ||
		compactionStats.AfterTokens <= 0 {
		t.Fatalf("压缩 token 估算 = %#v", compactionStats)
	}
	if len(provider.requests) != 2 {
		t.Fatalf("Provider 请求数 = %d", len(provider.requests))
	}
	if provider.requests[0].SystemPrompt != prompt.CompactionSystemPrompt ||
		len(provider.requests[0].Tools) != 0 {
		t.Fatalf("第一个请求不是无工具摘要: %#v", provider.requests[0])
	}
	mainRequest := provider.requests[1]
	if mainRequest.SystemPrompt != "" ||
		mainRequest.Messages[len(mainRequest.Messages)-1].Content != "当前请求" {
		t.Fatalf("主请求未保留当前用户消息: %#v", mainRequest)
	}
}

func TestToolResultPreventionRunsBeforeNextProviderRequest(t *testing.T) {
	registry := tool.NewRegistry()
	largeOutput := strings.Repeat("large-result-", compact.ToolResultMaxBytes)
	read := &stubTool{name: "read_file", output: largeOutput}
	if err := registry.Register(read); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(tool.NewSearchTools(registry)); err != nil {
		t.Fatal(err)
	}
	executor, err := tool.NewExecutor(registry)
	if err != nil {
		t.Fatal(err)
	}
	provider := &scriptedProvider{responses: []llm.Completion{
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{
			ID: "search", Name: "search_tools",
			Arguments: json.RawMessage(`{"query":"read_file"}`),
		}}}},
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{
			ID: "read", Name: "read_file", Arguments: json.RawMessage(`{}`),
		}}}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "完成"}},
	}}
	runner, err := New(provider, registry, executor)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	runner.compactor, err = compact.NewManager(provider, root, 0)
	if err != nil {
		t.Fatal(err)
	}
	var terminal *TurnResult
	for event := range runner.Run(context.Background(), nil, "读取大结果") {
		if event.Kind == EventFinalReply {
			terminal = event.Turn
		}
	}
	if terminal == nil || len(provider.requests) != 3 {
		t.Fatalf("终态=%#v Provider 请求=%d", terminal, len(provider.requests))
	}
	var stored llm.ToolResult
	for _, message := range provider.requests[2].Messages {
		for _, result := range message.ToolResults {
			if result.Name == "read_file" {
				stored = result
			}
		}
	}
	if stored.StoredPath == "" || !strings.Contains(stored.Output, "完整工具结果已存盘") {
		t.Fatalf("第三次请求未使用存盘预览: %#v", stored)
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(stored.StoredPath)))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != largeOutput {
		t.Fatal("Agent 存盘内容不完整")
	}
	foundInTrace := false
	for _, message := range terminal.Trace {
		for _, result := range message.ToolResults {
			if result.Name == "read_file" && result.StoredPath == stored.StoredPath {
				foundInTrace = true
			}
		}
	}
	if !foundInTrace {
		t.Fatalf("存盘结果未写回终态 trace: %#v", terminal.Trace)
	}
}

func agentSummaryResponse() string {
	headings := []string{
		"主要请求", "关键概念", "文件与代码", "错误与修复", "解决过程",
		"用户原话", "待办", "当前工作", "下一步",
	}
	var builder strings.Builder
	builder.WriteString("<analysis_draft>草稿</analysis_draft>\n<summary>\n")
	for _, heading := range headings {
		builder.WriteString("## ")
		builder.WriteString(heading)
		builder.WriteString("\n内容\n")
	}
	builder.WriteString("</summary>")
	return builder.String()
}

func TestRunRequiresApprovalAndReturnsDenial(t *testing.T) {
	registry := tool.NewRegistry()
	write := &stubTool{name: "write_file", output: "written"}
	if err := registry.Register(write); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(tool.NewSearchTools(registry)); err != nil {
		t.Fatal(err)
	}
	executor, _ := tool.NewExecutor(registry)
	provider := &scriptedProvider{responses: []llm.Completion{
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "search-1", Name: "search_tools", Arguments: json.RawMessage(`{"query":"write_file"}`)},
		}}},
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "write-1", Name: "write_file", Arguments: json.RawMessage(`{}`)},
		}}},
		{Message: llm.Message{Role: "assistant", Content: "未写入"}},
	}}
	runner, _ := New(provider, registry, executor)

	denied := false
	for event := range runner.Run(context.Background(), nil, "写文件") {
		if event.Kind == EventApprovalRequired {
			event.Approval.Reply <- permission.ApprovalDeny
		}
		if event.Kind == EventToolResult &&
			event.ToolResult != nil &&
			event.ToolResult.IsError &&
			strings.Contains(event.ToolResult.Output, "用户拒绝") {
			denied = true
		}
	}
	if !denied {
		t.Fatal("没有产生拒绝事件")
	}
	if write.executions != 0 {
		t.Fatalf("write_file 不应执行，实际 %d 次", write.executions)
	}
	lastRequest := provider.requests[len(provider.requests)-1]
	lastMessage := lastRequest.Messages[len(lastRequest.Messages)-1]
	if len(lastMessage.ToolResults) != 1 || !lastMessage.ToolResults[0].IsError {
		t.Fatalf("拒绝结果 = %#v", lastMessage)
	}
}

func TestRunExecutesWriteAfterApproval(t *testing.T) {
	registry := tool.NewRegistry()
	write := &stubTool{name: "write_file", output: "written"}
	_ = registry.Register(write)
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	provider := &scriptedProvider{responses: []llm.Completion{
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "search-1", Name: "search_tools", Arguments: json.RawMessage(`{"query":"write_file"}`)},
		}}},
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "write-1", Name: "write_file", Arguments: json.RawMessage(`{}`)},
		}}},
		{Message: llm.Message{Role: "assistant", Content: "已写入"}},
	}}
	runner, _ := New(provider, registry, executor)

	for event := range runner.Run(context.Background(), nil, "写文件") {
		if event.Kind == EventApprovalRequired {
			event.Approval.Reply <- permission.ApprovalOnce
		}
	}
	if write.executions != 1 {
		t.Fatalf("write_file 执行次数 = %d", write.executions)
	}
}

func TestHardDeniedCommandSkipsApprovalHooksAndExecutor(t *testing.T) {
	t.Parallel()
	workspace, err := tool.NewWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager, err := permission.NewManager(
		workspace, t.TempDir(), permission.Config{},
		permission.Config{Mode: permission.ModePermissive},
		"", filepath.Join(workspace.Root(), ".mewcode", "config.yaml"),
	)
	if err != nil {
		t.Fatal(err)
	}
	bash := &stubTool{name: "bash", output: "should not run"}
	registry := tool.NewRegistry()
	if err := registry.Register(bash); err != nil {
		t.Fatal(err)
	}
	executor, err := tool.NewExecutor(registry)
	if err != nil {
		t.Fatal(err)
	}
	executor.SetGuard(manager)
	a := &Agent{registry: registry, executor: executor, permissions: manager}
	hooks := 0
	events := make(chan Event, 4)
	results, cancelled := a.executeCalls(
		context.Background(),
		[]llm.ToolCall{{
			ID: "danger", Name: "bash",
			Arguments: json.RawMessage(`{"command":"rm -rf ."}`),
		}},
		map[string]bool{"bash": true},
		RunOptions{Mode: ModeAct, Hooks: ToolHooks{
			BeforeTool: func(context.Context, ToolExecution) error {
				hooks++
				return nil
			},
		}},
		1,
		events,
	)
	if cancelled || len(results) != 1 || !results[0].IsError {
		t.Fatalf("hard deny 结果 = %#v, cancelled=%v", results, cancelled)
	}
	if bash.executions != 0 || hooks != 0 {
		t.Fatalf("executions=%d hooks=%d", bash.executions, hooks)
	}
	for len(events) > 0 {
		event := <-events
		if event.Kind == EventApprovalRequired {
			t.Fatal("hard deny 不应触发审批")
		}
	}
}

func TestRunCancellationWhileWaitingForApproval(t *testing.T) {
	registry := tool.NewRegistry()
	_ = registry.Register(&stubTool{name: "bash", output: "done"})
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	provider := &scriptedProvider{responses: []llm.Completion{
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "search-1", Name: "search_tools", Arguments: json.RawMessage(`{"query":"bash"}`)},
		}}},
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{
			{ID: "bash-1", Name: "bash", Arguments: json.RawMessage(`{}`)},
		}}},
	}}
	runner, _ := New(provider, registry, executor)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := runner.Run(ctx, nil, "执行命令")
	cancelledEvents := 0
	var cancelledTrace []llm.Message
	for event := range events {
		if event.Kind == EventApprovalRequired {
			cancel()
		}
		if event.Kind == EventCancelled {
			cancelledEvents++
			if event.Turn != nil {
				cancelledTrace = event.Turn.Trace
			}
		}
	}
	if cancelledEvents != 1 {
		t.Fatalf("cancelled 事件数 = %d", cancelledEvents)
	}
	if hasDanglingToolCalls(cancelledTrace) {
		t.Fatalf("取消 Trace 存在悬空调用: %#v", cancelledTrace)
	}
}

func TestCancellationDoesNotBlockWithoutConsumer(t *testing.T) {
	t.Parallel()
	registry := tool.NewRegistry()
	if err := registry.Register(tool.NewSearchTools(registry)); err != nil {
		t.Fatal(err)
	}
	executor, err := tool.NewExecutor(registry)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(&eventProvider{}, registry, executor)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	events := a.Run(ctx, nil, "cancel")
	time.Sleep(20 * time.Millisecond)

	event, ok := <-events
	if !ok || event.Kind != EventCancelled {
		t.Fatalf("取消后的终端事件 = %#v, ok=%v", event, ok)
	}
	if _, ok := <-events; ok {
		t.Fatal("cancelled 后 channel 未关闭")
	}
}

func TestApprovalPolicy(t *testing.T) {
	for _, name := range []string{"write_file", "edit_file", "bash"} {
		if tool.AccessModeFor(name) != tool.AccessWrite {
			t.Fatalf("%s 应要求审批", name)
		}
	}
	for _, name := range []string{"search_tools", "read_file", "glob", "grep"} {
		if tool.AccessModeFor(name) != tool.AccessRead {
			t.Fatalf("%s 不应要求审批", name)
		}
	}
}

func TestReActFinalReplyUsesOnlyTerminalIteration(t *testing.T) {
	registry := tool.NewRegistry()
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	provider := &scriptedProvider{responses: []llm.Completion{
		{Message: llm.Message{
			Role: "assistant", Content: "我先搜索。",
			ToolCalls: []llm.ToolCall{{
				ID: "search-1", Name: "search_tools",
				Arguments: json.RawMessage(`{"query":"none"}`),
			}},
		}, StopReason: "tool_calls"},
		{Message: llm.Message{Role: "assistant", Content: "这是最终回复。"}, StopReason: "stop"},
	}}
	runner, _ := New(provider, registry, executor)

	var textByIteration = map[int]string{}
	var final *TurnResult
	terminalEvents := 0
	for event := range runner.Run(context.Background(), nil, "测试") {
		if event.Kind == EventModelTextDelta {
			textByIteration[event.Iteration] += event.Text
		}
		if event.Kind == EventFinalReply {
			terminalEvents++
			final = event.Turn
		}
		if event.Kind == EventError || event.Kind == EventCancelled {
			terminalEvents++
		}
	}
	if textByIteration[1] != "我先搜索。" || textByIteration[2] != "这是最终回复。" {
		t.Fatalf("分轮文本 = %#v", textByIteration)
	}
	if final == nil || final.Reply != "这是最终回复。" {
		t.Fatalf("最终回复 = %#v", final)
	}
	if terminalEvents != 1 {
		t.Fatalf("终端事件数 = %d", terminalEvents)
	}
}

func TestPlanOnlyBlocksWriteBeforeHooksAndApproval(t *testing.T) {
	registry := tool.NewRegistry()
	write := &stubTool{name: "write_file", output: "written"}
	_ = registry.Register(write)
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	provider := &scriptedProvider{responses: []llm.Completion{
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
			ID: "search-1", Name: "search_tools",
			Arguments: json.RawMessage(`{"query":"write_file"}`),
		}}}, StopReason: "tool_calls"},
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
			ID: "write-1", Name: "write_file", Arguments: json.RawMessage(`{}`),
		}}}, StopReason: "tool_calls"},
		{Message: llm.Message{Role: "assistant", Content: "计划：稍后写入。"}, StopReason: "stop"},
		{Message: llm.Message{Role: "assistant", Content: "执行阶段完成。"}, StopReason: "stop"},
	}}
	runner, _ := New(provider, registry, executor)
	beforeCalls := 0
	approvalEvents := 0
	planEvents := 0
	blocked := false
	var final *TurnResult
	for event := range runner.RunWithOptions(
		context.Background(), nil, "规划写文件",
		RunOptions{
			Mode: ModePlanOnly,
			Hooks: ToolHooks{BeforeTool: func(context.Context, ToolExecution) error {
				beforeCalls++
				return nil
			}},
		},
	) {
		if event.Kind == EventApprovalRequired {
			approvalEvents++
		}
		if event.Kind == EventPlanReady {
			planEvents++
			event.Plan.Reply <- true
		}
		if event.Kind == EventToolResult &&
			event.ToolResult != nil &&
			strings.Contains(event.ToolResult.Output, "plan-only") {
			blocked = true
		}
		if event.Kind == EventFinalReply {
			final = event.Turn
		}
	}
	if write.executions != 0 || approvalEvents != 0 {
		t.Fatalf("write executions=%d approvals=%d", write.executions, approvalEvents)
	}
	if beforeCalls != 1 {
		t.Fatalf("BeforeTool 次数 = %d，期望只有 search_tools 的 1 次", beforeCalls)
	}
	if !blocked || planEvents != 1 || final == nil || final.Reply != "执行阶段完成。" {
		t.Fatalf("blocked=%v final=%#v", blocked, final)
	}
	for index, request := range provider.requests {
		if index < 3 && !hasReminder(request, prompt.ReminderMode, "plan-only") {
			t.Fatalf("第 %d 个 plan-only 请求缺少模式 instruction", index+1)
		}
		if index == 3 && hasReminder(request, prompt.ReminderMode, "plan-only") {
			t.Fatal("批准后的 act 请求仍包含 plan-only instruction")
		}
		if request.AdditionalInstruction != "" {
			t.Fatalf("第 %d 个请求仍使用旧 AdditionalInstruction", index+1)
		}
	}
}

func TestPlanApprovalContinuesActReActInSameRun(t *testing.T) {
	registry := tool.NewRegistry()
	write := &stubTool{name: "write_file", output: "written"}
	_ = registry.Register(write)
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	provider := &scriptedProvider{responses: []llm.Completion{
		{Message: llm.Message{Role: "assistant", Content: "计划：创建文件。"}, StopReason: "stop"},
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
			ID: "search-1", Name: "search_tools",
			Arguments: json.RawMessage(`{"query":"write_file"}`),
		}}}, StopReason: "tool_calls"},
		{Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
			ID: "write-1", Name: "write_file", Arguments: json.RawMessage(`{}`),
		}}}, StopReason: "tool_calls"},
		{Message: llm.Message{Role: "assistant", Content: "任务已经完成。"}, StopReason: "stop"},
	}}
	runner, _ := New(provider, registry, executor)

	var final *TurnResult
	planEvents := 0
	toolApprovals := 0
	terminalEvents := 0
	for event := range runner.RunWithOptions(
		context.Background(), nil, "创建文件", RunOptions{Mode: ModePlanOnly},
	) {
		switch event.Kind {
		case EventPlanReady:
			planEvents++
			event.Plan.Reply <- true
		case EventApprovalRequired:
			toolApprovals++
			event.Approval.Reply <- permission.ApprovalOnce
		case EventFinalReply:
			terminalEvents++
			final = event.Turn
		case EventCancelled, EventError:
			terminalEvents++
		}
	}

	if planEvents != 1 || toolApprovals != 1 || write.executions != 1 {
		t.Fatalf(
			"plan=%d tool approvals=%d write executions=%d",
			planEvents, toolApprovals, write.executions,
		)
	}
	if terminalEvents != 1 || final == nil || final.Reply != "任务已经完成。" {
		t.Fatalf("terminal=%d final=%#v", terminalEvents, final)
	}
	if len(provider.requests) != 4 {
		t.Fatalf("Provider 请求数 = %d", len(provider.requests))
	}
	if !hasReminder(provider.requests[0], prompt.ReminderMode, "plan-only") {
		t.Fatal("规划请求缺少 plan-only instruction")
	}
	for index := 1; index < len(provider.requests); index++ {
		if hasReminder(provider.requests[index], prompt.ReminderMode, "plan-only") {
			t.Fatalf("第 %d 个 act 请求仍包含 plan-only instruction", index+1)
		}
	}
	messages := provider.requests[1].Messages
	if len(messages) != 4 ||
		messages[0].Role != llm.RoleInstruction ||
		messages[1].Content != "创建文件" ||
		messages[2].Content != "计划：创建文件。" ||
		!strings.Contains(messages[3].Content, "计划已获批准") {
		t.Fatalf("批准后的消息 = %#v", messages)
	}
}

func TestPlanOnlyInstructionCadenceAndUsage(t *testing.T) {
	registry := tool.NewRegistry()
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	responses := make([]llm.Completion, 6)
	for index := 0; index < 5; index++ {
		responses[index] = llm.Completion{
			Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{
				ID: "search-" + string(rune('a'+index)), Name: "search_tools",
				Arguments: json.RawMessage(`{"query":"none"}`),
			}}},
			StopReason: "tool_calls",
			Usage: llm.Usage{
				InputTokens: 100, OutputTokens: 10, CacheReadInputTokens: int64(index * 20),
			},
		}
	}
	responses[5] = llm.Completion{
		Message:    llm.Message{Role: llm.RoleAssistant, Content: "计划"},
		StopReason: "stop",
		Usage:      llm.Usage{InputTokens: 100, OutputTokens: 10, CacheReadInputTokens: 100},
	}
	provider := &scriptedProvider{responses: responses}
	runner, _ := New(provider, registry, executor)

	var usageEvents int
	var terminal *TurnResult
	for event := range runner.RunWithOptions(
		context.Background(), nil, "规划", RunOptions{Mode: ModePlanOnly},
	) {
		if event.Kind == EventCacheUsage {
			usageEvents++
		}
		if event.Kind == EventPlanReady {
			event.Plan.Reply <- false
		}
		if event.Kind == EventCancelled {
			terminal = event.Turn
		}
	}
	if usageEvents != 6 {
		t.Fatalf("cache_usage 事件数 = %d", usageEvents)
	}
	if terminal == nil || terminal.Usage.InputTokens != 600 ||
		terminal.Usage.OutputTokens != 60 ||
		terminal.Usage.CacheReadInputTokens != 300 {
		t.Fatalf("聚合 Usage = %#v", terminal)
	}
	for index, request := range provider.requests {
		mode := reminderContent(request, prompt.ReminderMode)
		want := prompt.PlanOnlyReminder
		if index == 0 || index == 4 {
			want = prompt.PlanOnlyInstruction
		}
		if !strings.Contains(mode, want) {
			t.Fatalf("第 %d 轮模式指令 = %q，期望包含 %q", index+1, mode, want)
		}
	}
}

func TestRejectedPlanEndsRunWithoutAct(t *testing.T) {
	registry := tool.NewRegistry()
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	provider := &scriptedProvider{responses: []llm.Completion{{
		Message: llm.Message{Role: "assistant", Content: "计划内容"}, StopReason: "stop",
	}}}
	runner, _ := New(provider, registry, executor)

	var terminal Event
	for event := range runner.RunWithOptions(
		context.Background(), nil, "规划任务", RunOptions{Mode: ModePlanOnly},
	) {
		if event.Kind == EventPlanReady {
			event.Plan.Reply <- false
		}
		if event.Kind == EventCancelled {
			terminal = event
		}
	}
	if terminal.Kind != EventCancelled || !strings.Contains(terminal.Err.Error(), "拒绝执行计划") {
		t.Fatalf("拒绝后的终端事件 = %#v", terminal)
	}
	if len(provider.requests) != 1 {
		t.Fatalf("拒绝计划后仍调用 Provider %d 次", len(provider.requests))
	}
}

func TestInvalidModeFailsBeforeProvider(t *testing.T) {
	registry := tool.NewRegistry()
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	provider := &scriptedProvider{}
	runner, _ := New(provider, registry, executor)

	var events []Event
	for event := range runner.RunWithOptions(
		context.Background(), nil, "test", RunOptions{Mode: "invalid"},
	) {
		events = append(events, event)
	}
	if len(events) != 1 || events[0].Kind != EventError {
		t.Fatalf("事件 = %#v", events)
	}
	if len(provider.requests) != 0 {
		t.Fatalf("无效模式调用了 Provider %d 次", len(provider.requests))
	}
}

func TestConflictingStopReasonPairsToolCalls(t *testing.T) {
	registry := tool.NewRegistry()
	read := &stubTool{name: "read_file", output: "content"}
	_ = registry.Register(read)
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	provider := &scriptedProvider{responses: []llm.Completion{{
		Message: llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
			ID: "conflict", Name: "search_tools",
			Arguments: json.RawMessage(`{"query":"read_file"}`),
		}}},
		StopReason: "stop",
	}}}
	runner, _ := New(provider, registry, executor)

	var errorEvent *Event
	for event := range runner.Run(context.Background(), nil, "test") {
		if event.Kind == EventError {
			copy := event
			errorEvent = &copy
		}
	}
	if errorEvent == nil || errorEvent.Turn == nil {
		t.Fatalf("缺少错误事件: %#v", errorEvent)
	}
	if hasDanglingToolCalls(errorEvent.Turn.Trace) {
		t.Fatalf("协议冲突留下悬空调用: %#v", errorEvent.Turn.Trace)
	}
	if read.executions != 0 {
		t.Fatalf("协议冲突仍执行工具 %d 次", read.executions)
	}
}

func TestAgentEmitsUserThinkingTextAndFinalEvents(t *testing.T) {
	registry := tool.NewRegistry()
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	provider := &eventProvider{events: []llm.StreamEvent{
		{ThinkingDelta: "分析"},
		{TextDelta: "回答"},
		{Done: &llm.Completion{
			Message:    llm.Message{Role: "assistant", Content: "回答"},
			StopReason: "stop",
		}},
	}}
	runner, _ := New(provider, registry, executor)

	var kinds []EventType
	for event := range runner.Run(context.Background(), nil, "问题") {
		kinds = append(kinds, event.Kind)
		if event.Mode != ModeAct {
			t.Fatalf("事件 mode = %s", event.Mode)
		}
	}
	want := []EventType{
		EventUserMessage, EventThinkingDelta, EventModelTextDelta, EventFinalReply,
	}
	if len(kinds) != len(want) {
		t.Fatalf("事件 = %v", kinds)
	}
	for index := range want {
		if kinds[index] != want[index] {
			t.Fatalf("事件 = %v，期望 %v", kinds, want)
		}
	}
}

func TestRunStopsAtProviderAndToolLimitsWithoutDanglingCalls(t *testing.T) {
	for _, test := range []struct {
		name              string
		toolCallsPerReply int
		wantProviderCalls int
		wantError         string
	}{
		{
			name: "provider limit", toolCallsPerReply: 1,
			wantProviderCalls: MaxProviderCalls, wantError: "模型调用超过上限",
		},
		{
			name: "tool limit", toolCallsPerReply: 3,
			wantProviderCalls: 9, wantError: "工具调用超过上限",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := tool.NewRegistry()
			if err := registry.Register(tool.NewSearchTools(registry)); err != nil {
				t.Fatal(err)
			}
			executor, _ := tool.NewExecutor(registry)
			provider := &repeatingProvider{toolCallsPerReply: test.toolCallsPerReply}
			runner, _ := New(provider, registry, executor)

			var errorEvent *Event
			for event := range runner.Run(context.Background(), nil, "循环调用") {
				if event.Kind == EventError {
					copy := event
					errorEvent = &copy
				}
			}
			if errorEvent == nil || !strings.Contains(errorEvent.Err.Error(), test.wantError) {
				t.Fatalf("错误事件 = %#v", errorEvent)
			}
			if provider.calls != test.wantProviderCalls {
				t.Fatalf("Provider 调用次数 = %d，期望 %d", provider.calls, test.wantProviderCalls)
			}
			if errorEvent.Turn != nil && hasDanglingToolCalls(errorEvent.Turn.Trace) {
				t.Fatalf("Trace 存在悬空 tool call: %#v", errorEvent.Turn.Trace)
			}
		})
	}
}

func definitionNames(request llm.StreamRequest) []string {
	names := make([]string, len(request.Tools))
	for index, definition := range request.Tools {
		names[index] = definition.Name
	}
	return names
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func hasReminder(request llm.StreamRequest, kind, containsText string) bool {
	return strings.Contains(reminderContent(request, kind), containsText)
}

func reminderContent(request llm.StreamRequest, kind string) string {
	marker := `type="` + kind + `"`
	for _, message := range request.Messages {
		if message.Role == llm.RoleInstruction && strings.Contains(message.Content, marker) {
			return message.Content
		}
	}
	return ""
}

func hasDanglingToolCalls(messages []llm.Message) bool {
	for index, message := range messages {
		if len(message.ToolCalls) == 0 {
			continue
		}
		if index+1 >= len(messages) || len(messages[index+1].ToolResults) != len(message.ToolCalls) {
			return true
		}
	}
	return false
}
