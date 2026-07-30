package tool

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"
)

type fakeTool struct {
	name    string
	execute func(context.Context, json.RawMessage) (Result, error)
}

type timeoutFakeTool struct {
	*fakeTool
	timeout time.Duration
}

func (t *timeoutFakeTool) Timeout() time.Duration { return t.timeout }

func (t *fakeTool) Name() string                 { return t.name }
func (t *fakeTool) Description() string          { return "test" }
func (t *fakeTool) InputSchema() json.RawMessage { return schema(`{"type":"object"}`) }
func (t *fakeTool) Execute(ctx context.Context, input json.RawMessage) (Result, error) {
	if t.execute != nil {
		return t.execute(ctx, input)
	}
	return Result{Output: t.name}, nil
}

func TestDecodeInputRejectsUnknownAndTrailingValues(t *testing.T) {
	var input struct {
		Name string `json:"name"`
	}
	err := decodeInput("test", json.RawMessage(`{"name":"ok","extra":true}`), &input)
	assertErrorKind(t, err, ErrInvalidInput)

	err = decodeInput("test", json.RawMessage(`{"name":"ok"} {}`), &input)
	assertErrorKind(t, err, ErrInvalidInput)
}

func TestToolErrorUnwrap(t *testing.T) {
	cause := errors.New("cause")
	err := newToolError("test", ErrExecutionFailed, "失败", cause)
	if !errors.Is(err, cause) {
		t.Fatal("ToolError 应支持 errors.Is")
	}
	if got := err.Error(); got != "test: execution_failed: 失败" {
		t.Fatalf("错误文本 = %q", got)
	}
}

func TestRegistry(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(&fakeTool{name: "z"}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(&fakeTool{name: "a"}); err != nil {
		t.Fatal(err)
	}
	assertErrorKind(t, registry.Register(&fakeTool{name: "a"}), ErrInvalidInput)
	_, err := registry.Get("missing")
	assertErrorKind(t, err, ErrNotFound)

	got := []string{registry.List()[0].Name(), registry.List()[1].Name()}
	if !reflect.DeepEqual(got, []string{"a", "z"}) {
		t.Fatalf("List() = %v", got)
	}

	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			_, _ = registry.Get("a")
			_ = registry.List()
			_ = registry.Register(&fakeTool{name: "concurrent-" + string(rune('a'+index))})
		}(i)
	}
	group.Wait()
}

func TestExecutor(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		executor := executorWithTool(t, &fakeTool{name: "ok"})
		result, err := executor.Execute(context.Background(), "ok", nil, ExecuteOptions{})
		if err != nil || result.Output != "ok" {
			t.Fatalf("result=%q err=%v", result.Output, err)
		}
	})

	t.Run("unknown", func(t *testing.T) {
		executor, err := NewExecutor(NewRegistry())
		if err != nil {
			t.Fatal(err)
		}
		_, err = executor.Execute(context.Background(), "missing", nil, ExecuteOptions{})
		assertErrorKind(t, err, ErrNotFound)
	})

	t.Run("invalid timeout", func(t *testing.T) {
		executor := executorWithTool(t, &fakeTool{name: "ok"})
		zero := time.Duration(0)
		_, err := executor.Execute(
			context.Background(),
			"ok",
			nil,
			ExecuteOptions{Timeout: &zero},
		)
		assertErrorKind(t, err, ErrInvalidInput)
	})

	t.Run("timeout", func(t *testing.T) {
		executor := executorWithTool(t, &fakeTool{
			name: "wait",
			execute: func(ctx context.Context, _ json.RawMessage) (Result, error) {
				<-ctx.Done()
				return Result{Output: "partial"}, ctx.Err()
			},
		})
		timeout := 20 * time.Millisecond
		result, err := executor.Execute(
			context.Background(),
			"wait",
			nil,
			ExecuteOptions{Timeout: &timeout},
		)
		assertErrorKind(t, err, ErrTimeout)
		if result.Output != "partial" {
			t.Fatalf("部分结果丢失：%q", result.Output)
		}
	})

	t.Run("tool default timeout", func(t *testing.T) {
		executor := executorWithTool(t, &timeoutFakeTool{
			fakeTool: &fakeTool{
				name: "configured-wait",
				execute: func(ctx context.Context, _ json.RawMessage) (Result, error) {
					<-ctx.Done()
					return Result{}, ctx.Err()
				},
			},
			timeout: 15 * time.Millisecond,
		})
		_, err := executor.Execute(
			context.Background(), "configured-wait", nil, ExecuteOptions{},
		)
		assertErrorKind(t, err, ErrTimeout)
	})

	t.Run("parent cancellation", func(t *testing.T) {
		called := false
		executor := executorWithTool(t, &fakeTool{
			name: "cancel",
			execute: func(context.Context, json.RawMessage) (Result, error) {
				called = true
				return Result{}, nil
			},
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := executor.Execute(ctx, "cancel", nil, ExecuteOptions{})
		assertErrorKind(t, err, ErrExecutionFailed)
		if called {
			t.Fatal("父 context 已取消时不应调用工具")
		}
	})

	t.Run("panic recovery", func(t *testing.T) {
		executor := executorWithTool(t, &fakeTool{
			name: "panic",
			execute: func(context.Context, json.RawMessage) (Result, error) {
				panic("boom")
			},
		})
		_, err := executor.Execute(context.Background(), "panic", nil, ExecuteOptions{})
		assertErrorKind(t, err, ErrExecutionFailed)
	})

	t.Run("ordinary error keeps result", func(t *testing.T) {
		executor := executorWithTool(t, &fakeTool{
			name: "failure",
			execute: func(context.Context, json.RawMessage) (Result, error) {
				return Result{Output: "partial"}, errors.New("failed")
			},
		})
		result, err := executor.Execute(context.Background(), "failure", nil, ExecuteOptions{})
		assertErrorKind(t, err, ErrExecutionFailed)
		if result.Output != "partial" {
			t.Fatalf("部分结果 = %q", result.Output)
		}
	})
}

func TestWorkspaceBoundariesAndAtomicWrite(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	workspace, err := NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "outside.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := workspace.ResolveExisting("test", "inside.txt"); err != nil {
		t.Fatal(err)
	}
	_, err = workspace.ResolveExisting("test", "../outside.txt")
	assertErrorKind(t, err, ErrPathDenied)
	_, err = workspace.ResolveExisting("test", filepath.Join(outside, "outside.txt"))
	assertErrorKind(t, err, ErrPathDenied)
	similar := root + "-outside"
	if err := os.Mkdir(similar, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(similar) })
	if err := os.WriteFile(filepath.Join(similar, "outside.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = workspace.ResolveExisting("test", filepath.Join("..", filepath.Base(similar), "outside.txt"))
	assertErrorKind(t, err, ErrPathDenied)

	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(outside, "outside.txt"), filepath.Join(root, "escape")); err != nil {
			t.Fatal(err)
		}
		_, err = workspace.ResolveExisting("test", "escape")
		assertErrorKind(t, err, ErrPathDenied)

		if err := os.Symlink(outside, filepath.Join(root, "escape-dir")); err != nil {
			t.Fatal(err)
		}
		_, err = workspace.ResolveForWrite("test", "escape-dir/new.txt")
		assertErrorKind(t, err, ErrPathDenied)
	}

	if err := workspace.AtomicWrite(
		context.Background(),
		"test",
		"inside.txt",
		[]byte("new"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(root, "inside.txt"))
	if err != nil || string(content) != "new" {
		t.Fatalf("content=%q err=%v", content, err)
	}
	info, err := os.Stat(filepath.Join(root, "inside.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("权限 = %o", info.Mode().Perm())
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := workspace.AtomicWrite(cancelled, "test", "inside.txt", []byte("bad"), 0o600); err == nil {
		t.Fatal("已取消的原子写入应失败")
	}
	content, err = os.ReadFile(filepath.Join(root, "inside.txt"))
	if err != nil || string(content) != "new" {
		t.Fatalf("失败写入改变了文件：%q err=%v", content, err)
	}
	temps, err := filepath.Glob(filepath.Join(root, ".mewcode-*"))
	if err != nil || len(temps) != 0 {
		t.Fatalf("临时文件 = %v, err=%v", temps, err)
	}
}

func executorWithTool(t *testing.T, tool Tool) *Executor {
	t.Helper()
	registry := NewRegistry()
	if err := registry.Register(tool); err != nil {
		t.Fatal(err)
	}
	executor, err := NewExecutor(registry)
	if err != nil {
		t.Fatal(err)
	}
	return executor
}

func assertErrorKind(t *testing.T, err error, want ErrorKind) {
	t.Helper()
	var toolErr *ToolError
	if !errors.As(err, &toolErr) {
		t.Fatalf("错误类型 = %T，期望 *ToolError：%v", err, err)
	}
	if toolErr.Kind != want {
		t.Fatalf("错误类别 = %q，期望 %q：%v", toolErr.Kind, want, err)
	}
}
