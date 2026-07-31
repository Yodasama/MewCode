package tui

import (
	"fmt"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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

func newProviderList(
	providers []config.ProviderConfig,
	width, height int,
	hasDarkBackground bool,
) list.Model {
	items := make([]list.Item, 0, len(providers))
	for i, provider := range providers {
		items = append(items, providerItem{index: i, cfg: provider})
	}
	delegate := list.NewDefaultDelegate()
	delegate.Styles = readableProviderStyles()
	model := list.New(items, delegate, width, max(height-2, 5))
	model.Styles = readableListStyles(hasDarkBackground)
	model.Title = "Choose a provider"
	model.SetShowStatusBar(false)
	model.SetFilteringEnabled(false)
	return model
}

func readableProviderStyles() list.DefaultItemStyles {
	normal := lipgloss.NewStyle().Padding(0, 0, 0, 2)
	selected := lipgloss.NewStyle().
		Border(lipgloss.NormalBorder(), false, false, false, true).
		Bold(true).
		Padding(0, 0, 0, 1)
	return list.DefaultItemStyles{
		NormalTitle:   normal,
		NormalDesc:    normal.Italic(true),
		SelectedTitle: selected,
		SelectedDesc:  selected.Italic(true),
		DimmedTitle:   normal,
		DimmedDesc:    normal.Italic(true),
		FilterMatch:   lipgloss.NewStyle().Underline(true),
	}
}

func readableListStyles(hasDarkBackground bool) list.Styles {
	styles := list.DefaultStyles(hasDarkBackground)
	styles.Title = lipgloss.NewStyle().Bold(true).Padding(0, 1)
	styles.Spinner = lipgloss.NewStyle()
	styles.StatusBar = lipgloss.NewStyle().Padding(0, 0, 1, 2)
	styles.StatusEmpty = lipgloss.NewStyle()
	styles.StatusBarActiveFilter = lipgloss.NewStyle()
	styles.StatusBarFilterCount = lipgloss.NewStyle()
	styles.NoItems = lipgloss.NewStyle()
	styles.ArabicPagination = lipgloss.NewStyle()
	styles.HelpStyle = lipgloss.NewStyle().Padding(1, 0, 0, 2)
	styles.ActivePaginationDot = lipgloss.NewStyle().Bold(true).SetString("•")
	styles.InactivePaginationDot = lipgloss.NewStyle().SetString("•")
	styles.DividerDot = lipgloss.NewStyle().SetString(" • ")
	return styles
}

func (m Model) updateSelecting(msg tea.Msg) (tea.Model, tea.Cmd) {
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok && keyMsg.String() == "enter" {
		item, ok := m.list.SelectedItem().(providerItem)
		if !ok {
			return m, nil
		}
		provider, err := llm.New(item.cfg)
		if err != nil {
			return m, m.list.NewStatusMessage(
				fmt.Sprintf("选择 provider 失败: %v", err),
			)
		}
		m.provider = provider
		m.agent, err = agent.New(provider, m.registry, m.executor, m.permissions)
		if err != nil {
			return m, m.list.NewStatusMessage(
				fmt.Sprintf("初始化 agent 失败: %v", err),
			)
		}
		m.state = stateIdle
		m.refreshViewport(true)
		return m, m.textarea.Focus()
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}
