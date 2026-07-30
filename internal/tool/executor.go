package tool

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type Executor struct {
	registry       *Registry
	defaultTimeout time.Duration
	guard          ExecutionGuard
}

func (e *Executor) SetGuard(guard ExecutionGuard) {
	e.guard = guard
}

func NewExecutor(registry *Registry) (*Executor, error) {
	if registry == nil {
		return nil, newToolError("", ErrInvalidInput, "Registry 不能为空", nil)
	}
	return &Executor{
		registry:       registry,
		defaultTimeout: DefaultTimeout,
	}, nil
}

func (e *Executor) Execute(
	ctx context.Context,
	name string,
	input []byte,
	options ExecuteOptions,
) (result Result, err error) {
	if ctx == nil {
		return Result{}, newToolError(name, ErrInvalidInput, "context 不能为空", nil)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, newToolError(name, ErrExecutionFailed, "执行已取消", err)
	}

	timeout := e.defaultTimeout
	t, err := e.registry.Get(name)
	if err != nil {
		return Result{}, err
	}
	if configured, ok := t.(TimeoutTool); ok && configured.Timeout() > 0 {
		timeout = configured.Timeout()
	}
	if options.Timeout != nil {
		if *options.Timeout <= 0 {
			return Result{}, newToolError(name, ErrInvalidInput, "超时时间必须大于零", nil)
		}
		timeout = *options.Timeout
	}

	if e.guard != nil {
		if err := e.guard.Check(ctx, name, input); err != nil {
			return Result{}, newToolError(name, ErrPathDenied, "安全策略拒绝执行", err)
		}
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			result = Result{}
			err = newToolError(
				name,
				ErrExecutionFailed,
				"工具执行发生内部错误",
				fmt.Errorf("panic: %v", recovered),
			)
		}
	}()

	result, err = t.Execute(execCtx, input)
	if execCtx.Err() != nil {
		if errors.Is(execCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return result, newToolError(name, ErrTimeout, "工具执行超时", execCtx.Err())
		}
		return result, newToolError(name, ErrExecutionFailed, "工具执行已取消", execCtx.Err())
	}
	if err == nil {
		return result, nil
	}
	var toolErr *ToolError
	if errors.As(err, &toolErr) {
		if toolErr.Tool == "" {
			copy := *toolErr
			copy.Tool = name
			toolErr = &copy
		}
		return result, toolErr
	}
	return result, newToolError(name, ErrExecutionFailed, "工具执行失败", err)
}
