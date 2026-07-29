package agent

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mewcode/internal/llm"
	"mewcode/internal/permission"
	"mewcode/internal/tool"
)

type controlledTool struct {
	name    string
	entered chan<- string
	release <-chan struct{}
	active  *atomic.Int32
	max     *atomic.Int32
}

func (t *controlledTool) Name() string        { return t.name }
func (t *controlledTool) Description() string { return t.name }
func (t *controlledTool) InputSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object"}`)
}
func (t *controlledTool) Execute(ctx context.Context, _ json.RawMessage) (tool.Result, error) {
	current := t.active.Add(1)
	defer t.active.Add(-1)
	for {
		maximum := t.max.Load()
		if current <= maximum || t.max.CompareAndSwap(maximum, current) {
			break
		}
	}
	t.entered <- t.name
	select {
	case <-t.release:
		return tool.Result{Output: t.name}, nil
	case <-ctx.Done():
		return tool.Result{}, ctx.Err()
	}
}

func TestReadBatchExecutesConcurrently(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan string, 2)
	var active atomic.Int32
	var maximum atomic.Int32
	registry := tool.NewRegistry()
	for _, name := range []string{"read_file", "grep"} {
		if err := registry.Register(&controlledTool{
			name: name, entered: entered, release: release, active: &active, max: &maximum,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.Register(tool.NewSearchTools(registry)); err != nil {
		t.Fatal(err)
	}
	executor, _ := tool.NewExecutor(registry)
	runner, _ := New(&scriptedProvider{}, registry, executor)
	events := make(chan Event, 20)
	activeTools := map[string]bool{"read_file": true, "grep": true}
	calls := []llm.ToolCall{
		{ID: "read", Name: "read_file", Arguments: json.RawMessage(`{}`)},
		{ID: "grep", Name: "grep", Arguments: json.RawMessage(`{}`)},
	}
	done := make(chan []llm.ToolResult, 1)
	go func() {
		results, _ := runner.executeCalls(
			context.Background(), calls, activeTools, RunOptions{Mode: ModeAct}, 1, events,
		)
		done <- results
	}()

	waitSignal(t, entered)
	waitSignal(t, entered)
	if maximum.Load() != 2 {
		t.Fatalf("read 最大并发数 = %d，期望 2", maximum.Load())
	}
	close(release)
	results := <-done
	if results[0].Output != "read_file" || results[1].Output != "grep" {
		t.Fatalf("结果顺序 = %#v", results)
	}
}

func TestWriteIsBarrierForFollowingReads(t *testing.T) {
	readRelease := make(chan struct{})
	close(readRelease)
	writeRelease := make(chan struct{})
	entered := make(chan string, 3)
	var active atomic.Int32
	var maximum atomic.Int32
	registry := tool.NewRegistry()
	for _, definition := range []struct {
		name    string
		release <-chan struct{}
	}{
		{name: "read_file", release: readRelease},
		{name: "write_file", release: writeRelease},
		{name: "grep", release: readRelease},
	} {
		_ = registry.Register(&controlledTool{
			name: definition.name, entered: entered, release: definition.release,
			active: &active, max: &maximum,
		})
	}
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	runner, _ := New(&scriptedProvider{}, registry, executor)
	events := make(chan Event, 20)
	activeTools := map[string]bool{"read_file": true, "write_file": true, "grep": true}
	calls := []llm.ToolCall{
		{ID: "before", Name: "read_file", Arguments: json.RawMessage(`{}`)},
		{ID: "write", Name: "write_file", Arguments: json.RawMessage(`{}`)},
		{ID: "after", Name: "grep", Arguments: json.RawMessage(`{}`)},
	}

	var eventsWG sync.WaitGroup
	eventsWG.Add(1)
	stopEvents := make(chan struct{})
	go func() {
		defer eventsWG.Done()
		for {
			select {
			case event := <-events:
				if event.Approval != nil {
					event.Approval.Reply <- permission.ApprovalOnce
				}
			case <-stopEvents:
				return
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		runner.executeCalls(
			context.Background(), calls, activeTools, RunOptions{Mode: ModeAct}, 1, events,
		)
		close(done)
	}()

	if got := waitSignal(t, entered); got != "read_file" {
		t.Fatalf("第一个工具 = %s", got)
	}
	if got := waitSignal(t, entered); got != "write_file" {
		t.Fatalf("第二个工具 = %s", got)
	}
	select {
	case got := <-entered:
		t.Fatalf("写工具完成前启动了 %s", got)
	case <-time.After(50 * time.Millisecond):
	}
	if maximum.Load() != 1 {
		t.Fatalf("跨写屏障最大并发数 = %d", maximum.Load())
	}
	close(writeRelease)
	if got := waitSignal(t, entered); got != "grep" {
		t.Fatalf("写后工具 = %s", got)
	}
	<-done
	close(stopEvents)
	eventsWG.Wait()
}

func TestBuildBatchesPreservesWriteBarriers(t *testing.T) {
	calls := []llm.ToolCall{
		{Name: "read_file"}, {Name: "grep"}, {Name: "write_file"},
		{Name: "glob"}, {Name: "read_file"}, {Name: "bash"},
	}
	batches := buildBatches(calls)
	if len(batches) != 4 ||
		len(batches[0].calls) != 2 ||
		batches[1].access != tool.AccessWrite ||
		len(batches[2].calls) != 2 ||
		batches[3].access != tool.AccessWrite {
		t.Fatalf("批次 = %#v", batches)
	}
}

func TestReadBatchCancellationWaitsForWorkers(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan string, 2)
	var active atomic.Int32
	var maximum atomic.Int32
	registry := tool.NewRegistry()
	for _, name := range []string{"read_file", "grep"} {
		_ = registry.Register(&controlledTool{
			name: name, entered: entered, release: release, active: &active, max: &maximum,
		})
	}
	_ = registry.Register(tool.NewSearchTools(registry))
	executor, _ := tool.NewExecutor(registry)
	runner, _ := New(&scriptedProvider{}, registry, executor)
	events := make(chan Event, 20)
	activeTools := map[string]bool{"read_file": true, "grep": true}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan []llm.ToolResult, 1)
	go func() {
		results, _ := runner.executeCalls(ctx, []llm.ToolCall{
			{ID: "read", Name: "read_file", Arguments: json.RawMessage(`{}`)},
			{ID: "grep", Name: "grep", Arguments: json.RawMessage(`{}`)},
		}, activeTools, RunOptions{Mode: ModeAct}, 1, events)
		done <- results
	}()
	waitSignal(t, entered)
	waitSignal(t, entered)
	cancel()

	select {
	case results := <-done:
		if active.Load() != 0 {
			t.Fatalf("取消返回后仍有 %d 个 worker", active.Load())
		}
		for _, result := range results {
			if !result.IsError {
				t.Fatalf("取消结果 = %#v", results)
			}
		}
	case <-time.After(time.Second):
		t.Fatal("取消后 read batch 未结束")
	}
}

func waitSignal(t *testing.T, values <-chan string) string {
	t.Helper()
	select {
	case value := <-values:
		return value
	case <-time.After(time.Second):
		t.Fatal("等待工具启动超时")
		return ""
	}
}
