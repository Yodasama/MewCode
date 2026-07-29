package tool

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
)

const maxWriteBytes = 10 << 20

type WriteFile struct {
	workspace *Workspace
}

type writeFileInput struct {
	Path    string  `json:"path"`
	Content *string `json:"content"`
}

func NewWriteFile(workspace *Workspace) *WriteFile {
	return &WriteFile{workspace: workspace}
}

func (t *WriteFile) Name() string {
	return "write_file"
}

func (t *WriteFile) Description() string {
	return "创建或完整覆盖工作目录内的文件；已有文件必须先用 read_file 读取，局部修改优先使用 edit_file"
}

func (t *WriteFile) InputSchema() json.RawMessage {
	return schema(`{
		"type":"object",
		"properties":{
			"path":{"type":"string"},
			"content":{"type":"string"}
		},
		"required":["path","content"],
		"additionalProperties":false
	}`)
}

func (t *WriteFile) Execute(ctx context.Context, input json.RawMessage) (Result, error) {
	var args writeFileInput
	if err := decodeInput(t.Name(), input, &args); err != nil {
		return Result{}, err
	}
	if args.Content == nil {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "content 字段不能为空", nil)
	}
	if len(*args.Content) > maxWriteBytes {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "写入内容超过 10 MiB", nil)
	}

	mode := fs.FileMode(0o644)
	if path, err := t.workspace.ResolveForWrite(t.Name(), args.Path); err == nil {
		if info, statErr := os.Stat(path); statErr == nil {
			if !info.Mode().IsRegular() {
				return Result{}, newToolError(t.Name(), ErrInvalidInput, "目标不是普通文件", nil)
			}
			mode = info.Mode()
		}
	} else {
		return Result{}, err
	}
	if err := t.workspace.AtomicWrite(ctx, t.Name(), args.Path, []byte(*args.Content), mode); err != nil {
		return Result{}, err
	}
	return Result{Output: "文件已写入\n"}, nil
}
