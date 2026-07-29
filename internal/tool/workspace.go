package tool

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type Workspace struct {
	root string
}

func NewWorkspace(root string) (*Workspace, error) {
	if strings.TrimSpace(root) == "" {
		return nil, newToolError("", ErrInvalidInput, "工作目录不能为空", nil)
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, newToolError("", ErrInvalidInput, "无法解析工作目录", err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, newToolError("", ErrInvalidInput, "工作目录不存在或无法访问", err)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return nil, newToolError("", ErrInvalidInput, "工作目录不是可访问的目录", err)
	}
	return &Workspace{root: filepath.Clean(resolved)}, nil
}

func (w *Workspace) Root() string {
	return w.root
}

func (w *Workspace) ResolveExisting(toolName, userPath string) (string, error) {
	resolved, _, err := w.InspectExisting(toolName, userPath)
	return resolved, err
}

// InspectExisting 解析现有目标，并返回规范化的工作区相对路径。
func (w *Workspace) InspectExisting(toolName, userPath string) (string, string, error) {
	candidate, err := w.lexicalPath(toolName, userPath)
	if err != nil {
		return "", "", err
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", "", newToolError(toolName, ErrNotFound, "目标不存在", err)
		}
		return "", "", newToolError(toolName, ErrExecutionFailed, "无法解析目标路径", err)
	}
	if !w.contains(resolved) {
		return "", "", newToolError(toolName, ErrPathDenied, "目标路径超出工作目录", nil)
	}
	relative, err := w.relativeClean(resolved)
	if err != nil {
		return "", "", err
	}
	if protectedRead(toolName, relative) {
		return "", "", newToolError(toolName, ErrPathDenied, "目标是 MewCode 受保护配置", nil)
	}
	return resolved, relative, nil
}

func (w *Workspace) ResolveForWrite(toolName, userPath string) (string, error) {
	resolved, _, err := w.InspectForWrite(toolName, userPath)
	return resolved, err
}

// InspectForWrite 解析写入目标，并返回规范化的工作区相对路径。
func (w *Workspace) InspectForWrite(toolName, userPath string) (string, string, error) {
	candidate, err := w.lexicalPath(toolName, userPath)
	if err != nil {
		return "", "", err
	}

	if _, err := os.Lstat(candidate); err == nil {
		resolved, resolveErr := filepath.EvalSymlinks(candidate)
		if resolveErr != nil {
			return "", "", newToolError(toolName, ErrExecutionFailed, "无法解析目标路径", resolveErr)
		}
		if !w.contains(resolved) {
			return "", "", newToolError(toolName, ErrPathDenied, "目标路径超出工作目录", nil)
		}
		relative, err := w.relativeClean(resolved)
		if err != nil {
			return "", "", err
		}
		if protectedWrite(relative) {
			return "", "", newToolError(toolName, ErrPathDenied, "目标是受保护路径", nil)
		}
		return resolved, relative, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", "", newToolError(toolName, ErrExecutionFailed, "无法检查目标路径", err)
	}

	ancestor := filepath.Dir(candidate)
	var suffix []string
	for {
		if _, err := os.Lstat(ancestor); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", "", newToolError(toolName, ErrExecutionFailed, "无法检查目标父目录", err)
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", "", newToolError(toolName, ErrPathDenied, "目标路径超出工作目录", nil)
		}
		suffix = append(suffix, filepath.Base(ancestor))
		ancestor = parent
	}

	resolvedAncestor, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return "", "", newToolError(toolName, ErrExecutionFailed, "无法解析目标父目录", err)
	}
	if !w.contains(resolvedAncestor) {
		return "", "", newToolError(toolName, ErrPathDenied, "目标路径超出工作目录", nil)
	}
	for i := len(suffix) - 1; i >= 0; i-- {
		resolvedAncestor = filepath.Join(resolvedAncestor, suffix[i])
	}
	resolved := filepath.Join(resolvedAncestor, filepath.Base(candidate))
	if !w.contains(resolved) {
		return "", "", newToolError(toolName, ErrPathDenied, "目标路径超出工作目录", nil)
	}
	relative, err := w.relativeClean(resolved)
	if err != nil {
		return "", "", err
	}
	if protectedWrite(relative) {
		return "", "", newToolError(toolName, ErrPathDenied, "目标是受保护路径", nil)
	}
	return resolved, relative, nil
}

func (w *Workspace) Relative(path string) (string, error) {
	if !w.contains(path) {
		return "", newToolError("", ErrPathDenied, "目标路径超出工作目录", nil)
	}
	relative, err := filepath.Rel(w.root, path)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(relative), nil
}

func (w *Workspace) Walk(
	ctx context.Context,
	toolName string,
	start string,
	fn func(path, relative string, entry fs.DirEntry) error,
) error {
	resolved, err := w.ResolveExisting(toolName, start)
	if err != nil {
		return err
	}
	return filepath.WalkDir(resolved, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if path != resolved && entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		relative, err := w.Relative(path)
		if err != nil {
			return err
		}
		if protectedRead(toolName, relative) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		return fn(path, relative, entry)
	})
}

func (w *Workspace) AtomicWrite(
	ctx context.Context,
	toolName string,
	userPath string,
	content []byte,
	mode fs.FileMode,
) error {
	target, err := w.ResolveForWrite(toolName, userPath)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return newToolError(toolName, ErrExecutionFailed, "无法创建目标父目录", err)
	}
	target, err = w.ResolveForWrite(toolName, userPath)
	if err != nil {
		return err
	}

	temp, err := os.CreateTemp(filepath.Dir(target), ".mewcode-*")
	if err != nil {
		return newToolError(toolName, ErrExecutionFailed, "无法创建临时文件", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)

	if _, err := temp.Write(content); err != nil {
		temp.Close()
		return newToolError(toolName, ErrExecutionFailed, "无法写入临时文件", err)
	}
	if err := temp.Chmod(mode.Perm()); err != nil {
		temp.Close()
		return newToolError(toolName, ErrExecutionFailed, "无法设置文件权限", err)
	}
	if err := temp.Close(); err != nil {
		return newToolError(toolName, ErrExecutionFailed, "无法关闭临时文件", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	rechecked, err := w.ResolveForWrite(toolName, userPath)
	if err != nil {
		return err
	}
	if rechecked != target {
		return newToolError(toolName, ErrPathDenied, "写入期间目标路径发生变化", nil)
	}
	if err := os.Rename(tempName, target); err != nil {
		return newToolError(toolName, ErrExecutionFailed, "无法替换目标文件", err)
	}
	return nil
}

func (w *Workspace) lexicalPath(toolName, userPath string) (string, error) {
	if strings.TrimSpace(userPath) == "" {
		return "", newToolError(toolName, ErrInvalidInput, "路径不能为空", nil)
	}
	if filepath.IsAbs(userPath) {
		return "", newToolError(toolName, ErrPathDenied, "不允许使用绝对路径", nil)
	}
	cleaned := filepath.Clean(userPath)
	candidate := filepath.Join(w.root, cleaned)
	if !w.contains(candidate) {
		return "", newToolError(toolName, ErrPathDenied, "目标路径超出工作目录", nil)
	}
	return candidate, nil
}

func (w *Workspace) contains(path string) bool {
	relative, err := filepath.Rel(w.root, filepath.Clean(path))
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func (w *Workspace) relativeClean(path string) (string, error) {
	relative, err := filepath.Rel(w.root, filepath.Clean(path))
	if err != nil {
		return "", newToolError("", ErrPathDenied, "无法计算工作区相对路径", err)
	}
	return filepath.ToSlash(relative), nil
}

func protectedRead(toolName, relative string) bool {
	relative = filepath.ToSlash(filepath.Clean(relative))
	return relative == ".mewcode/config.yaml" &&
		(toolName == "read_file" || toolName == "grep" || toolName == "glob")
}

func protectedWrite(relative string) bool {
	relative = filepath.ToSlash(filepath.Clean(relative))
	return relative == ".mewcode/config.yaml" ||
		relative == ".git" || strings.HasPrefix(relative, ".git/")
}

func regularFile(toolName, path string) (fs.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, newToolError(toolName, ErrNotFound, "目标不存在", err)
		}
		return nil, newToolError(toolName, ErrExecutionFailed, "无法读取目标信息", err)
	}
	if !info.Mode().IsRegular() {
		return nil, newToolError(toolName, ErrInvalidInput, "目标不是普通文件", fmt.Errorf("mode %s", info.Mode()))
	}
	return info, nil
}
