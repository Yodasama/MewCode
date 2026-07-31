package agent

import (
	"context"
	"errors"
	"fmt"

	"mewcode/internal/compact"
	"mewcode/internal/llm"
	"mewcode/internal/prompt"
)

type CompactionResult struct {
	Messages     []llm.Message
	Before       int
	After        int
	BeforeTokens int64
	AfterTokens  int64
	Spilled      compact.SpillStats
	Usage        llm.Usage
}

// Compact 手动压缩当前已完成的对话历史。
func (a *Agent) Compact(ctx context.Context, history []llm.Message) (CompactionResult, error) {
	result, err := a.compactor.Compact(ctx, history, true)
	if err != nil {
		return CompactionResult{}, err
	}
	return CompactionResult{
		Messages: result.Messages,
		Before:   result.Before,
		After:    result.After,
		BeforeTokens: compact.EstimateTokens(
			prompt.SystemPrompt,
			history,
			nil,
		),
		AfterTokens: compact.EstimateTokens(
			prompt.SystemPrompt,
			result.Messages,
			nil,
		),
		Spilled: result.Spilled,
		Usage:   result.Usage,
	}, nil
}

func (a *Agent) prepareContext(
	ctx context.Context,
	history []llm.Message,
	trace []llm.Message,
	historyChanged bool,
	totalUsage llm.Usage,
	dynamic []llm.Message,
	definitions []llm.ToolDefinition,
	options RunOptions,
	iteration int,
	events chan<- Event,
) ([]llm.Message, []llm.Message, bool, llm.Usage, error) {
	preparedHistory, historySpill, err := a.compactor.Prevent(history)
	if err != nil {
		return history, trace, historyChanged, totalUsage, err
	}
	preparedTrace, traceSpill, err := a.compactor.Prevent(trace)
	if err != nil {
		return history, trace, historyChanged, totalUsage, err
	}
	history = preparedHistory
	trace = preparedTrace
	if historySpill.Files > 0 {
		historyChanged = true
	}
	spilledFiles := historySpill.Files + traceSpill.Files
	spilledBytes := historySpill.Bytes + traceSpill.Bytes
	if spilledFiles > 0 {
		if !send(ctx, events, Event{
			Kind: EventCompaction, State: StateDeciding, Mode: options.Mode,
			Iteration: iteration,
			Text: fmt.Sprintf(
				"已将 %d 个工具结果存盘，共 %d bytes",
				spilledFiles,
				spilledBytes,
			),
		}) {
			return history, trace, historyChanged, totalUsage, ctx.Err()
		}
	}

	estimatedMessages := make([]llm.Message, 0, len(dynamic)+len(history)+len(trace))
	estimatedMessages = append(estimatedMessages, dynamic...)
	estimatedMessages = append(estimatedMessages, history...)
	estimatedMessages = append(estimatedMessages, trace...)
	estimatedTokens := compact.EstimateTokens(
		prompt.SystemPrompt,
		estimatedMessages,
		definitions,
	)
	if len(history) == 0 || compact.IsFreshSummary(history) ||
		!a.compactor.ShouldCompact(estimatedTokens) {
		return history, trace, historyChanged, totalUsage, nil
	}
	if !send(ctx, events, Event{
		Kind: EventCompaction, State: StateCallingModel, Mode: options.Mode,
		Iteration: iteration,
		Text:      fmt.Sprintf("正在自动压缩对话上下文（预估 %d tokens）", estimatedTokens),
	}) {
		return history, trace, historyChanged, totalUsage, ctx.Err()
	}
	result, err := a.compactor.Compact(ctx, history, false)
	if err != nil {
		if ctx.Err() != nil {
			return history, trace, historyChanged, totalUsage, ctx.Err()
		}
		var summaryErr *compact.SummaryError
		if errors.As(err, &summaryErr) {
			status := fmt.Sprintf(
				"自动压缩失败（%d/%d）：%v",
				summaryErr.Failures,
				compact.MaxFailures,
				summaryErr.Err,
			)
			if summaryErr.Disabled {
				status += "；本会话自动压缩已熔断"
			}
			if !send(ctx, events, Event{
				Kind: EventCompaction, State: StateDeciding, Mode: options.Mode,
				Iteration: iteration, Text: status,
			}) {
				return history, trace, historyChanged, totalUsage, ctx.Err()
			}
			return history, trace, historyChanged, totalUsage, nil
		}
		return history, trace, historyChanged, totalUsage, err
	}
	history = result.Messages
	historyChanged = true
	totalUsage = totalUsage.Add(result.Usage)
	compactedMessages := make(
		[]llm.Message,
		0,
		len(dynamic)+len(history)+len(trace),
	)
	compactedMessages = append(compactedMessages, dynamic...)
	compactedMessages = append(compactedMessages, history...)
	compactedMessages = append(compactedMessages, trace...)
	afterEstimatedTokens := compact.EstimateTokens(
		prompt.SystemPrompt,
		compactedMessages,
		definitions,
	)
	if !send(ctx, events, Event{
		Kind: EventCompaction, State: StateDeciding, Mode: options.Mode,
		Iteration: iteration,
		Text: fmt.Sprintf(
			"对话上下文已自动压缩：%d → %d 条消息",
			result.Before,
			result.After,
		),
		Compaction: &CompactionStats{
			BeforeTokens: estimatedTokens,
			AfterTokens:  afterEstimatedTokens,
		},
	}) {
		return history, trace, historyChanged, totalUsage, ctx.Err()
	}
	return history, trace, historyChanged, totalUsage, nil
}
