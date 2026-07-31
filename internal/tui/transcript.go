package tui

import (
	"errors"
	"strings"
	"time"

	"mewcode/internal/agent"
	"mewcode/internal/llm"
)

type transcriptKind int

const (
	transcriptBanner transcriptKind = iota
	transcriptUser
	transcriptAssistant
	transcriptThinking
	transcriptTool
	transcriptCache
	transcriptCompaction
	transcriptInfo
	transcriptError
	transcriptCancelled
	transcriptPlan
)

type transcriptEntry struct {
	kind       transcriptKind
	text       string
	event      agent.Event
	usage      llm.Usage
	elapsed    time.Duration
	compaction agent.CompactionResult
	stats      agent.CompactionStats
}

func (m Model) renderTranscript() string {
	blocks := make([]string, 0, len(m.transcript)+1)
	for _, entry := range m.transcript {
		if rendered := m.renderTranscriptEntry(entry); rendered != "" {
			blocks = append(blocks, strings.Trim(rendered, "\n"))
		}
	}
	if strings.TrimSpace(m.curReply) != "" {
		blocks = append(blocks, strings.Trim(m.renderThinking(m.curReply), "\n"))
	}
	return strings.Join(blocks, "\n")
}

func (m Model) renderTranscriptEntry(entry transcriptEntry) string {
	switch entry.kind {
	case transcriptBanner:
		return entry.text
	case transcriptUser:
		return userBlock(entry.text, m.width)
	case transcriptAssistant:
		return m.renderAssistant(entry.text, entry.elapsed, entry.usage)
	case transcriptThinking:
		return m.renderThinking(entry.text)
	case transcriptTool:
		return toolEventBlock(entry.event, m.width)
	case transcriptCache:
		return cacheUsageBlock(entry.usage, m.width)
	case transcriptCompaction:
		if entry.stats.BeforeTokens > 0 && entry.stats.AfterTokens > 0 {
			return compactionStatsBlock(entry.stats, m.darkBG)
		}
		return compactionBlock(entry.compaction, m.darkBG, m.width)
	case transcriptInfo:
		return intermediateBlock(entry.text, m.width)
	case transcriptError:
		return errorBlock(errors.New(entry.text), m.width)
	case transcriptCancelled:
		if entry.text == "" {
			return cancelledBlock(nil, m.width)
		}
		return cancelledBlock(errors.New(entry.text), m.width)
	case transcriptPlan:
		return assistantTextBlock(
			renderMarkdown(m.renderer, entry.text),
			m.width,
		)
	default:
		return entry.text
	}
}

func (m *Model) appendTranscript(entries ...transcriptEntry) {
	follow := m.viewport.AtBottom()
	m.transcript = append(m.transcript, entries...)
	m.refreshViewport(follow)
}

func (m *Model) refreshViewport(forceBottom bool) {
	m.layoutViewport()
	m.viewport.SetContent(m.renderTranscript())
	if forceBottom {
		m.viewport.GotoBottom()
	}
}
