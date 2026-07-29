package permission

import (
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const maxShellDepth = 8

type shellFacts struct {
	downloadInSubstitution bool
	hasExecutor            bool
	reason                 string
}

func inspectShell(command, workspace, home string, depth int) string {
	if depth > maxShellDepth {
		return "shell 包装递归超过安全上限"
	}
	parser := syntax.NewParser(syntax.Variant(syntax.LangBash))
	file, err := parser.Parse(strings.NewReader(command), "command")
	if err != nil {
		return "shell command 无法可靠解析"
	}
	if compact := strings.NewReplacer(" ", "", "\t", "", "\n", "").Replace(command); strings.Contains(compact, ":(){:|:&};:") {
		return "禁止执行 fork bomb"
	}

	facts := shellFacts{}
	syntax.Walk(file, func(node syntax.Node) bool {
		if node == nil || facts.reason != "" {
			return facts.reason == ""
		}
		switch value := node.(type) {
		case *syntax.CallExpr:
			if len(value.Args) > 0 {
				if first, ok := staticWord(value.Args[0]); ok && isExecutor(first) {
					facts.hasExecutor = true
				}
			}
			argv, static := staticArgs(value.Args)
			if !static || len(argv) == 0 {
				return true
			}
			argv = unwrapCommand(argv)
			if len(argv) == 0 {
				return true
			}
			name := filepath.Base(argv[0])
			if reason := dangerousCall(name, argv[1:], workspace, home); reason != "" {
				facts.reason = reason
				return false
			}
			if (name == "sh" || name == "bash") && len(argv) >= 3 && argv[1] == "-c" {
				if reason := inspectShell(argv[2], workspace, home, depth+1); reason != "" {
					facts.reason = reason
					return false
				}
			}
		case *syntax.CmdSubst:
			if subtreeHasDownloader(value) {
				facts.downloadInSubstitution = true
			}
		case *syntax.ProcSubst:
			if procSubtreeHasDownloader(value) {
				facts.downloadInSubstitution = true
			}
		case *syntax.BinaryCmd:
			if value.Op == syntax.Pipe || value.Op == syntax.PipeAll {
				left := statementCommand(value.X)
				right := statementCommand(value.Y)
				if isDownloader(left) && isExecutor(right) {
					facts.reason = "禁止下载远程内容后直接执行"
					return false
				}
			}
		}
		return true
	})
	if facts.reason != "" {
		return facts.reason
	}
	if facts.downloadInSubstitution && facts.hasExecutor {
		return "禁止通过命令或进程替换执行远程内容"
	}
	return ""
}

func staticArgs(words []*syntax.Word) ([]string, bool) {
	values := make([]string, 0, len(words))
	for _, word := range words {
		value, ok := staticWord(word)
		if !ok {
			return nil, false
		}
		values = append(values, value)
	}
	return values, true
}

func staticWord(word *syntax.Word) (string, bool) {
	var value strings.Builder
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			value.WriteString(part.Value)
		case *syntax.SglQuoted:
			value.WriteString(part.Value)
		case *syntax.DblQuoted:
			for _, quoted := range part.Parts {
				switch quoted := quoted.(type) {
				case *syntax.Lit:
					value.WriteString(quoted.Value)
				case *syntax.ParamExp:
					if quoted.Param == nil ||
						(quoted.Param.Value != "HOME" && quoted.Param.Value != "PWD") {
						return "", false
					}
					value.WriteString("$" + quoted.Param.Value)
				default:
					return "", false
				}
			}
		case *syntax.ParamExp:
			if part.Param == nil ||
				(part.Param.Value != "HOME" && part.Param.Value != "PWD") {
				return "", false
			}
			value.WriteString("$" + part.Param.Value)
		default:
			return "", false
		}
	}
	return value.String(), true
}

func unwrapCommand(argv []string) []string {
	for len(argv) > 0 {
		switch filepath.Base(argv[0]) {
		case "command", "nohup":
			argv = argv[1:]
		case "sudo":
			argv = argv[1:]
			for len(argv) > 0 && strings.HasPrefix(argv[0], "-") {
				argv = argv[1:]
			}
		case "env":
			argv = argv[1:]
			for len(argv) > 0 && strings.Contains(argv[0], "=") && !strings.HasPrefix(argv[0], "-") {
				argv = argv[1:]
			}
		default:
			return argv
		}
	}
	return argv
}

func dangerousCall(name string, args []string, workspace, home string) string {
	switch {
	case name == "rm" && recursiveFlag(args):
		for _, arg := range args {
			if strings.HasPrefix(arg, "-") {
				continue
			}
			if dangerousDeleteTarget(arg, workspace, home) {
				return "禁止对高风险目录执行递归删除"
			}
		}
	case name == "git" && len(args) > 0:
		subcommand, rest := gitSubcommand(args)
		if subcommand == "reset" && containsArg(rest, "--hard") {
			return "禁止执行 git reset --hard"
		}
		if subcommand == "clean" && gitCleanDestructive(rest) {
			return "禁止执行破坏性 git clean"
		}
	case strings.HasPrefix(name, "mkfs"):
		return "禁止创建或覆盖文件系统"
	case name == "dd":
		for _, arg := range args {
			if strings.HasPrefix(arg, "of=/dev/") {
				return "禁止直接写入设备"
			}
		}
	}
	return ""
}

func gitSubcommand(args []string) (string, []string) {
	for index := 0; index < len(args); index++ {
		arg := args[index]
		if arg == "-C" || arg == "--git-dir" || arg == "--work-tree" {
			index++
			continue
		}
		if strings.HasPrefix(arg, "--git-dir=") ||
			strings.HasPrefix(arg, "--work-tree=") ||
			strings.HasPrefix(arg, "-") {
			continue
		}
		return arg, args[index+1:]
	}
	return "", nil
}

func recursiveFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--recursive" || (strings.HasPrefix(arg, "-") && strings.Contains(strings.TrimLeft(arg, "-"), "r")) {
			return true
		}
	}
	return false
}

func dangerousDeleteTarget(target, workspace, home string) bool {
	cleaned := filepath.Clean(target)
	if cleaned == "/" || cleaned == "." || cleaned == "*" || cleaned == "~" ||
		cleaned == "$HOME" || cleaned == "${HOME}" ||
		cleaned == "$PWD" || cleaned == "${PWD}" ||
		cleaned == "$HOME/*" || cleaned == "${HOME}/*" ||
		cleaned == "$PWD/*" || cleaned == "${PWD}/*" ||
		cleaned == "~/*" {
		return true
	}
	if filepath.IsAbs(cleaned) {
		return cleaned == filepath.Clean(workspace) || cleaned == filepath.Clean(home)
	}
	return false
}

func gitCleanDestructive(args []string) bool {
	for _, arg := range args {
		if arg == "--force" {
			return true
		}
		if strings.HasPrefix(arg, "-") {
			flags := strings.TrimLeft(arg, "-")
			if strings.Contains(flags, "f") && (strings.Contains(flags, "d") || strings.Contains(flags, "x")) {
				return true
			}
		}
	}
	return false
}

func containsArg(args []string, expected string) bool {
	for _, arg := range args {
		if arg == expected {
			return true
		}
	}
	return false
}

func isDownloader(name string) bool {
	name = filepath.Base(name)
	return name == "curl" || name == "wget"
}

func isExecutor(name string) bool {
	switch filepath.Base(name) {
	case "sh", "bash", "zsh", "dash", "eval", "source", ".":
		return true
	default:
		return false
	}
}

func statementCommand(statement *syntax.Stmt) string {
	if statement == nil {
		return ""
	}
	call, ok := statement.Cmd.(*syntax.CallExpr)
	if !ok {
		return ""
	}
	argv, ok := staticArgs(call.Args)
	if !ok {
		return ""
	}
	argv = unwrapCommand(argv)
	if len(argv) == 0 {
		return ""
	}
	return filepath.Base(argv[0])
}

func subtreeHasDownloader(substitution *syntax.CmdSubst) bool {
	found := false
	for _, statement := range substitution.Stmts {
		syntax.Walk(statement, func(node syntax.Node) bool {
			call, ok := node.(*syntax.CallExpr)
			if !ok {
				return true
			}
			argv, static := staticArgs(call.Args)
			if static && len(argv) > 0 && isDownloader(argv[0]) {
				found = true
				return false
			}
			return true
		})
	}
	return found
}

func procSubtreeHasDownloader(substitution *syntax.ProcSubst) bool {
	found := false
	for _, statement := range substitution.Stmts {
		syntax.Walk(statement, func(node syntax.Node) bool {
			call, ok := node.(*syntax.CallExpr)
			if !ok {
				return true
			}
			argv, static := staticArgs(call.Args)
			if static && len(argv) > 0 && isDownloader(argv[0]) {
				found = true
				return false
			}
			return true
		})
	}
	return found
}
