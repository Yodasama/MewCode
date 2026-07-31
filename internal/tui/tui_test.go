package tui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"mewcode/internal/agent"
	"mewcode/internal/config"
	"mewcode/internal/llm"
	"mewcode/internal/permission"
	"mewcode/internal/tool"
)

type fakeProvider struct {
	response []llm.StreamEvent
	requests chan llm.StreamRequest
}

func (p *fakeProvider) Name() string  { return "fake" }
func (p *fakeProvider) Model() string { return "fake-model" }
func (p *fakeProvider) Stream(_ context.Context, request llm.StreamRequest) <-chan llm.StreamEvent {
	p.requests <- request
	events := make(chan llm.StreamEvent, len(p.response))
	for _, event := range p.response {
		events <- event
	}
	close(events)
	return events
}

func TestFailedTurnKeepsStructuredTrace(t *testing.T) {
	t.Parallel()
	m := testModel()
	fake := &fakeProvider{
		response: []llm.StreamEvent{{Err: errors.New("bad key")}},
		requests: make(chan llm.StreamRequest, 1),
	}
	m.provider = fake
	m.agent, _ = agent.New(fake, m.registry, m.executor)
	m.textarea.SetValue("失败请求")

	next, _ := m.submit()
	streaming := next.(Model)
	userEvent := <-streaming.events
	next, _ = streaming.updateStreaming(agentEventMsg(userEvent))
	streaming = next.(Model)
	request := <-fake.requests
	if len(request.Messages) != 3 ||
		request.Messages[0].Role != llm.RoleInstruction ||
		!strings.Contains(request.Messages[0].Content, `type="environment"`) ||
		request.Messages[1].Role != llm.RoleInstruction ||
		!strings.Contains(request.Messages[1].Content, `type="hint"`) ||
		request.Messages[2].Content != "失败请求" {
		t.Fatalf("请求消息 = %#v", request.Messages)
	}

	event := <-streaming.events
	next, _ = streaming.updateStreaming(agentEventMsg(event))
	idle := next.(Model)
	if messages := idle.conv.Messages(); len(messages) != 1 || messages[0].Content != "失败请求" {
		t.Fatalf("失败轮次 trace = %#v", messages)
	}
	if idle.state != stateIdle {
		t.Fatalf("state = %v，期望 idle", idle.state)
	}
}

func TestSuccessfulTurnEntersHistory(t *testing.T) {
	t.Parallel()
	m := testModel()
	fake := &fakeProvider{
		response: []llm.StreamEvent{
			{TextDelta: "成功回复"},
			{Done: &llm.Completion{Message: llm.Message{Role: "assistant", Content: "成功回复"}}},
		},
		requests: make(chan llm.StreamRequest, 1),
	}
	m.provider = fake
	m.agent, _ = agent.New(fake, m.registry, m.executor)
	m.textarea.SetValue("成功请求")

	next, _ := m.submit()
	streaming := next.(Model)
	userEvent := <-streaming.events
	next, _ = streaming.updateStreaming(agentEventMsg(userEvent))
	streaming = next.(Model)
	<-fake.requests
	for streaming.state != stateIdle {
		event := <-streaming.events
		next, _ = streaming.updateStreaming(agentEventMsg(event))
		streaming = next.(Model)
	}
	idle := streaming

	messages := idle.conv.Messages()
	if len(messages) != 2 ||
		messages[0].Role != "user" || messages[0].Content != "成功请求" ||
		messages[1].Role != "assistant" || messages[1].Content != "成功回复" {
		t.Fatalf("成功历史 = %#v", messages)
	}
}

func TestManualCompactReplacesConversation(t *testing.T) {
	m := testModel()
	fake := &fakeProvider{
		response: []llm.StreamEvent{{Done: &llm.Completion{
			Message: llm.Message{
				Role:    llm.RoleAssistant,
				Content: tuiSummaryResponse(),
			},
		}}},
		requests: make(chan llm.StreamRequest, 1),
	}
	m.provider = fake
	m.agent, _ = agent.New(fake, m.registry, m.executor)
	m.conv.AddUser("保持原样")
	history := m.conv.Messages()
	m.textarea.SetValue("/compact")

	next, _ := m.submit()
	compacting := next.(Model)
	if compacting.state != stateCompacting {
		t.Fatalf("/compact state = %v", compacting.state)
	}
	msg := waitForCompaction(context.Background(), compacting.agent, history)()
	next, _ = compacting.updateCompacting(msg)
	idle := next.(Model)
	if idle.state != stateIdle {
		t.Fatalf("压缩完成 state = %v", idle.state)
	}
	messages := idle.conv.Messages()
	if len(messages) != 2 || !strings.Contains(messages[0].Content, "保持原样") {
		t.Fatalf("压缩后历史 = %#v", messages)
	}
	request := <-fake.requests
	if len(request.Tools) != 0 || request.SystemPrompt == "" {
		t.Fatalf("手动摘要请求 = %#v", request)
	}
}

func TestManualCompactEmptyHistoryReturnsToIdle(t *testing.T) {
	m := testModel()
	m.textarea.SetValue("/compact")
	next, _ := m.submit()
	compacting := next.(Model)
	msg := waitForCompaction(context.Background(), compacting.agent, nil)()
	next, _ = compacting.updateCompacting(msg)
	idle := next.(Model)
	if idle.state != stateIdle || len(idle.conv.Messages()) != 0 {
		t.Fatalf("空历史压缩后 model = %#v", idle)
	}
}

func TestCtrlCCancelsManualCompaction(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.state = stateCompacting
	cancelled := false
	m.runCancel = func() {
		cancelled = true
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	got := next.(Model)
	if !cancelled || got.state != stateCompacting {
		t.Fatalf("Ctrl+C 后 cancelled=%t state=%v", cancelled, got.state)
	}
	next, _ = got.updateCompacting(compactionDoneMsg{err: context.Canceled})
	if next.(Model).state != stateIdle {
		t.Fatalf("取消完成后 state=%v", next.(Model).state)
	}
}

func tuiSummaryResponse() string {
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

func TestAltEnterAddsNewline(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.textarea.SetValue("第一行")
	next, _ := m.updateIdle(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt})
	got := next.(Model).textarea.Value()
	if got != "第一行\n" {
		t.Fatalf("Alt+Enter 后输入 = %q", got)
	}
}

func TestApprovalDefaultsToDenyAndAllowsY(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		key  tea.KeyPressMsg
		want permission.ApprovalChoice
	}{
		{key: tea.KeyPressMsg{Code: tea.KeyEnter}, want: permission.ApprovalDeny},
		{key: tea.KeyPressMsg{Code: tea.KeyEsc}, want: permission.ApprovalDeny},
		{key: tea.KeyPressMsg{Code: 'n', Text: "n"}, want: permission.ApprovalDeny},
		{key: tea.KeyPressMsg{Code: 'N', Text: "N"}, want: permission.ApprovalDeny},
		{key: tea.KeyPressMsg{Code: 'y', Text: "y"}, want: permission.ApprovalOnce},
		{key: tea.KeyPressMsg{Code: 's', Text: "s"}, want: permission.ApprovalSession},
		{key: tea.KeyPressMsg{Code: 'p', Text: "p"}, want: permission.ApprovalProject},
		{key: tea.KeyPressMsg{Code: 'g', Text: "g"}, want: permission.ApprovalGlobal},
	} {
		m := testModel()
		reply := make(chan permission.ApprovalChoice, 1)
		m.state = stateConfirming
		m.events = make(chan agent.Event)
		m.approval = &agent.ApprovalRequest{Reply: reply}
		next, _ := m.updateConfirming(test.key)
		if got := <-reply; got != test.want {
			t.Fatalf("按键 %q 的审批结果 = %v", test.key.String(), got)
		}
		if next.(Model).state != stateStreaming {
			t.Fatalf("按键 %q 后未恢复执行状态", test.key.String())
		}
	}
}

func TestPermissionCommandChangesSessionMode(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	workspace, err := tool.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := permission.NewManager(
		workspace, t.TempDir(), permission.Config{}, permission.Config{},
		"", filepath.Join(root, ".mewcode", "config.yaml"),
	)
	if err != nil {
		t.Fatal(err)
	}
	m := testModel()
	m.permissions = manager
	m.textarea.SetValue("/permissions strict")
	next, _ := m.submit()
	if got := manager.Mode(); got != permission.ModeStrict {
		t.Fatalf("权限模式 = %s", got)
	}
	if !strings.Contains(next.(Model).statusBar(), "STRICT") {
		t.Fatalf("状态栏未显示 STRICT: %q", next.(Model).statusBar())
	}
}

func TestInvalidPermissionCommandKeepsMode(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	workspace, err := tool.NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := permission.NewManager(
		workspace, t.TempDir(), permission.Config{}, permission.Config{},
		"", filepath.Join(root, ".mewcode", "config.yaml"),
	)
	if err != nil {
		t.Fatal(err)
	}
	m := testModel()
	m.permissions = manager
	m.textarea.SetValue("/permissions unsafe")
	m.submit()
	if got := manager.Mode(); got != permission.ModeDefault {
		t.Fatalf("非法命令改变了权限模式: %s", got)
	}
}

func TestPlanApprovalAutomaticallySwitchesToAct(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.mode = agent.ModePlanOnly
	m.state = stateConfirming
	m.events = make(chan agent.Event)
	reply := make(chan bool, 1)
	m.plan = &agent.PlanApproval{Plan: "执行计划", Reply: reply}

	if !strings.Contains(m.conversationView(), "自动进入 ACT") {
		t.Fatalf("计划审批界面未显示: %q", m.conversationView())
	}
	next, cmd := m.updateConfirming(tea.KeyPressMsg{Code: 'y', Text: "y"})
	got := next.(Model)
	if !<-reply {
		t.Fatal("计划批准结果为 false")
	}
	if got.mode != agent.ModeAct || got.state != stateStreaming || got.plan != nil {
		t.Fatalf("批准后 mode=%s state=%v plan=%#v", got.mode, got.state, got.plan)
	}
	if cmd == nil {
		t.Fatal("批准计划后没有继续等待 Agent 事件")
	}
}

func TestPlanRejectionKeepsPlanMode(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.mode = agent.ModePlanOnly
	m.state = stateConfirming
	m.events = make(chan agent.Event)
	reply := make(chan bool, 1)
	m.plan = &agent.PlanApproval{Plan: "执行计划", Reply: reply}

	next, _ := m.updateConfirming(tea.KeyPressMsg{Code: 'n', Text: "n"})
	got := next.(Model)
	if <-reply {
		t.Fatal("计划拒绝结果为 true")
	}
	if got.mode != agent.ModePlanOnly || got.state != stateStreaming {
		t.Fatalf("拒绝后 mode=%s state=%v", got.mode, got.state)
	}
}

func TestToolSummaryLimits(t *testing.T) {
	t.Parallel()
	if got := truncateText(strings.Repeat("a", 3000), 2048); len(got) > 2048 {
		t.Fatalf("参数摘要长度 = %d", len(got))
	}
	if got := truncateText(strings.Repeat("中", 600), 500); len(got) > 500 || strings.ToValidUTF8(got, "") != got {
		t.Fatalf("结果摘要不是 500 字节内的合法 UTF-8: %q", got)
	}
}

func TestCtrlCCancelsWhileConfirming(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.state = stateConfirming
	runCtx, runCancel := context.WithCancel(m.ctx)
	m.runCancel = runCancel
	m.events = make(chan agent.Event)
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("Ctrl+C 没有等待取消事件")
	}
	select {
	case <-runCtx.Done():
	default:
		t.Fatal("Ctrl+C 没有取消 agent context")
	}
	if next.(Model).ctx.Err() != nil {
		t.Fatal("运行中 Ctrl+C 不应取消 TUI 主 context")
	}
}

func TestCtrlCCancelsWhileStreamingWithoutSecondEventWait(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.state = stateStreaming
	runCtx, runCancel := context.WithCancel(m.ctx)
	m.runCancel = runCancel
	m.events = make(chan agent.Event)

	next, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd != nil {
		t.Fatal("streaming 已有事件等待，Ctrl+C 不应再启动第二个等待")
	}
	select {
	case <-runCtx.Done():
	default:
		t.Fatal("Ctrl+C 没有取消 agent context")
	}
	if next.(Model).ctx.Err() != nil {
		t.Fatal("运行中 Ctrl+C 不应取消 TUI 主 context")
	}
}

func TestPlanAndActCommandsOnlySwitchIdleMode(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.textarea.SetValue("/plan")
	next, _ := m.submit()
	planned := next.(Model)
	if planned.mode != agent.ModePlanOnly || planned.state != stateIdle {
		t.Fatalf("/plan 后 mode=%s state=%v", planned.mode, planned.state)
	}
	if !strings.Contains(planned.statusBar(), "PLAN") {
		t.Fatalf("状态栏未显示 PLAN: %q", planned.statusBar())
	}

	planned.textarea.SetValue("/act")
	next, _ = planned.submit()
	active := next.(Model)
	if active.mode != agent.ModeAct || active.state != stateIdle {
		t.Fatalf("/act 后 mode=%s state=%v", active.mode, active.state)
	}
}

func TestIdleCtrlCExits(t *testing.T) {
	t.Parallel()
	m := testModel()
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatal("idle Ctrl+C 没有退出命令")
	}
	select {
	case <-next.(Model).ctx.Done():
	default:
		t.Fatal("idle Ctrl+C 没有取消主 context")
	}
}

func TestThinkingStateDoesNotEnterReply(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.state = stateStreaming
	m.events = make(chan agent.Event)
	next, _ := m.updateStreaming(agentEventMsg(agent.Event{
		Kind: agent.EventThinkingDelta, Text: "内部分析", Iteration: 1,
	}))
	got := next.(Model)
	if !got.thinking || got.curReply != "" {
		t.Fatalf("thinking=%v reply=%q", got.thinking, got.curReply)
	}
	if !strings.Contains(got.conversationView(), "Thinking") {
		t.Fatalf("thinking 状态未显示: %q", got.conversationView())
	}
}

func TestCacheUsageBlockOnlyUsesReportedValues(t *testing.T) {
	t.Parallel()
	got := cacheUsageBlock(llm.Usage{
		CacheReadInputTokens: 80, CacheCreationInputTokens: 20,
	}, 80)
	if !strings.Contains(got, "read 80") || !strings.Contains(got, "write 20") {
		t.Fatalf("缓存展示 = %q", got)
	}
}

func TestCompactionStatsBlockIsSingleMutedLine(t *testing.T) {
	t.Parallel()
	got := compactionStatsBlock(agent.CompactionStats{
		BeforeTokens: 4744,
		AfterTokens:  539,
	}, true)
	for _, want := range []string{
		"◊ Compacted:",
		"4,744",
		"539",
		"estimated tokens",
		"\x1b[38;",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("压缩提示缺少 %q: %q", want, got)
		}
	}
	if strings.Contains(got, "\n") {
		t.Fatalf("压缩提示不是单行: %q", got)
	}
}

func TestProviderListDoesNotExposeAPIKey(t *testing.T) {
	t.Parallel()
	registry, executor := testRuntime()
	m := New([]config.ProviderConfig{
		{Name: "one", Protocol: "openai", Model: "model-one", APIKey: "secret-one"},
		{Name: "two", Protocol: "anthropic", Model: "model-two", APIKey: "secret-two"},
	}, "banner", registry, executor)
	next, _ := m.Update(screenReadyMsg{})
	m = next.(Model)
	view := m.View().Content
	if strings.Contains(view, "secret-one") || strings.Contains(view, "secret-two") {
		t.Fatal("provider 列表泄露 api_key")
	}
}

func TestSingleProviderHandlesWindowSize(t *testing.T) {
	t.Parallel()
	m := testModel()
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	got := next.(Model)
	if got.width != 100 || got.height != 30 {
		t.Fatalf("窗口尺寸 = %dx%d", got.width, got.height)
	}
}

func TestSingleProviderStartsFocused(t *testing.T) {
	t.Parallel()
	m := testModel()
	if !m.textarea.Focused() {
		t.Fatal("单 provider 启动时输入框未聚焦")
	}
}

func TestMarkdownAndTextareaDoNotPaintBackground(t *testing.T) {
	t.Parallel()
	m := testModel()
	markdown := m.renderAssistant(
		"# 标题\n\n`main()`\n\n```go\nconst version = \"0.1.0\"\n```",
		0,
		llm.Usage{},
	)
	input := m.textarea.View()
	for name, rendered := range map[string]string{"markdown": markdown, "textarea": input} {
		if strings.Contains(rendered, "\x1b[48;") {
			t.Fatalf("%s 包含背景色 ANSI 控制码: %q", name, rendered)
		}
	}
}

func TestStreamingReplyAppearsInsideViewport(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.state = stateStreaming
	m.events = make(chan agent.Event)
	next, _ := m.updateStreaming(agentEventMsg(agent.Event{
		Kind:      agent.EventModelTextDelta,
		Text:      "正在流式输出",
		Iteration: 1,
	}))
	got := next.(Model)
	view := got.conversationView()
	if !strings.Contains(view, "正在流式输出") || !strings.Contains(view, "Imagining") {
		t.Fatalf("流式动态区内容 = %q", view)
	}
}

func TestThinkingMarkdownUsesMutedTextAndSyntaxColors(t *testing.T) {
	t.Parallel()
	style := newThinkingMarkdownStyle(true)
	if style.Document.Color == nil || *style.Document.Color != "#a6adc8" {
		t.Fatalf("思考过程正文颜色 = %v", style.Document.Color)
	}
	chroma := style.CodeBlock.Chroma
	if chroma == nil || chroma.Keyword.Color == nil || chroma.LiteralString.Color == nil ||
		*chroma.Keyword.Color == *chroma.LiteralString.Color {
		t.Fatalf("思考过程代码缺少语法配色: %#v", chroma)
	}

	m := testModel()
	got := m.renderThinking("说明\n\n```go\nconst message = \"hello\"\n```")
	if !strings.Contains(got, "message") || !strings.Contains(got, "\x1b[38;") {
		t.Fatalf("思考过程未经过 Markdown 高亮: %q", got)
	}
}

func TestFinalReplyReplacesStreamingBlockInViewport(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.state = stateStreaming
	m.curReply = "尚未完成的流式内容"
	next, _ := m.updateStreaming(agentEventMsg(agent.Event{
		Kind: agent.EventFinalReply,
		Text: "最终回复",
		Turn: &agent.TurnResult{
			Reply: "最终回复",
			Usage: llm.Usage{InputTokens: 10, OutputTokens: 2},
		},
	}))
	got := next.(Model)
	if got.state != stateIdle || got.curReply != "" {
		t.Fatalf("最终回复后 state=%v curReply=%q", got.state, got.curReply)
	}
	view := got.renderTranscript()
	if !strings.Contains(view, "最终回复") ||
		strings.Contains(view, "尚未完成的流式内容") {
		t.Fatalf("最终 transcript = %q", view)
	}
	if strings.Count(view, horizontalSeparator(got.width)) != 2 {
		t.Fatalf("最终回复没有上下分隔线: %q", view)
	}
}

func TestConversationUsesFullScreenViewport(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.resize(100, 40)
	view := m.View()
	if !view.AltScreen || view.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf(
			"全屏设置 AltScreen=%t MouseMode=%v",
			view.AltScreen,
			view.MouseMode,
		)
	}
	if height := lipgloss.Height(view.Content); height != 40 {
		t.Fatalf("全屏视图高度 = %d，期望 40", height)
	}
}

func TestViewportOnlyFollowsNewOutputAtBottom(t *testing.T) {
	t.Parallel()
	m := testModel()
	m.resize(40, 12)
	for index := range 30 {
		m.appendTranscript(transcriptEntry{
			kind: transcriptInfo,
			text: strings.Repeat("line ", index%3+1),
		})
	}
	if !m.viewport.AtBottom() {
		t.Fatal("追加初始内容后 viewport 未跟随到底部")
	}

	m.viewport.PageUp()
	scrolledOffset := m.viewport.YOffset()
	m.appendTranscript(transcriptEntry{
		kind: transcriptInfo,
		text: "用户查看历史时的新输出",
	})
	if m.viewport.YOffset() != scrolledOffset {
		t.Fatalf(
			"查看历史时被强制滚动: before=%d after=%d",
			scrolledOffset,
			m.viewport.YOffset(),
		)
	}

	m.viewport.GotoBottom()
	m.appendTranscript(transcriptEntry{
		kind: transcriptInfo,
		text: "底部的新输出",
	})
	if !m.viewport.AtBottom() {
		t.Fatal("位于底部时没有跟随新输出")
	}
}

func TestAssistantBlockSeparatesMessagesAndSummarizesUsage(t *testing.T) {
	t.Parallel()
	m := testModel()
	got := m.renderAssistant("完成", 2*time.Second, llm.Usage{
		InputTokens:              1200,
		OutputTokens:             345,
		CacheReadInputTokens:     800,
		CacheCreationInputTokens: 20,
	})
	separator := horizontalSeparator(m.width)
	if strings.Count(got, separator) != 2 {
		t.Fatalf("模型回复没有上下分隔线: %q", got)
	}
	for _, want := range []string{
		"Tokens: 1,200 input",
		"345 output",
		"1,545 total",
		"Cache: 800 read",
		"20 write",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("模型回复摘要未包含 %q: %q", want, got)
		}
	}
}

func TestResponseSummaryReportsUnavailableUsage(t *testing.T) {
	t.Parallel()
	if got := responseSummary(time.Second, llm.Usage{}); !strings.Contains(got, "Tokens unavailable") {
		t.Fatalf("缺少 usage 时摘要 = %q", got)
	}
}

func TestTerminalThemeAdaptsToLightBackground(t *testing.T) {
	t.Parallel()
	m := testModel()
	darkKeyword := newMarkdownStyle(true).CodeBlock.Chroma.Keyword.Color
	lightKeyword := newMarkdownStyle(false).CodeBlock.Chroma.Keyword.Color
	if darkKeyword == nil || lightKeyword == nil || *darkKeyword == *lightKeyword {
		t.Fatalf("Markdown 明暗主题未使用不同配色: dark=%v light=%v", darkKeyword, lightKeyword)
	}

	next, _ := m.Update(tea.BackgroundColorMsg{Color: lipgloss.Color("#ffffff")})
	themed := next.(Model)
	if themed.darkBG {
		t.Fatal("浅色终端背景被识别为深色")
	}
	if themed.renderer == nil {
		t.Fatal("切换终端背景后未重建 Markdown renderer")
	}
}

func TestInformationalStylesUseTerminalForeground(t *testing.T) {
	t.Parallel()
	for name, rendered := range map[string]string{
		"status": statusStyle.Render("Thinking…"),
		"error":  errorStyle.Render("Error"),
	} {
		if strings.Contains(rendered, "\x1b[38;") {
			t.Fatalf("%s 使用了固定前景色 ANSI 控制码: %q", name, rendered)
		}
	}
}

func testModel() Model {
	registry, executor := testRuntime()
	m := New([]config.ProviderConfig{{
		Name: "fake", Protocol: "openai", Model: "fake-model", APIKey: "placeholder",
	}}, "banner", registry, executor)
	m.screenReady = true
	m.refreshViewport(true)
	return m
}

func testRuntime() (*tool.Registry, *tool.Executor) {
	registry := tool.NewRegistry()
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	return registry, executor
}
