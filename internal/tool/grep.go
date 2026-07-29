package tool

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
)

const maxGrepResults = 1000

type Grep struct {
	workspace *Workspace
}

type grepInput struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path,omitempty"`
	Glob       string `json:"glob,omitempty"`
	IgnoreCase bool   `json:"ignore_case,omitempty"`
	Limit      *int   `json:"limit,omitempty"`
}

func NewGrep(workspace *Workspace) *Grep {
	return &Grep{workspace: workspace}
}

func (t *Grep) Name() string {
	return "grep"
}

func (t *Grep) Description() string {
	return "使用 Go 正则表达式搜索工作目录内的 UTF-8 文本文件"
}

func (t *Grep) InputSchema() json.RawMessage {
	return schema(`{
		"type":"object",
		"properties":{
			"pattern":{"type":"string"},
			"path":{"type":"string"},
			"glob":{"type":"string"},
			"ignore_case":{"type":"boolean"},
			"limit":{"type":"integer","minimum":1,"maximum":1000}
		},
		"required":["pattern"],
		"additionalProperties":false
	}`)
}

func (t *Grep) Execute(ctx context.Context, input json.RawMessage) (Result, error) {
	var args grepInput
	if err := decodeInput(t.Name(), input, &args); err != nil {
		return Result{}, err
	}
	if args.Pattern == "" {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "正则表达式不能为空", nil)
	}
	expression := args.Pattern
	if args.IgnoreCase {
		expression = "(?i:" + expression + ")"
	}
	compiled, err := regexp.Compile(expression)
	if err != nil {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "正则表达式不合法", err)
	}
	path := args.Path
	if path == "" {
		path = "."
	}
	var filePattern string
	if args.Glob != "" {
		filePattern, err = validatePattern(t.Name(), args.Glob)
		if err != nil {
			return Result{}, err
		}
	}
	limit, err := resultLimit(t.Name(), args.Limit, maxGrepResults)
	if err != nil {
		return Result{}, err
	}

	results := make([]string, 0, limit)
	truncated := false
	err = t.workspace.Walk(ctx, t.Name(), path, func(absolute, relative string, entry fs.DirEntry) error {
		if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return err
		}
		if filePattern != "" {
			matched, err := doublestar.Match(filePattern, relative)
			if err != nil {
				return err
			}
			if !matched {
				return nil
			}
		}

		fileMatches, binary, err := grepFile(ctx, absolute, relative, compiled, limit-len(results)+1)
		if err != nil {
			return err
		}
		if binary {
			return nil
		}
		for _, match := range fileMatches {
			if len(results) >= limit {
				truncated = true
				return errStopWalk
			}
			results = append(results, match)
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStopWalk) {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return Result{Output: strings.Join(results, "\n")}, err
		}
		return Result{}, newToolError(t.Name(), ErrExecutionFailed, "搜索文件失败", err)
	}

	sort.Strings(results)
	output := strings.Join(results, "\n")
	if output != "" {
		output += "\n"
	}
	if truncated {
		output += truncatedMarker + "\n"
	}
	return Result{Output: output}, nil
}

func grepFile(
	ctx context.Context,
	path string,
	relative string,
	expression *regexp.Regexp,
	maxMatches int,
) ([]string, bool, error) {
	binary, err := looksBinary(path)
	if err != nil || binary {
		return nil, binary, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), maxTextLine+1)
	var matches []string
	lineNumber := 0
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		lineNumber++
		line := scanner.Bytes()
		if bytes.IndexByte(line, 0) >= 0 || !utf8.Valid(line) {
			return nil, true, nil
		}
		if expression.Match(line) && len(matches) < maxMatches {
			matches = append(matches, fmt.Sprintf("%s:%d:%s", relative, lineNumber, line))
		}
	}
	if err := scanner.Err(); err != nil {
		if strings.Contains(err.Error(), "token too long") {
			return nil, true, nil
		}
		return nil, false, err
	}
	return matches, false, nil
}
