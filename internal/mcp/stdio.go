package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

type StdioOptions struct {
	Command string
	Args    []string
	Env     map[string]string
}

// StdioTransport 为一个 MCP server 维护一个长生命周期子进程。
type StdioTransport struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	incoming chan Message
	cancel   context.CancelFunc

	writeMu sync.Mutex
	closeMu sync.Mutex
	closed  bool
	done    chan struct{}
}

func NewStdioTransport(ctx context.Context, options StdioOptions) (*StdioTransport, error) {
	if ctx == nil {
		return nil, fmt.Errorf("stdio context 不能为空")
	}
	if options.Command == "" {
		return nil, fmt.Errorf("stdio command 不能为空")
	}
	processCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(processCtx, options.Command, options.Args...)
	cmd.Env = mergeEnvironment(os.Environ(), options.Env)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("创建 MCP stdin 失败: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("创建 MCP stdout 失败: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("创建 MCP stderr 失败: %w", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("启动 MCP server %q 失败: %w", options.Command, err)
	}
	transport := &StdioTransport{
		cmd:      cmd,
		stdin:    stdin,
		incoming: make(chan Message, 32),
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		transport.readOutput(stdout)
	}()
	go func() {
		_, _ = io.Copy(io.Discard, stderr)
	}()
	go func() {
		_ = cmd.Wait()
		<-readerDone
		close(transport.incoming)
		close(transport.done)
	}()
	return transport, nil
}

func (t *StdioTransport) Send(ctx context.Context, message Message) error {
	if ctx == nil {
		return fmt.Errorf("stdio send context 不能为空")
	}
	data, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("编码 MCP stdio 消息失败: %w", err)
	}
	data = append(data, '\n')
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	t.closeMu.Lock()
	closed := t.closed
	t.closeMu.Unlock()
	if closed {
		return fmt.Errorf("MCP stdio transport 已关闭")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	if _, err := t.stdin.Write(data); err != nil {
		return fmt.Errorf("写入 MCP stdin 失败: %w", err)
	}
	return nil
}

func (t *StdioTransport) Incoming() <-chan Message {
	return t.incoming
}

func (t *StdioTransport) Close() error {
	t.closeMu.Lock()
	if t.closed {
		t.closeMu.Unlock()
		return nil
	}
	t.closed = true
	t.closeMu.Unlock()

	_ = t.stdin.Close()
	select {
	case <-t.done:
		t.cancel()
		return nil
	case <-time.After(time.Second):
	}
	if t.cmd.Process != nil {
		_ = t.cmd.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-t.done:
		t.cancel()
		return nil
	case <-time.After(time.Second):
		t.cancel()
		if t.cmd.Process != nil {
			_ = t.cmd.Process.Kill()
		}
		<-t.done
		return nil
	}
}

func (t *StdioTransport) readOutput(stdout io.Reader) {
	defer t.cancel()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), maxMessageBytes)
	for scanner.Scan() {
		line := scanner.Bytes()
		var message Message
		if err := json.Unmarshal(line, &message); err != nil {
			return
		}
		select {
		case t.incoming <- message:
		case <-t.done:
			return
		}
	}
}

func mergeEnvironment(base []string, overrides map[string]string) []string {
	environment := make(map[string]string, len(base)+len(overrides))
	order := make([]string, 0, len(base)+len(overrides))
	for _, value := range base {
		for index := 0; index < len(value); index++ {
			if value[index] != '=' {
				continue
			}
			key := value[:index]
			if _, exists := environment[key]; !exists {
				order = append(order, key)
			}
			environment[key] = value[index+1:]
			break
		}
	}
	for key, value := range overrides {
		if _, exists := environment[key]; !exists {
			order = append(order, key)
		}
		environment[key] = value
	}
	result := make([]string, 0, len(environment))
	for _, key := range order {
		result = append(result, key+"="+environment[key])
	}
	return result
}
