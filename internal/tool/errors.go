package tool

import "fmt"

type ErrorKind string

const (
	ErrInvalidInput    ErrorKind = "invalid_input"
	ErrNotFound        ErrorKind = "not_found"
	ErrPathDenied      ErrorKind = "path_denied"
	ErrTimeout         ErrorKind = "timeout"
	ErrExecutionFailed ErrorKind = "execution_failed"
	ErrOutputLimit     ErrorKind = "output_limit"
)

type ToolError struct {
	Tool    string
	Kind    ErrorKind
	Message string
	Cause   error
}

func (e *ToolError) Error() string {
	if e.Tool == "" {
		return fmt.Sprintf("%s: %s", e.Kind, e.Message)
	}
	return fmt.Sprintf("%s: %s: %s", e.Tool, e.Kind, e.Message)
}

func (e *ToolError) Unwrap() error {
	return e.Cause
}

func newToolError(toolName string, kind ErrorKind, message string, cause error) *ToolError {
	return &ToolError{
		Tool:    toolName,
		Kind:    kind,
		Message: message,
		Cause:   cause,
	}
}
