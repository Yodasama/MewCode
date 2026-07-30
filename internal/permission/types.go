package permission

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

type Action string

const (
	ActionAllow Action = "allow"
	ActionDeny  Action = "deny"
	ActionAsk   Action = "ask"
)

type Mode string

const (
	ModeStrict     Mode = "strict"
	ModeDefault    Mode = "default"
	ModePermissive Mode = "permissive"
)

type Scope string

const (
	ScopeMode    Scope = "mode"
	ScopeGlobal  Scope = "global"
	ScopeProject Scope = "project"
	ScopeSession Scope = "session"
	ScopeHard    Scope = "hard"
)

type ApprovalChoice string

const (
	ApprovalDeny    ApprovalChoice = "deny"
	ApprovalOnce    ApprovalChoice = "once"
	ApprovalSession ApprovalChoice = "session"
	ApprovalProject ApprovalChoice = "project"
	ApprovalGlobal  ApprovalChoice = "global"
)

type Rule struct {
	Tool    string `yaml:"tool"`
	Path    string `yaml:"path,omitempty"`
	Command string `yaml:"command,omitempty"`
	Action  Action `yaml:"action"`
}

type Config struct {
	Mode  Mode   `yaml:"mode,omitempty"`
	Rules []Rule `yaml:"rules,omitempty"`
}

type Decision struct {
	Action Action
	Scope  Scope
	Rule   *Rule
	Reason string
	Hard   bool
}

type CallTarget struct {
	Tool    string
	Path    string
	Command string
	Summary string
}

type compiledRule struct {
	rule    Rule
	command *regexp.Regexp
}

var knownTools = map[string]bool{
	"*":            true,
	"search_tools": true,
	"read_file":    true,
	"glob":         true,
	"grep":         true,
	"write_file":   true,
	"edit_file":    true,
	"bash":         true,
}

var mcpToolNamePattern = regexp.MustCompile(`^mcp__[A-Za-z0-9_-]+__[A-Za-z0-9_-]+$`)

func ValidateConfig(config Config) error {
	if config.Mode != "" && !validMode(config.Mode) {
		return fmt.Errorf("permissions.mode 必须是 strict、default 或 permissive")
	}
	for index, rule := range config.Rules {
		if _, err := compileRule(rule); err != nil {
			return fmt.Errorf("permissions.rules[%d]: %w", index, err)
		}
	}
	return nil
}

func validMode(mode Mode) bool {
	return mode == ModeStrict || mode == ModeDefault || mode == ModePermissive
}

func compileRules(rules []Rule) ([]compiledRule, error) {
	compiled := make([]compiledRule, 0, len(rules))
	for _, rule := range rules {
		value, err := compileRule(rule)
		if err != nil {
			return nil, err
		}
		compiled = append(compiled, value)
	}
	return compiled, nil
}

func compileRule(rule Rule) (compiledRule, error) {
	rule.Tool = strings.TrimSpace(rule.Tool)
	rule.Path = strings.TrimSpace(rule.Path)
	rule.Command = strings.TrimSpace(rule.Command)
	if !knownTools[rule.Tool] && !mcpToolNamePattern.MatchString(rule.Tool) {
		return compiledRule{}, fmt.Errorf("tool %q 不受支持", rule.Tool)
	}
	if rule.Action != ActionAllow && rule.Action != ActionDeny && rule.Action != ActionAsk {
		return compiledRule{}, fmt.Errorf("action 必须是 allow、deny 或 ask")
	}
	if rule.Path != "" && rule.Command != "" {
		return compiledRule{}, fmt.Errorf("path 与 command 不能同时设置")
	}
	if rule.Path != "" {
		if rule.Tool == "bash" || rule.Tool == "search_tools" {
			return compiledRule{}, fmt.Errorf("tool %q 不支持 path", rule.Tool)
		}
		if strings.HasPrefix(rule.Path, "/") || !doublestar.ValidatePattern(rule.Path) {
			return compiledRule{}, fmt.Errorf("path %q 不是合法的相对 doublestar pattern", rule.Path)
		}
		for _, part := range strings.Split(rule.Path, "/") {
			if part == ".." {
				return compiledRule{}, fmt.Errorf("path 不能包含 .. 路径段")
			}
		}
	}
	compiled := compiledRule{rule: rule}
	if rule.Command != "" {
		if rule.Tool != "bash" {
			return compiledRule{}, fmt.Errorf("command 只适用于 bash")
		}
		expression, err := regexp.Compile(rule.Command)
		if err != nil {
			return compiledRule{}, fmt.Errorf("command 正则不合法: %w", err)
		}
		compiled.command = expression
	}
	return compiled, nil
}

func (r compiledRule) matches(target CallTarget) bool {
	if r.rule.Tool != "*" && r.rule.Tool != target.Tool {
		return false
	}
	if r.rule.Path != "" {
		if target.Path == "" {
			return false
		}
		matched, _ := doublestar.Match(r.rule.Path, target.Path)
		return matched
	}
	if r.command != nil {
		return r.command.MatchString(target.Command)
	}
	return true
}
