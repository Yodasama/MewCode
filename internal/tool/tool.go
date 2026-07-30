package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

const (
	DefaultTimeout  = 30 * time.Second
	truncatedMarker = "[output truncated]"
)

type Tool interface {
	Name() string
	Description() string
	InputSchema() json.RawMessage
	Execute(ctx context.Context, input json.RawMessage) (Result, error)
}

// TimeoutTool 可为单个工具声明默认超时，不改变 Tool 的必需接口。
type TimeoutTool interface {
	Timeout() time.Duration
}

type Result struct {
	Output string
}

type ExecuteOptions struct {
	Timeout *time.Duration
}

// ExecutionGuard 是 Executor 执行工具前的最后一道不可覆盖检查。
type ExecutionGuard interface {
	Check(context.Context, string, []byte) error
}

func decodeInput(toolName string, input json.RawMessage, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return newToolError(toolName, ErrInvalidInput, "输入不是合法的 JSON 参数", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("unexpected trailing JSON value")
		}
		return newToolError(toolName, ErrInvalidInput, "输入包含多余的 JSON 内容", err)
	}
	return nil
}

func schema(value string) json.RawMessage {
	return json.RawMessage(value)
}
