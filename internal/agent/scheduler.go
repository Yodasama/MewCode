package agent

import (
	"context"

	"mewcode/internal/llm"
	"mewcode/internal/tool"
)

type indexedCall struct {
	index int
	call  llm.ToolCall
}

type toolBatch struct {
	access tool.AccessMode
	calls  []indexedCall
}

type indexedResult struct {
	index  int
	result llm.ToolResult
}

func buildBatches(calls []llm.ToolCall) []toolBatch {
	var batches []toolBatch
	for index, call := range calls {
		access := tool.AccessModeFor(call.Name)
		if access == tool.AccessRead && len(batches) > 0 &&
			batches[len(batches)-1].access == tool.AccessRead {
			batches[len(batches)-1].calls = append(
				batches[len(batches)-1].calls,
				indexedCall{index: index, call: call},
			)
			continue
		}
		batches = append(batches, toolBatch{
			access: access,
			calls:  []indexedCall{{index: index, call: call}},
		})
	}
	return batches
}

func (a *Agent) executeCalls(
	ctx context.Context,
	calls []llm.ToolCall,
	active map[string]bool,
	options RunOptions,
	iteration int,
	events chan<- Event,
) ([]llm.ToolResult, bool) {
	results := make([]llm.ToolResult, len(calls))
	set := make([]bool, len(calls))

	for _, batch := range buildBatches(calls) {
		if ctx.Err() != nil {
			break
		}
		if batch.access == tool.AccessRead {
			a.executeReadBatch(ctx, batch, active, options, iteration, events, results, set)
		} else {
			a.executeWrite(ctx, batch.calls[0], active, options, iteration, events, results, set)
		}
	}

	cancelled := ctx.Err() != nil
	if cancelled {
		for index, call := range calls {
			if set[index] {
				continue
			}
			results[index] = cancelledResult(call)
			set[index] = true
		}
	}
	return results, cancelled
}

func (a *Agent) executeReadBatch(
	ctx context.Context,
	batch toolBatch,
	active map[string]bool,
	options RunOptions,
	iteration int,
	events chan<- Event,
	results []llm.ToolResult,
	set []bool,
) {
	workerResults := make(chan indexedResult, len(batch.calls))
	started := 0

	for _, indexed := range batch.calls {
		if ctx.Err() != nil {
			break
		}
		if result, blocked := a.preflight(ctx, indexed, active, options, iteration); blocked {
			results[indexed.index] = result
			set[indexed.index] = true
			a.emitToolResult(ctx, events, options.Mode, iteration, indexed, result)
			continue
		}

		callCopy := indexed.call
		if !send(ctx, events, Event{
			Kind: EventToolCallStarted, State: StateExecutingReads, Mode: options.Mode,
			Iteration: iteration, CallIndex: indexed.index, Call: &callCopy,
			Text: string(indexed.call.Arguments),
		}) {
			break
		}
		started++
		go func(execution indexedCall) {
			result := a.executeOne(ctx, execution.call)
			workerResults <- indexedResult{index: execution.index, result: result}
		}(indexed)
	}

	for count := 0; count < started; count++ {
		completed := <-workerResults
		results[completed.index] = completed.result
		set[completed.index] = true
		execution := ToolExecution{
			Mode: options.Mode, Iteration: iteration, CallIndex: completed.index,
			Call: callsAt(batch, completed.index),
		}
		if options.Hooks.AfterTool != nil {
			options.Hooks.AfterTool(ctx, execution, completed.result)
		}
		indexed := indexedCall{index: completed.index, call: execution.Call}
		a.emitToolResult(ctx, events, options.Mode, iteration, indexed, completed.result)
		if execution.Call.Name == tool.SearchToolsName && !completed.result.IsError {
			a.activateSearchResults(active, completed.result.Output)
		}
	}
}

func callsAt(batch toolBatch, index int) llm.ToolCall {
	for _, indexed := range batch.calls {
		if indexed.index == index {
			return indexed.call
		}
	}
	return llm.ToolCall{}
}

func (a *Agent) executeWrite(
	ctx context.Context,
	indexed indexedCall,
	active map[string]bool,
	options RunOptions,
	iteration int,
	events chan<- Event,
	results []llm.ToolResult,
	set []bool,
) {
	if result, blocked := a.preflight(ctx, indexed, active, options, iteration); blocked {
		results[indexed.index] = result
		set[indexed.index] = true
		a.emitToolResult(ctx, events, options.Mode, iteration, indexed, result)
		return
	}

	approval := &ApprovalRequest{
		Call: indexed.call, Summary: string(indexed.call.Arguments), Reply: make(chan bool, 1),
	}
	callCopy := indexed.call
	if !send(ctx, events, Event{
		Kind: EventApprovalRequired, State: StateWaitingApproval, Mode: options.Mode,
		Iteration: iteration, CallIndex: indexed.index, Call: &callCopy, Approval: approval,
	}) {
		return
	}
	select {
	case allowed := <-approval.Reply:
		if !allowed {
			result := llm.ToolResult{
				ToolCallID: indexed.call.ID, Name: indexed.call.Name,
				Output: "用户拒绝执行此工具", IsError: true,
			}
			results[indexed.index] = result
			set[indexed.index] = true
			a.emitToolResult(ctx, events, options.Mode, iteration, indexed, result)
			return
		}
	case <-ctx.Done():
		return
	}

	if !send(ctx, events, Event{
		Kind: EventToolCallStarted, State: StateExecutingWrites, Mode: options.Mode,
		Iteration: iteration, CallIndex: indexed.index, Call: &callCopy,
		Text: string(indexed.call.Arguments),
	}) {
		return
	}
	result := a.executeOne(ctx, indexed.call)
	results[indexed.index] = result
	set[indexed.index] = true
	if options.Hooks.AfterTool != nil {
		options.Hooks.AfterTool(ctx, ToolExecution{
			Mode: options.Mode, Iteration: iteration, CallIndex: indexed.index, Call: indexed.call,
		}, result)
	}
	a.emitToolResult(ctx, events, options.Mode, iteration, indexed, result)
}

func (a *Agent) preflight(
	ctx context.Context,
	indexed indexedCall,
	active map[string]bool,
	options RunOptions,
	iteration int,
) (llm.ToolResult, bool) {
	call := indexed.call
	if !active[call.Name] {
		return llm.ToolResult{
			ToolCallID: call.ID, Name: call.Name,
			Output: "工具尚未激活，请先调用 search_tools 搜索该工具", IsError: true,
		}, true
	}
	if options.Mode == ModePlanOnly && tool.AccessModeFor(call.Name) == tool.AccessWrite {
		return llm.ToolResult{
			ToolCallID: call.ID, Name: call.Name,
			Output:  "当前处于 plan-only，未执行写工具；请切换 /act 后重新请求执行",
			IsError: true,
		}, true
	}
	if options.Hooks.BeforeTool != nil {
		err := options.Hooks.BeforeTool(ctx, ToolExecution{
			Mode: options.Mode, Iteration: iteration, CallIndex: indexed.index, Call: call,
		})
		if err != nil {
			return llm.ToolResult{
				ToolCallID: call.ID, Name: call.Name, Output: err.Error(), IsError: true,
			}, true
		}
	}
	return llm.ToolResult{}, false
}

func (a *Agent) executeOne(ctx context.Context, call llm.ToolCall) llm.ToolResult {
	result, err := a.executor.Execute(ctx, call.Name, call.Arguments, tool.ExecuteOptions{})
	if err != nil {
		return llm.ToolResult{
			ToolCallID: call.ID, Name: call.Name, Output: err.Error(), IsError: true,
		}
	}
	return llm.ToolResult{
		ToolCallID: call.ID, Name: call.Name, Output: result.Output,
	}
}

func (a *Agent) emitToolResult(
	ctx context.Context,
	events chan<- Event,
	mode RunMode,
	iteration int,
	indexed indexedCall,
	result llm.ToolResult,
) {
	callCopy := indexed.call
	resultCopy := result
	send(ctx, events, Event{
		Kind: EventToolResult, State: StateDeciding, Mode: mode,
		Iteration: iteration, CallIndex: indexed.index,
		Call: &callCopy, ToolResult: &resultCopy, Text: result.Output,
	})
}

func cancelledResult(call llm.ToolCall) llm.ToolResult {
	return llm.ToolResult{
		ToolCallID: call.ID, Name: call.Name,
		Output: "工具调用已取消", IsError: true,
	}
}
