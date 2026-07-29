package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

type EditFile struct {
	workspace *Workspace
}

type editFileInput struct {
	Path  string     `json:"path"`
	Edits []textEdit `json:"edits"`
}

type textEdit struct {
	OldText string  `json:"old_text"`
	NewText *string `json:"new_text"`
}

func NewEditFile(workspace *Workspace) *EditFile {
	return &EditFile{workspace: workspace}
}

func (t *EditFile) Name() string {
	return "edit_file"
}

func (t *EditFile) Description() string {
	return "对工作目录内的文本文件执行多段原子精确替换；调用前必须先用 read_file 读取目标文件，确认 old_text 与当前内容一致"
}

func (t *EditFile) InputSchema() json.RawMessage {
	return schema(`{
		"type":"object",
		"properties":{
			"path":{"type":"string"},
			"edits":{
				"type":"array",
				"minItems":1,
				"items":{
					"type":"object",
					"properties":{
						"old_text":{"type":"string","minLength":1},
						"new_text":{"type":"string"}
					},
					"required":["old_text","new_text"],
					"additionalProperties":false
				}
			}
		},
		"required":["path","edits"],
		"additionalProperties":false
	}`)
}

func (t *EditFile) Execute(ctx context.Context, input json.RawMessage) (Result, error) {
	var args editFileInput
	if err := decodeInput(t.Name(), input, &args); err != nil {
		return Result{}, err
	}
	if len(args.Edits) == 0 {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "edits 不能为空", nil)
	}
	for _, edit := range args.Edits {
		if edit.OldText == "" {
			return Result{}, newToolError(t.Name(), ErrInvalidInput, "old_text 不能为空", nil)
		}
		if edit.NewText == nil {
			return Result{}, newToolError(t.Name(), ErrInvalidInput, "new_text 字段不能为空", nil)
		}
	}

	path, err := t.workspace.ResolveExisting(t.Name(), args.Path)
	if err != nil {
		return Result{}, err
	}
	info, err := regularFile(t.Name(), path)
	if err != nil {
		return Result{}, err
	}
	if info.Size() > maxWriteBytes {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "目标文件超过 10 MiB", nil)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return Result{}, newToolError(t.Name(), ErrExecutionFailed, "无法读取目标文件", err)
	}
	if bytes.IndexByte(content, 0) >= 0 || !utf8.Valid(content) {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "不支持编辑二进制或非 UTF-8 文件", nil)
	}

	current := string(content)
	for index, edit := range args.Edits {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		count := strings.Count(current, edit.OldText)
		if count == 0 {
			return Result{}, newToolError(
				t.Name(),
				ErrInvalidInput,
				"第 "+strconv.Itoa(index+1)+" 段 old_text 未找到",
				nil,
			)
		}
		if count > 1 {
			return Result{}, newToolError(
				t.Name(),
				ErrInvalidInput,
				"第 "+strconv.Itoa(index+1)+" 段 old_text 匹配多次",
				nil,
			)
		}
		current = strings.Replace(current, edit.OldText, *edit.NewText, 1)
		if len(current) > maxWriteBytes {
			return Result{}, newToolError(t.Name(), ErrInvalidInput, "编辑后的文件超过 10 MiB", nil)
		}
	}
	if err := t.workspace.AtomicWrite(ctx, t.Name(), args.Path, []byte(current), info.Mode()); err != nil {
		return Result{}, err
	}
	return Result{Output: "文件已编辑\n"}, nil
}
