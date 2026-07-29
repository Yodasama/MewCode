package permission

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"mewcode/internal/tool"
)

type Manager struct {
	mu           sync.RWMutex
	guard        *Guard
	mode         Mode
	sessionRules []compiledRule
	projectRules []compiledRule
	globalRules  []compiledRule
	projectPath  string
	globalPath   string
}

func NewManager(
	workspace *tool.Workspace,
	home string,
	global Config,
	project Config,
	globalPath string,
	projectPath string,
) (*Manager, error) {
	guard, err := NewGuard(workspace, home)
	if err != nil {
		return nil, err
	}
	globalRules, err := compileRules(global.Rules)
	if err != nil {
		return nil, fmt.Errorf("global permissions: %w", err)
	}
	projectRules, err := compileRules(project.Rules)
	if err != nil {
		return nil, fmt.Errorf("project permissions: %w", err)
	}
	mode := ModeDefault
	if global.Mode != "" {
		mode = global.Mode
	}
	if project.Mode != "" {
		mode = project.Mode
	}
	return &Manager{
		guard: guard, mode: mode,
		globalRules: globalRules, projectRules: projectRules,
		globalPath: globalPath, projectPath: projectPath,
	}, nil
}

func (m *Manager) Check(ctx context.Context, name string, input []byte) error {
	return m.guard.Check(ctx, name, input)
}

func (m *Manager) Mode() Mode {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mode
}

func (m *Manager) SetMode(mode Mode) error {
	if !validMode(mode) {
		return fmt.Errorf("权限模式必须是 strict、default 或 permissive")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode = mode
	return nil
}

func (m *Manager) Evaluate(name string, input []byte) (Decision, CallTarget) {
	target, err := m.guard.Inspect(name, input)
	if err != nil {
		return Decision{
			Action: ActionDeny, Scope: ScopeHard, Reason: err.Error(), Hard: true,
		}, target
	}

	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, layer := range []struct {
		scope Scope
		rules []compiledRule
	}{
		{ScopeSession, m.sessionRules},
		{ScopeProject, m.projectRules},
		{ScopeGlobal, m.globalRules},
	} {
		for _, rule := range layer.rules {
			if !rule.matches(target) {
				continue
			}
			action := rule.rule.Action
			reason := fmt.Sprintf("命中 %s 权限规则", layer.scope)
			if m.mode == ModeStrict && action == ActionAllow && name != tool.SearchToolsName {
				action = ActionAsk
				reason += "；strict 将 allow 降级为 ask"
			}
			copy := rule.rule
			return Decision{Action: action, Scope: layer.scope, Rule: &copy, Reason: reason}, target
		}
	}
	return Decision{
		Action: defaultAction(m.mode, name),
		Scope:  ScopeMode,
		Reason: fmt.Sprintf("使用 %s 权限模式默认行为", m.mode),
	}, target
}

func defaultAction(mode Mode, name string) Action {
	if name == tool.SearchToolsName {
		return ActionAllow
	}
	switch mode {
	case ModeStrict:
		return ActionAsk
	case ModePermissive:
		return ActionAllow
	default:
		if tool.AccessModeFor(name) == tool.AccessRead {
			return ActionAllow
		}
		return ActionAsk
	}
}

func (m *Manager) Apply(choice ApprovalChoice, target CallTarget) error {
	if choice == ApprovalOnce {
		return nil
	}
	if choice != ApprovalSession && choice != ApprovalProject && choice != ApprovalGlobal {
		return fmt.Errorf("不支持的授权选择 %q", choice)
	}
	rule := exactRule(target)
	compiled, err := compileRule(rule)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch choice {
	case ApprovalSession:
		m.sessionRules = prependUnique(m.sessionRules, compiled)
	case ApprovalProject:
		if err := validateProjectConfigPath(m.guard.workspace.Root(), m.projectPath); err != nil {
			return err
		}
		if err := appendRule(m.projectPath, rule); err != nil {
			return err
		}
		m.projectRules = prependUnique(m.projectRules, compiled)
	case ApprovalGlobal:
		if err := appendRule(m.globalPath, rule); err != nil {
			return err
		}
		m.globalRules = prependUnique(m.globalRules, compiled)
	}
	return nil
}

func validateProjectConfigPath(root, path string) error {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("解析项目权限配置路径失败: %w", err)
	}
	parent := filepath.Dir(absolute)
	for {
		resolved, resolveErr := filepath.EvalSymlinks(parent)
		if resolveErr == nil {
			inside, relErr := filepath.Rel(root, resolved)
			if relErr != nil || inside == ".." ||
				strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
				return fmt.Errorf("项目权限配置目录经符号链接或路径解析超出工作区")
			}
			return nil
		}
		next := filepath.Dir(parent)
		if next == parent {
			return fmt.Errorf("无法验证项目权限配置目录")
		}
		parent = next
	}
}

func exactRule(target CallTarget) Rule {
	rule := Rule{Tool: target.Tool, Action: ActionAllow}
	if target.Path != "" {
		rule.Path = filepath.ToSlash(target.Path)
	}
	if target.Command != "" {
		rule.Command = "^" + regexp.QuoteMeta(target.Command) + "$"
	}
	return rule
}

func prependUnique(rules []compiledRule, value compiledRule) []compiledRule {
	for _, existing := range rules {
		if existing.rule == value.rule {
			return rules
		}
	}
	return append([]compiledRule{value}, rules...)
}
