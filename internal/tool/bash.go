package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"syscall"
)

const maxBashOutput = 1 << 20

type Bash struct {
	workspace *Workspace
}

type bashInput struct {
	Command string `json:"command"`
}

func NewBash(workspace *Workspace) *Bash {
	return &Bash{workspace: workspace}
}

func (t *Bash) Name() string {
	return "bash"
}

func (t *Bash) Description() string {
	return "在工作目录中使用 bash 执行命令并返回输出和退出码；存在 read_file、glob、grep、write_file 或 edit_file 等专用工具时不要用 shell 代替"
}

func (t *Bash) InputSchema() json.RawMessage {
	return schema(`{
		"type":"object",
		"properties":{"command":{"type":"string"}},
		"required":["command"],
		"additionalProperties":false
	}`)
}

func (t *Bash) Execute(ctx context.Context, input json.RawMessage) (Result, error) {
	var args bashInput
	if err := decodeInput(t.Name(), input, &args); err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(args.Command) == "" {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "command 不能为空", nil)
	}

	command := exec.Command("bash", "-lc", args.Command)
	command.Dir = t.workspace.Root()
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout := &limitedBuffer{limit: maxBashOutput}
	stderr := &limitedBuffer{limit: maxBashOutput}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return Result{}, newToolError(t.Name(), ErrExecutionFailed, "无法启动 bash", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- command.Wait()
	}()

	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		waitErr = <-done
		result := formatBashResult(stdout, stderr, command.ProcessState.ExitCode())
		return result, ctx.Err()
	}

	exitCode := command.ProcessState.ExitCode()
	result := formatBashResult(stdout, stderr, exitCode)
	if waitErr != nil {
		return result, newToolError(
			t.Name(),
			ErrExecutionFailed,
			fmt.Sprintf("命令退出码为 %d", exitCode),
			waitErr,
		)
	}
	return result, nil
}

type limitedBuffer struct {
	mu        sync.Mutex
	data      bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	original := len(data)
	remaining := b.limit - b.data.Len()
	if remaining <= 0 {
		b.truncated = true
		return original, nil
	}
	if len(data) > remaining {
		b.data.Write(data[:remaining])
		b.truncated = true
		return original, nil
	}
	b.data.Write(data)
	return original, nil
}

func (b *limitedBuffer) snapshot() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.data.String(), b.truncated
}

func formatBashResult(stdout, stderr *limitedBuffer, exitCode int) Result {
	stdoutText, stdoutTruncated := stdout.snapshot()
	stderrText, stderrTruncated := stderr.snapshot()
	var output strings.Builder
	output.WriteString("stdout:\n")
	output.WriteString(stdoutText)
	if stdoutText != "" && !strings.HasSuffix(stdoutText, "\n") {
		output.WriteByte('\n')
	}
	if stdoutTruncated {
		output.WriteString(truncatedMarker)
		output.WriteByte('\n')
	}
	output.WriteString("stderr:\n")
	output.WriteString(stderrText)
	if stderrText != "" && !strings.HasSuffix(stderrText, "\n") {
		output.WriteByte('\n')
	}
	if stderrTruncated {
		output.WriteString(truncatedMarker)
		output.WriteByte('\n')
	}
	fmt.Fprintf(&output, "exit_code: %d\n", exitCode)
	return Result{Output: output.String()}
}
