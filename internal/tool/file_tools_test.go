package tool

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestToolDescriptionsReinforceCriticalRules(t *testing.T) {
	t.Parallel()
	workspace, err := NewWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry := NewRegistry()
	for _, tool := range []Tool{
		NewEditFile(workspace),
		NewWriteFile(workspace),
		NewBash(workspace),
	} {
		if err := registry.Register(tool); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.Register(NewSearchTools(registry)); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		want string
	}{
		{name: "edit_file", want: "必须先用 read_file"},
		{name: "write_file", want: "已有文件必须先用 read_file"},
		{name: "bash", want: "专用工具时不要用 shell 代替"},
		{name: "search_tools", want: "优先使用专用工具"},
	} {
		registered, err := registry.Get(test.name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(registered.Description(), test.want) {
			t.Fatalf("%s 描述未包含 %q: %s", test.name, test.want, registered.Description())
		}
	}
}

func TestReadFile(t *testing.T) {
	root, workspace := testWorkspace(t)
	if err := os.WriteFile(
		filepath.Join(root, "text.txt"),
		[]byte("第一行\nsecond\nthird"),
		0o644,
	); err != nil {
		t.Fatal(err)
	}
	result, err := NewReadFile(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"path": "text.txt", "offset": 2, "limit": 1}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, "2: second") || !strings.Contains(result.Output, truncatedMarker) {
		t.Fatalf("输出 = %q", result.Output)
	}
	if err := os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewReadFile(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"path": "empty.txt"}),
	); err != nil {
		t.Fatalf("空文件读取失败：%v", err)
	}

	if err := os.WriteFile(filepath.Join(root, "binary"), []byte{'a', 0, 'b'}, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = NewReadFile(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"path": "binary"}),
	)
	assertErrorKind(t, err, ErrInvalidInput)

	writeTestFile(t, root, "large.txt", strings.Repeat("x", maxReadOutput+100))
	result, err = NewReadFile(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"path": "large.txt"}),
	)
	if err != nil || !strings.Contains(result.Output, truncatedMarker) {
		t.Fatalf("大文件 result=%q err=%v", result.Output, err)
	}
}

func TestGlob(t *testing.T) {
	root, workspace := testWorkspace(t)
	writeTestFile(t, root, "a.go", "package a")
	writeTestFile(t, root, "sub/b.go", "package b")
	writeTestFile(t, root, "sub/c.txt", "text")

	result, err := NewGlob(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"pattern": "**/*.go"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "a.go\nsub/b.go\n" {
		t.Fatalf("输出 = %q", result.Output)
	}
	outside := t.TempDir()
	writeTestFile(t, outside, "outside.go", "package outside")
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	result, err = NewGlob(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"pattern": "**/*.go"}),
	)
	if err != nil || strings.Contains(result.Output, "outside.go") {
		t.Fatalf("Glob 跟随了目录符号链接：%q err=%v", result.Output, err)
	}

	limit := 1
	result, err = NewGlob(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"pattern": "**/*", "limit": limit}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, truncatedMarker) {
		t.Fatalf("缺少截断标记：%q", result.Output)
	}

	_, err = NewGlob(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"pattern": "[bad"}),
	)
	assertErrorKind(t, err, ErrInvalidInput)
}

func TestGrep(t *testing.T) {
	root, workspace := testWorkspace(t)
	writeTestFile(t, root, "a.go", "Tool\nother\n")
	writeTestFile(t, root, "sub/b.go", "tool\n")
	writeTestFile(t, root, "sub/c.txt", "Tool\n")
	if err := os.WriteFile(filepath.Join(root, "binary.go"), []byte{'T', 0, 'l'}, 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := NewGrep(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{
			"pattern":     "tool",
			"glob":        "**/*.go",
			"ignore_case": true,
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "a.go:1:Tool\nsub/b.go:1:tool\n" {
		t.Fatalf("输出 = %q", result.Output)
	}

	result, err = NewGrep(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"pattern": "missing"}),
	)
	if err != nil || result.Output != "" {
		t.Fatalf("无匹配 result=%q err=%v", result.Output, err)
	}
	_, err = NewGrep(workspace).Execute(
		context.Background(),
		rawJSON(t, map[string]any{"pattern": "[bad"}),
	)
	assertErrorKind(t, err, ErrInvalidInput)
}

func TestWriteAndEditFile(t *testing.T) {
	root, workspace := testWorkspace(t)
	writer := NewWriteFile(workspace)
	content := "alpha\nbeta\n"
	if _, err := writer.Execute(
		context.Background(),
		rawJSON(t, map[string]any{"path": "nested/file.txt", "content": content}),
	); err != nil {
		t.Fatal(err)
	}
	empty := ""
	if _, err := writer.Execute(
		context.Background(),
		rawJSON(t, map[string]any{"path": "empty.txt", "content": empty}),
	); err != nil {
		t.Fatalf("写入空文件失败：%v", err)
	}
	emptyInfo, err := os.Stat(filepath.Join(root, "empty.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if emptyInfo.Size() != 0 || emptyInfo.Mode().Perm() != 0o644 {
		t.Fatalf("空文件 size=%d mode=%o", emptyInfo.Size(), emptyInfo.Mode().Perm())
	}

	path := filepath.Join(root, "nested", "file.txt")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	editor := NewEditFile(workspace)
	_, err = editor.Execute(
		context.Background(),
		rawJSON(t, map[string]any{
			"path": "nested/file.txt",
			"edits": []map[string]any{
				{"old_text": "alpha", "new_text": "gamma"},
				{"old_text": "beta", "new_text": "delta"},
			},
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "gamma\ndelta\n" {
		t.Fatalf("content=%q err=%v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%v err=%v", info.Mode(), err)
	}

	before := string(got)
	_, err = editor.Execute(
		context.Background(),
		rawJSON(t, map[string]any{
			"path": "nested/file.txt",
			"edits": []map[string]any{
				{"old_text": "gamma", "new_text": "changed"},
				{"old_text": "missing", "new_text": "never"},
			},
		}),
	)
	assertErrorKind(t, err, ErrInvalidInput)
	after, err := os.ReadFile(path)
	if err != nil || string(after) != before {
		t.Fatalf("失败编辑改变了文件：%q err=%v", after, err)
	}

	writeTestFile(t, root, "duplicate.txt", "same same")
	_, err = editor.Execute(
		context.Background(),
		rawJSON(t, map[string]any{
			"path":  "duplicate.txt",
			"edits": []map[string]any{{"old_text": "same", "new_text": "x"}},
		}),
	)
	assertErrorKind(t, err, ErrInvalidInput)

	_, err = editor.Execute(
		context.Background(),
		rawJSON(t, map[string]any{
			"path":  "duplicate.txt",
			"edits": []map[string]any{{"old_text": "same same"}},
		}),
	)
	assertErrorKind(t, err, ErrInvalidInput)

	writeTestFile(t, root, "empty-replacement.txt", "remove me")
	_, err = editor.Execute(
		context.Background(),
		rawJSON(t, map[string]any{
			"path": "empty-replacement.txt",
			"edits": []map[string]any{
				{"old_text": "remove me", "new_text": ""},
			},
		}),
	)
	if err != nil {
		t.Fatalf("替换为空失败：%v", err)
	}

	writeTestFile(t, root, "sequential.txt", "first")
	_, err = editor.Execute(
		context.Background(),
		rawJSON(t, map[string]any{
			"path": "sequential.txt",
			"edits": []map[string]any{
				{"old_text": "first", "new_text": "second"},
				{"old_text": "second", "new_text": "third"},
			},
		}),
	)
	if err != nil {
		t.Fatalf("顺序编辑失败：%v", err)
	}
	sequential, err := os.ReadFile(filepath.Join(root, "sequential.txt"))
	if err != nil || string(sequential) != "third" {
		t.Fatalf("顺序编辑结果=%q err=%v", sequential, err)
	}
}

func TestBash(t *testing.T) {
	_, workspace := testWorkspace(t)
	bash := NewBash(workspace)
	result, err := bash.Execute(
		context.Background(),
		rawJSON(t, map[string]any{"command": "printf out; printf err >&2; exit 3"}),
	)
	assertErrorKind(t, err, ErrExecutionFailed)
	for _, want := range []string{"stdout:\nout", "stderr:\nerr", "exit_code: 3"} {
		if !strings.Contains(result.Output, want) {
			t.Fatalf("输出 %q 缺少 %q", result.Output, want)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = bash.Execute(ctx, rawJSON(t, map[string]any{"command": "sleep 10"}))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("超时错误 = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("Bash 超时后未及时终止")
	}

	result, err = bash.Execute(
		context.Background(),
		rawJSON(t, map[string]any{"command": "yes x | head -c 1100000"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, truncatedMarker) {
		t.Fatal("Bash 大输出缺少截断标记")
	}
	result, err = bash.Execute(
		context.Background(),
		rawJSON(t, map[string]any{"command": "yes e | head -c 1100000 >&2"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(result.Output, truncatedMarker) != 1 {
		t.Fatalf("stderr 截断结果 = %q", result.Output[len(result.Output)-100:])
	}
	result, err = bash.Execute(
		context.Background(),
		rawJSON(t, map[string]any{"command": "pwd"}),
	)
	if err != nil || !strings.Contains(result.Output, workspace.Root()) {
		t.Fatalf("Bash cwd 输出=%q err=%v", result.Output, err)
	}
	_, err = bash.Execute(context.Background(), rawJSON(t, map[string]any{"command": ""}))
	assertErrorKind(t, err, ErrInvalidInput)
	_, err = bash.Execute(
		context.Background(),
		rawJSON(t, map[string]any{"command": "true", "unknown": true}),
	)
	assertErrorKind(t, err, ErrInvalidInput)
}

func TestBashTimeoutKillsProcessGroup(t *testing.T) {
	root, workspace := testWorkspace(t)
	registry := NewRegistry()
	if err := registry.Register(NewBash(workspace)); err != nil {
		t.Fatal(err)
	}
	executor, err := NewExecutor(registry)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.Second
	_, err = executor.Execute(
		context.Background(),
		"bash",
		rawJSON(t, map[string]any{
			"command": "sleep 30 & echo $! > child.pid; wait",
		}),
		ExecuteOptions{Timeout: &timeout},
	)
	assertErrorKind(t, err, ErrTimeout)

	pidBytes, err := os.ReadFile(filepath.Join(root, "child.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Bash 子进程 %d 仍存在：%v", pid, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestToolIntegration(t *testing.T) {
	root, workspace := testWorkspace(t)
	registry := NewRegistry()
	if err := RegisterBuiltins(registry, workspace); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(registry.List()))
	for _, registered := range registry.List() {
		names = append(names, registered.Name())
	}
	if strings.Join(names, ",") != "bash,edit_file,glob,grep,read_file,write_file" {
		t.Fatalf("工具列表 = %v", names)
	}
	for _, registered := range registry.List() {
		var value any
		if err := json.Unmarshal(registered.InputSchema(), &value); err != nil {
			t.Fatalf("%s schema 非法：%v", registered.Name(), err)
		}
	}
	executor, err := NewExecutor(registry)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(name string, value any) Result {
		t.Helper()
		result, err := executor.Execute(
			context.Background(),
			name,
			rawJSON(t, value),
			ExecuteOptions{},
		)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return result
	}

	execute("write_file", map[string]any{"path": "sample.txt", "content": "old one\nold two\n"})
	execute("edit_file", map[string]any{
		"path": "sample.txt",
		"edits": []map[string]any{
			{"old_text": "old one", "new_text": "new one"},
			{"old_text": "old two", "new_text": "new two"},
		},
	})
	if output := execute("read_file", map[string]any{"path": "sample.txt"}).Output; !strings.Contains(output, "new one") {
		t.Fatalf("read_file 输出 = %q", output)
	}
	if output := execute("glob", map[string]any{"pattern": "**/*.txt"}).Output; output != "sample.txt\n" {
		t.Fatalf("glob 输出 = %q", output)
	}
	if output := execute("grep", map[string]any{"pattern": "new two"}).Output; !strings.Contains(output, "sample.txt:2:new two") {
		t.Fatalf("grep 输出 = %q", output)
	}
	if output := execute("bash", map[string]any{"command": "test -f sample.txt"}).Output; !strings.Contains(output, "exit_code: 0") {
		t.Fatalf("bash 输出 = %q", output)
	}
	content, err := os.ReadFile(filepath.Join(root, "sample.txt"))
	if err != nil || !strings.Contains(string(content), "new two") {
		t.Fatalf("最终内容=%q err=%v", content, err)
	}
}

func testWorkspace(t *testing.T) (string, *Workspace) {
	t.Helper()
	root := t.TempDir()
	workspace, err := NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, workspace
}

func writeTestFile(t *testing.T, root, relative, content string) {
	t.Helper()
	path := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func rawJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
