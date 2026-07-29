package tui

import (
	"fmt"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"

	"mewcode/internal/agent"
	"mewcode/internal/config"
	"mewcode/internal/llm"
)

type providerItem struct {
	index int
	cfg   config.ProviderConfig
}

func (i providerItem) Title() string       { return i.cfg.Name }
func (i providerItem) Description() string { return i.cfg.Model }
func (i providerItem) FilterValue() string { return i.cfg.Name + " " + i.cfg.Model }

func newProviderList(providers []config.ProviderConfig, width, height int) list.Model {
	items := make([]list.Item, 0, len(providers))
	for i, provider := range providers {
		items = append(items, providerItem{index: i, cfg: provider})
	}
	model := list.New(items, list.NewDefaultDelegate(), width, max(height-2, 5))
	model.Title = "Choose a provider"
	model.SetShowStatusBar(false)
	model.SetFilteringEnabled(false)
	return model
}

func (m Model) updateSelecting(msg tea.Msg) (tea.Model, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok && keyMsg.String() == "enter" {
		item, ok := m.list.SelectedItem().(providerItem)
		if !ok {
			return m, nil
		}
		provider, err := llm.New(item.cfg)
		if err != nil {
			return m, tea.Println(errorBlock(fmt.Errorf("选择 provider 失败: %w", err), m.width))
		}
		m.provider = provider
		m.agent, err = agent.New(provider, m.registry, m.executor, m.permissions)
		if err != nil {
			return m, tea.Println(errorBlock(fmt.Errorf("初始化 agent 失败: %w", err), m.width))
		}
		m.state = stateIdle
		return m, m.textarea.Focus()
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}
