package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"mewcode/internal/compact"
	"mewcode/internal/llm"
	"mewcode/internal/permission"
	"mewcode/internal/prompt"
	"mewcode/internal/tool"
)

const (
	MaxProviderCalls = 12
	MaxToolCalls     = 24
)

type RunMode string

const (
	ModeAct      RunMode = "act"
	ModePlanOnly RunMode = "plan_only"
)

type AgentState string

const (
	StateReady               AgentState = "ready"
	StateCallingModel        AgentState = "calling_model"
	StateDeciding            AgentState = "deciding"
	StateExecutingReads      AgentState = "executing_reads"
	StateExecutingWrites     AgentState = "executing_writes"
	StateWaitingApproval     AgentState = "waiting_approval"
	StateWaitingPlanApproval AgentState = "waiting_plan_approval"
	StateFinalizing          AgentState = "finalizing"
	StateCompleted           AgentState = "completed"
	StateCancelled           AgentState = "cancelled"
	StateFailed              AgentState = "failed"
)

type EventType string

const (
	EventUserMessage      EventType = "user_message"
	EventThinkingDelta    EventType = "thinking_delta"
	EventModelTextDelta   EventType = "model_text_delta"
	EventToolCallStarted  EventType = "tool_call_started"
	EventToolResult       EventType = "tool_result"
	EventApprovalRequired EventType = "approval_required"
	EventPlanReady        EventType = "plan_ready"
	EventCacheUsage       EventType = "cache_usage"
	EventCompaction       EventType = "compaction"
	EventFinalReply       EventType = "final_reply"
	EventCancelled        EventType = "cancelled"
	EventError            EventType = "error"
)

type ApprovalRequest struct {
	Call     llm.ToolCall
	Summary  string
	Decision permission.Decision
	Target   permission.CallTarget
	Reply    chan permission.ApprovalChoice
}

type PlanApproval struct {
	Plan  string
	Reply chan bool
}

type ToolExecution struct {
	Mode      RunMode
	Iteration int
	CallIndex int
	Call      llm.ToolCall
}

type ToolHooks struct {
	BeforeTool func(context.Context, ToolExecution) error
	AfterTool  func(context.Context, ToolExecution, llm.ToolResult)
}

type RunOptions struct {
	Mode  RunMode
	Hooks ToolHooks
}

type TurnResult struct {
	Reply          string
	History        []llm.Message
	HistoryChanged bool
	Trace          []llm.Message
	Usage          llm.Usage
}

type CompactionStats struct {
	BeforeTokens int64
	AfterTokens  int64
}

type Event struct {
	Kind       EventType
	State      AgentState
	Mode       RunMode
	Iteration  int
	CallIndex  int
	Text       string
	Call       *llm.ToolCall
	ToolResult *llm.ToolResult
	Approval   *ApprovalRequest
	Plan       *PlanApproval
	Usage      *llm.Usage
	Turn       *TurnResult
	Compaction *CompactionStats
	Err        error
}

type Agent struct {
	provider    llm.Provider
	registry    *tool.Registry
	executor    *tool.Executor
	permissions *permission.Manager
	compactor   *compact.Manager
}

func New(
	provider llm.Provider,
	registry *tool.Registry,
	executor *tool.Executor,
	managers ...*permission.Manager,
) (*Agent, error) {
	if provider == nil || registry == nil || executor == nil {
		return nil, fmt.Errorf("provider、registry 和 executor 不能为空")
	}
	if len(managers) > 1 {
		return nil, fmt.Errorf("permission Manager 最多只能提供一个")
	}
	if _, err := registry.Get(tool.SearchToolsName); err != nil {
		return nil, fmt.Errorf("缺少 %s 工具: %w", tool.SearchToolsName, err)
	}
	var manager *permission.Manager
	if len(managers) == 1 {
		manager = managers[0]
	}
	contextWindow := int64(0)
	if configured, ok := provider.(llm.ContextWindowProvider); ok {
		contextWindow = configured.ContextWindow()
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("获取 compaction 工作区失败: %w", err)
	}
	compactor, err := compact.NewManager(provider, cwd, contextWindow)
	if err != nil {
		return nil, err
	}
	return &Agent{
		provider: provider, registry: registry, executor: executor,
		permissions: manager, compactor: compactor,
	}, nil
}

// Run 以默认 act 模式执行，保留 ch03 调用方式。
func (a *Agent) Run(ctx context.Context, history []llm.Message, userInput string) <-chan Event {
	return a.RunWithOptions(ctx, history, userInput, RunOptions{})
}

func (a *Agent) RunWithOptions(
	ctx context.Context,
	history []llm.Message,
	userInput string,
	options RunOptions,
) <-chan Event {
	events := make(chan Event, 1)
	go func() {
		defer close(events)
		a.run(ctx, history, userInput, normalizeOptions(options), events)
	}()
	return events
}

func normalizeOptions(options RunOptions) RunOptions {
	if options.Mode == "" {
		options.Mode = ModeAct
	}
	return options
}

func (a *Agent) run(
	ctx context.Context,
	history []llm.Message,
	userInput string,
	options RunOptions,
	events chan Event,
) {
	trace := []llm.Message{{Role: llm.RoleUser, Content: userInput}}
	workingHistory := append([]llm.Message(nil), history...)
	historyChanged := false
	var totalUsage llm.Usage
	if options.Mode != ModeAct && options.Mode != ModePlanOnly {
		a.sendTerminal(events, Event{
			Kind: EventError, State: StateFailed, Mode: options.Mode,
			Err:  fmt.Errorf("不支持的 RunMode %q", options.Mode),
			Turn: &TurnResult{Trace: trace, Usage: totalUsage},
		})
		return
	}

	if !send(ctx, events, Event{
		Kind: EventUserMessage, State: StateReady, Mode: options.Mode, Text: userInput,
	}) {
		a.cancel(
			events, options.Mode, 0, workingHistory, historyChanged,
			trace, totalUsage, ctx.Err(),
		)
		return
	}

	cwd, err := os.Getwd()
	if err != nil {
		cwd = "unavailable"
	}
	environment := llm.Message{
		Role:    llm.RoleInstruction,
		Content: prompt.BuildEnvironmentReminder(cwd, time.Now()),
	}
	active := map[string]bool{tool.SearchToolsName: true}
	var pendingTools []string
	toolCalls := 0

	for iteration := 1; iteration <= MaxProviderCalls; iteration++ {
		if err := ctx.Err(); err != nil {
			a.cancel(
				events, options.Mode, iteration, workingHistory, historyChanged,
				trace, totalUsage, err,
			)
			return
		}

		requestMessages := make([]llm.Message, 0, 3+len(workingHistory)+len(trace))
		requestMessages = append(requestMessages, environment)
		if iteration == 1 {
			requestMessages = append(requestMessages, instructionMessage(
				prompt.ReminderHint,
				"本次 Run 初始仅 search_tools 已激活。对话历史中出现过的其他工具不代表当前可用；需要工作区能力时先调用 search_tools 激活。",
			))
		}
		if options.Mode == ModePlanOnly {
			requestMessages = append(requestMessages, instructionMessage(
				prompt.ReminderMode,
				prompt.ModeInstruction(iteration),
			))
		}
		if len(pendingTools) > 0 {
			requestMessages = append(requestMessages, instructionMessage(
				prompt.ReminderToolsAvailable,
				"以下专用工具现已可用："+strings.Join(pendingTools, "、")+
					"。后续步骤优先使用这些工具，不要用通用 shell 命令代替。",
			))
			pendingTools = nil
		}
		definitions := a.definitions(active)
		dynamicCount := len(requestMessages)
		var prepareErr error
		workingHistory, trace, historyChanged, totalUsage, prepareErr = a.prepareContext(
			ctx,
			workingHistory,
			trace,
			historyChanged,
			totalUsage,
			requestMessages[:dynamicCount],
			definitions,
			options,
			iteration,
			events,
		)
		if prepareErr != nil {
			if ctx.Err() != nil {
				a.cancel(
					events, options.Mode, iteration, workingHistory, historyChanged,
					trace, totalUsage, ctx.Err(),
				)
			} else {
				a.fail(
					events, options.Mode, iteration, workingHistory, historyChanged,
					trace, totalUsage, prepareErr,
				)
			}
			return
		}
		requestMessages = append(requestMessages, workingHistory...)
		requestMessages = append(requestMessages, trace...)
		request := llm.StreamRequest{
			Messages: requestMessages,
			Tools:    definitions,
		}

		var completion *llm.Completion
		for streamEvent := range a.provider.Stream(ctx, request) {
			if streamEvent.Err != nil {
				if err := ctx.Err(); err != nil {
					a.cancel(
						events, options.Mode, iteration, workingHistory, historyChanged,
						trace, totalUsage, err,
					)
				} else {
					a.fail(
						events, options.Mode, iteration, workingHistory, historyChanged,
						trace, totalUsage, streamEvent.Err,
					)
				}
				return
			}
			if streamEvent.ThinkingDelta != "" && !send(ctx, events, Event{
				Kind: EventThinkingDelta, State: StateCallingModel, Mode: options.Mode,
				Iteration: iteration, Text: streamEvent.ThinkingDelta,
			}) {
				a.cancel(
					events, options.Mode, iteration, workingHistory, historyChanged,
					trace, totalUsage, ctx.Err(),
				)
				return
			}
			if streamEvent.TextDelta != "" && !send(ctx, events, Event{
				Kind: EventModelTextDelta, State: StateCallingModel, Mode: options.Mode,
				Iteration: iteration, Text: streamEvent.TextDelta,
			}) {
				a.cancel(
					events, options.Mode, iteration, workingHistory, historyChanged,
					trace, totalUsage, ctx.Err(),
				)
				return
			}
			if streamEvent.Done != nil {
				completion = streamEvent.Done
			}
		}

		if err := ctx.Err(); err != nil {
			a.cancel(
				events, options.Mode, iteration, workingHistory, historyChanged,
				trace, totalUsage, err,
			)
			return
		}
		if completion == nil {
			a.fail(
				events, options.Mode, iteration, workingHistory, historyChanged,
				trace, totalUsage,
				fmt.Errorf("模型流结束但没有完成消息"),
			)
			return
		}
		if !completion.Usage.Empty() {
			totalUsage = totalUsage.Add(completion.Usage)
			usageCopy := completion.Usage
			if !send(ctx, events, Event{
				Kind: EventCacheUsage, State: StateDeciding, Mode: options.Mode,
				Iteration: iteration, Usage: &usageCopy,
			}) {
				a.cancel(
					events, options.Mode, iteration, workingHistory, historyChanged,
					trace, totalUsage, ctx.Err(),
				)
				return
			}
		}

		trace = append(trace, completion.Message)
		calls := completion.Message.ToolCalls
		if len(calls) == 0 {
			if options.Mode == ModePlanOnly {
				approval := &PlanApproval{
					Plan:  completion.Message.Content,
					Reply: make(chan bool, 1),
				}
				if !send(ctx, events, Event{
					Kind: EventPlanReady, State: StateWaitingPlanApproval, Mode: options.Mode,
					Iteration: iteration, Text: completion.Message.Content, Plan: approval,
				}) {
					a.cancel(
						events, options.Mode, iteration, workingHistory, historyChanged,
						trace, totalUsage, ctx.Err(),
					)
					return
				}
				select {
				case approved := <-approval.Reply:
					if !approved {
						a.cancel(
							events, options.Mode, iteration, workingHistory, historyChanged,
							trace, totalUsage,
							fmt.Errorf("用户拒绝执行计划"),
						)
						return
					}
				case <-ctx.Done():
					a.cancel(
						events, options.Mode, iteration, workingHistory, historyChanged,
						trace, totalUsage, ctx.Err(),
					)
					return
				}
				options.Mode = ModeAct
				trace = append(trace, llm.Message{
					Role:      llm.RoleUser,
					Synthetic: true,
					Content: "计划已获批准。现在进入 act 模式，请按照上述计划完成原始任务，" +
						"持续使用工具执行并验证，完成后给出最终结果。",
				})
				continue
			}
			a.sendTerminal(events, Event{
				Kind: EventFinalReply, State: StateCompleted, Mode: options.Mode,
				Iteration: iteration, Text: completion.Message.Content,
				Turn: &TurnResult{
					Reply:   completion.Message.Content,
					History: workingHistory, HistoryChanged: historyChanged,
					Trace: trace, Usage: totalUsage,
				},
			})
			return
		}

		if terminalStopReason(completion.StopReason) {
			results := errorResults(calls, "模型同时返回终止原因和工具调用")
			trace = append(trace, llm.Message{Role: "tool", ToolResults: results})
			a.emitToolResults(ctx, events, options.Mode, iteration, 0, calls, results)
			a.fail(
				events, options.Mode, iteration, workingHistory, historyChanged,
				trace, totalUsage, fmt.Errorf(
					"模型响应协议冲突: stop_reason=%q 且包含工具调用",
					completion.StopReason,
				),
			)
			return
		}

		remaining := MaxToolCalls - toolCalls
		executable := len(calls)
		if executable > remaining {
			executable = remaining
		}
		results := make([]llm.ToolResult, len(calls))
		if executable > 0 {
			activeBefore := copyActive(active)
			executed, cancelled := a.executeCalls(
				ctx, calls[:executable], active, options, iteration, events,
			)
			copy(results, executed)
			toolCalls += executable
			pendingTools = append(pendingTools, newActiveTools(activeBefore, active)...)
			if cancelled {
				for index := executable; index < len(calls); index++ {
					results[index] = cancelledResult(calls[index])
				}
				trace = append(trace, llm.Message{Role: "tool", ToolResults: results})
				a.cancel(
					events, options.Mode, iteration, workingHistory, historyChanged,
					trace, totalUsage, ctx.Err(),
				)
				return
			}
		}
		if executable < len(calls) {
			for index := executable; index < len(calls); index++ {
				results[index] = llm.ToolResult{
					ToolCallID: calls[index].ID,
					Name:       calls[index].Name,
					Output:     fmt.Sprintf("单轮工具调用超过上限 %d", MaxToolCalls),
					IsError:    true,
				}
			}
			a.emitToolResults(
				ctx, events, options.Mode, iteration, executable,
				calls[executable:], results[executable:],
			)
			trace = append(trace, llm.Message{Role: "tool", ToolResults: results})
			a.fail(
				events, options.Mode, iteration, workingHistory, historyChanged,
				trace, totalUsage, fmt.Errorf("单轮工具调用超过上限 %d", MaxToolCalls),
			)
			return
		}
		trace = append(trace, llm.Message{Role: "tool", ToolResults: results})
	}

	a.fail(
		events, options.Mode, MaxProviderCalls, workingHistory, historyChanged,
		trace, totalUsage, fmt.Errorf("单轮模型调用超过上限 %d", MaxProviderCalls),
	)
}

func terminalStopReason(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "stop", "end_turn":
		return true
	default:
		return false
	}
}

func errorResults(calls []llm.ToolCall, message string) []llm.ToolResult {
	results := make([]llm.ToolResult, len(calls))
	for index, call := range calls {
		results[index] = llm.ToolResult{
			ToolCallID: call.ID, Name: call.Name, Output: message, IsError: true,
		}
	}
	return results
}

func (a *Agent) emitToolResults(
	ctx context.Context,
	events chan<- Event,
	mode RunMode,
	iteration int,
	offset int,
	calls []llm.ToolCall,
	results []llm.ToolResult,
) {
	for index := range results {
		callCopy := calls[index]
		resultCopy := results[index]
		send(ctx, events, Event{
			Kind: EventToolResult, State: StateDeciding, Mode: mode,
			Iteration: iteration, CallIndex: offset + index,
			Call: &callCopy, ToolResult: &resultCopy, Text: resultCopy.Output,
		})
	}
}

func (a *Agent) fail(
	events chan<- Event,
	mode RunMode,
	iteration int,
	history []llm.Message,
	historyChanged bool,
	trace []llm.Message,
	usage llm.Usage,
	err error,
) {
	a.sendTerminal(events, Event{
		Kind: EventError, State: StateFailed, Mode: mode, Iteration: iteration,
		Err: err, Turn: &TurnResult{
			History: history, HistoryChanged: historyChanged,
			Trace: trace, Usage: usage,
		},
	})
}

func (a *Agent) cancel(
	events chan Event,
	mode RunMode,
	iteration int,
	history []llm.Message,
	historyChanged bool,
	trace []llm.Message,
	usage llm.Usage,
	err error,
) {
	if err == nil {
		err = context.Canceled
	}
	event := Event{
		Kind: EventCancelled, State: StateCancelled, Mode: mode, Iteration: iteration,
		Err: err, Turn: &TurnResult{
			History: history, HistoryChanged: historyChanged,
			Trace: trace, Usage: usage,
		},
	}
	select {
	case <-events:
	default:
	}
	events <- event
}

func (a *Agent) sendTerminal(events chan<- Event, event Event) {
	events <- event
}

func (a *Agent) definitions(active map[string]bool) []llm.ToolDefinition {
	names := make([]string, 0, len(active))
	for name := range active {
		names = append(names, name)
	}
	sort.Strings(names)

	definitions := make([]llm.ToolDefinition, 0, len(names))
	for _, name := range names {
		registered, err := a.registry.Get(name)
		if err != nil {
			continue
		}
		definitions = append(definitions, llm.ToolDefinition{
			Name: name, Description: registered.Description(), InputSchema: registered.InputSchema(),
		})
	}
	return definitions
}

func (a *Agent) activateSearchResults(active map[string]bool, output string) {
	var searchResult tool.SearchToolsOutput
	if json.Unmarshal([]byte(output), &searchResult) != nil {
		return
	}
	for _, summary := range searchResult.Tools {
		if _, err := a.registry.Get(summary.Name); err == nil {
			active[summary.Name] = true
		}
	}
}

func instructionMessage(kind, content string) llm.Message {
	reminder, err := prompt.BuildReminder(kind, content)
	if err != nil {
		panic(err)
	}
	return llm.Message{Role: llm.RoleInstruction, Content: reminder}
}

func copyActive(active map[string]bool) map[string]bool {
	cloned := make(map[string]bool, len(active))
	for name, enabled := range active {
		cloned[name] = enabled
	}
	return cloned
}

func newActiveTools(before, after map[string]bool) []string {
	var names []string
	for name, enabled := range after {
		if enabled && !before[name] && name != tool.SearchToolsName {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func send(ctx context.Context, events chan<- Event, event Event) bool {
	select {
	case events <- event:
		return true
	case <-ctx.Done():
		return false
	}
}
