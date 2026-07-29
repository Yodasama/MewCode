package tool

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	maxReadOutput   = 1 << 20
	defaultReadRows = 2000
	maxTextLine     = 1 << 20
)

type ReadFile struct {
	workspace *Workspace
}

type readFileInput struct {
	Path   string `json:"path"`
	Offset *int   `json:"offset,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
}

func NewReadFile(workspace *Workspace) *ReadFile {
	return &ReadFile{workspace: workspace}
}

func (t *ReadFile) Name() string {
	return "read_file"
}

func (t *ReadFile) Description() string {
	return "读取工作目录内的 UTF-8 文本文件，可按行分页"
}

func (t *ReadFile) InputSchema() json.RawMessage {
	return schema(`{
		"type":"object",
		"properties":{
			"path":{"type":"string"},
			"offset":{"type":"integer","minimum":1},
			"limit":{"type":"integer","minimum":1}
		},
		"required":["path"],
		"additionalProperties":false
	}`)
}

func (t *ReadFile) Execute(ctx context.Context, input json.RawMessage) (Result, error) {
	var args readFileInput
	if err := decodeInput(t.Name(), input, &args); err != nil {
		return Result{}, err
	}
	offset := 1
	if args.Offset != nil {
		offset = *args.Offset
	}
	limit := defaultReadRows
	if args.Limit != nil {
		limit = *args.Limit
	}
	if offset <= 0 || limit <= 0 {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "offset 和 limit 必须大于零", nil)
	}

	path, err := t.workspace.ResolveExisting(t.Name(), args.Path)
	if err != nil {
		return Result{}, err
	}
	if _, err := regularFile(t.Name(), path); err != nil {
		return Result{}, err
	}
	binary, err := looksBinary(path)
	if err != nil {
		return Result{}, newToolError(t.Name(), ErrExecutionFailed, "无法检查文件内容", err)
	}
	if binary {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "不支持读取二进制或非 UTF-8 文件", nil)
	}

	file, err := os.Open(path)
	if err != nil {
		return Result{}, newToolError(t.Name(), ErrExecutionFailed, "无法打开文件", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), maxTextLine+1)
	var output strings.Builder
	lineNumber := 0
	returned := 0
	truncated := false
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return Result{Output: output.String()}, err
		}
		lineNumber++
		if lineNumber < offset {
			continue
		}
		if returned >= limit {
			truncated = true
			break
		}
		line := scanner.Bytes()
		if bytes.IndexByte(line, 0) >= 0 || !utf8.Valid(line) {
			return Result{}, newToolError(t.Name(), ErrInvalidInput, "不支持读取二进制或非 UTF-8 文件", nil)
		}
		formatted := fmt.Sprintf("%d: %s\n", lineNumber, line)
		if output.Len()+len(formatted) > maxReadOutput {
			truncated = true
			break
		}
		output.WriteString(formatted)
		returned++
	}
	if err := scanner.Err(); err != nil {
		if output.Len() >= maxReadOutput || strings.Contains(err.Error(), "token too long") {
			truncated = true
		} else {
			return Result{Output: output.String()}, newToolError(t.Name(), ErrExecutionFailed, "读取文件失败", err)
		}
	}
	if truncated {
		output.WriteString(truncatedMarker)
		output.WriteByte('\n')
	}
	return Result{Output: output.String()}, nil
}

func looksBinary(path string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()

	buffer := make([]byte, 8192)
	n, err := file.Read(buffer)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	sample := buffer[:n]
	if bytes.IndexByte(sample, 0) >= 0 {
		return true, nil
	}
	if utf8.Valid(sample) {
		return false, nil
	}
	for trim := 1; trim <= 3 && trim < len(sample); trim++ {
		suffix := sample[len(sample)-trim:]
		if !utf8.FullRune(suffix) && utf8.Valid(sample[:len(sample)-trim]) {
			return false, nil
		}
	}
	return true, nil
}
