package permission

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"mewcode/internal/tool"
)

type DeniedError struct {
	Reason string
}

func (e *DeniedError) Error() string {
	return "permission_denied: " + e.Reason
}

type Guard struct {
	workspace *tool.Workspace
	home      string
}

func NewGuard(workspace *tool.Workspace, home string) (*Guard, error) {
	if workspace == nil {
		return nil, fmt.Errorf("Workspace 不能为空")
	}
	return &Guard{workspace: workspace, home: filepath.Clean(home)}, nil
}

func (g *Guard) Check(_ context.Context, name string, input []byte) error {
	_, err := g.Inspect(name, input)
	return err
}

func (g *Guard) Inspect(name string, input []byte) (CallTarget, error) {
	target := CallTarget{Tool: name, Summary: summarize(input)}
	switch name {
	case "search_tools":
		return target, nil
	case "read_file", "edit_file":
		path, err := inputPath(name, input)
		if err != nil {
			return target, err
		}
		_, relative, err := g.workspace.InspectExisting(name, path)
		if err != nil {
			return target, err
		}
		target.Path = relative
		target.Summary = "path: " + relative
	case "write_file":
		path, err := inputPath(name, input)
		if err != nil {
			return target, err
		}
		_, relative, err := g.workspace.InspectForWrite(name, path)
		if err != nil {
			return target, err
		}
		target.Path = relative
		target.Summary = "path: " + relative
	case "grep":
		var args struct {
			Path string `json:"path"`
		}
		if err := decode(name, input, &args); err != nil {
			return target, err
		}
		if args.Path == "" {
			args.Path = "."
		}
		_, relative, err := g.workspace.InspectExisting(name, args.Path)
		if err != nil {
			return target, err
		}
		target.Path = relative
		target.Summary = "path: " + relative
	case "glob":
		var args struct {
			Pattern string `json:"pattern"`
		}
		if err := decode(name, input, &args); err != nil {
			return target, err
		}
		pattern := filepath.ToSlash(strings.TrimSpace(args.Pattern))
		if pattern == "" || strings.HasPrefix(pattern, "/") {
			return target, &DeniedError{Reason: "glob pattern 必须是工作区相对路径"}
		}
		for _, part := range strings.Split(pattern, "/") {
			if part == ".." {
				return target, &DeniedError{Reason: "glob pattern 不能越出工作区"}
			}
		}
		target.Path = pattern
		target.Summary = "pattern: " + pattern
	case "bash":
		var args struct {
			Command string `json:"command"`
		}
		if err := decode(name, input, &args); err != nil {
			return target, err
		}
		target.Command = strings.TrimSpace(args.Command)
		if target.Command == "" {
			return target, &DeniedError{Reason: "bash command 不能为空"}
		}
		if reason := inspectShell(target.Command, g.workspace.Root(), g.home, 0); reason != "" {
			return target, &DeniedError{Reason: reason}
		}
		target.Summary = "command: " + redactCommand(target.Command)
	default:
		return target, nil
	}
	return target, nil
}

var secretAssignment = regexp.MustCompile(
	`(?i)\b(api[_-]?key|access[_-]?token|token|password|secret)=([^\s]+)`,
)

func redactCommand(command string) string {
	return secretAssignment.ReplaceAllString(command, "$1=***")
}

func inputPath(name string, input []byte) (string, error) {
	var args struct {
		Path string `json:"path"`
	}
	if err := decode(name, input, &args); err != nil {
		return "", err
	}
	return args.Path, nil
}

func decode(name string, input []byte, destination any) error {
	if err := json.Unmarshal(input, destination); err != nil {
		return &DeniedError{Reason: fmt.Sprintf("无法安全检查 %s 参数", name)}
	}
	return nil
}

func summarize(input []byte) string {
	const limit = 2048
	value := strings.TrimSpace(string(input))
	if len(value) <= limit {
		return value
	}
	return value[:limit] + "…"
}
