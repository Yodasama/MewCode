package tool

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

const maxGlobResults = 1000

var errStopWalk = errors.New("stop walk")

type Glob struct {
	workspace *Workspace
}

type globInput struct {
	Pattern string `json:"pattern"`
	Limit   *int   `json:"limit,omitempty"`
}

func NewGlob(workspace *Workspace) *Glob {
	return &Glob{workspace: workspace}
}

func (t *Glob) Name() string {
	return "glob"
}

func (t *Glob) Description() string {
	return "使用支持 ** 的通配模式查找工作目录内的文件"
}

func (t *Glob) InputSchema() json.RawMessage {
	return schema(`{
		"type":"object",
		"properties":{
			"pattern":{"type":"string"},
			"limit":{"type":"integer","minimum":1,"maximum":1000}
		},
		"required":["pattern"],
		"additionalProperties":false
	}`)
}

func (t *Glob) Execute(ctx context.Context, input json.RawMessage) (Result, error) {
	var args globInput
	if err := decodeInput(t.Name(), input, &args); err != nil {
		return Result{}, err
	}
	pattern, err := validatePattern(t.Name(), args.Pattern)
	if err != nil {
		return Result{}, err
	}
	limit, err := resultLimit(t.Name(), args.Limit, maxGlobResults)
	if err != nil {
		return Result{}, err
	}

	matches := make([]string, 0, limit)
	truncated := false
	err = t.workspace.Walk(ctx, t.Name(), ".", func(path, relative string, entry fs.DirEntry) error {
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		matched, err := doublestar.Match(pattern, relative)
		if err != nil {
			return err
		}
		if !matched {
			return nil
		}
		if len(matches) >= limit {
			truncated = true
			return errStopWalk
		}
		matches = append(matches, relative)
		return nil
	})
	if err != nil && !errors.Is(err, errStopWalk) {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return Result{Output: strings.Join(matches, "\n")}, err
		}
		return Result{}, newToolError(t.Name(), ErrExecutionFailed, "遍历工作目录失败", err)
	}

	sort.Strings(matches)
	output := strings.Join(matches, "\n")
	if output != "" {
		output += "\n"
	}
	if truncated {
		output += truncatedMarker + "\n"
	}
	return Result{Output: output}, nil
}

func validatePattern(toolName, pattern string) (string, error) {
	pattern = filepath.ToSlash(strings.TrimSpace(pattern))
	if pattern == "" {
		return "", newToolError(toolName, ErrInvalidInput, "glob pattern 不能为空", nil)
	}
	if strings.HasPrefix(pattern, "/") {
		return "", newToolError(toolName, ErrPathDenied, "glob pattern 不能是绝对路径", nil)
	}
	for _, part := range strings.Split(pattern, "/") {
		if part == ".." {
			return "", newToolError(toolName, ErrPathDenied, "glob pattern 不能越出工作目录", nil)
		}
	}
	if !doublestar.ValidatePattern(pattern) {
		return "", newToolError(toolName, ErrInvalidInput, "glob pattern 不合法", nil)
	}
	return pattern, nil
}

func resultLimit(toolName string, requested *int, maximum int) (int, error) {
	if requested == nil {
		return maximum, nil
	}
	if *requested <= 0 || *requested > maximum {
		return 0, newToolError(toolName, ErrInvalidInput, "limit 超出允许范围", nil)
	}
	return *requested, nil
}
