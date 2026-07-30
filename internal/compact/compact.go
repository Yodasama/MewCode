package compact

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mewcode/internal/llm"
)

const (
	ToolResultMaxBytes  = 32 * 1024
	ToolMessageMaxBytes = 64 * 1024
	PreviewMaxBytes     = 4 * 1024
	TriggerRatio        = 0.8
	MaxFailures         = 3
)

type SpillStats struct {
	Files int
	Bytes int
}

type Manager struct {
	provider      llm.Provider
	workspaceRoot string
	contextWindow int64
	sessionID     string

	mu                  sync.Mutex
	nextFile            uint64
	consecutiveFailures int
	autoDisabled        bool
}

func NewManager(provider llm.Provider, workspaceRoot string, contextWindow int64) (*Manager, error) {
	if provider == nil {
		return nil, fmt.Errorf("compaction provider 不能为空")
	}
	root, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("解析工作区路径失败: %w", err)
	}
	return &Manager{
		provider:      provider,
		workspaceRoot: root,
		contextWindow: contextWindow,
		sessionID:     newSessionID(),
	}, nil
}

func (m *Manager) Prevent(messages []llm.Message) ([]llm.Message, SpillStats, error) {
	result := cloneMessages(messages)
	var stats SpillStats
	for messageIndex := range result {
		message := &result[messageIndex]
		if message.Role != llm.RoleTool {
			continue
		}
		for resultIndex := range message.ToolResults {
			toolResult := &message.ToolResults[resultIndex]
			if toolResult.StoredPath == "" && len(toolResult.Output) > ToolResultMaxBytes {
				written, err := m.spill(toolResult)
				if err != nil {
					return nil, stats, err
				}
				stats.Files++
				stats.Bytes += written
			}
		}

		type candidate struct {
			index int
			size  int
		}
		total := 0
		candidates := make([]candidate, 0, len(message.ToolResults))
		for index, toolResult := range message.ToolResults {
			total += len(toolResult.Output)
			if toolResult.StoredPath != "" {
				continue
			}
			size := len(toolResult.Output)
			candidates = append(candidates, candidate{index: index, size: size})
		}
		if total <= ToolMessageMaxBytes {
			continue
		}
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].size == candidates[j].size {
				return candidates[i].index < candidates[j].index
			}
			return candidates[i].size > candidates[j].size
		})
		for _, item := range candidates {
			if total <= ToolMessageMaxBytes {
				break
			}
			written, err := m.spill(&message.ToolResults[item.index])
			if err != nil {
				return nil, stats, err
			}
			total -= item.size
			total += len(message.ToolResults[item.index].Output)
			stats.Files++
			stats.Bytes += written
		}
		if total > ToolMessageMaxBytes {
			total = shrinkStoredPreviews(message.ToolResults, total)
		}
		if total > ToolMessageMaxBytes {
			return nil, stats, fmt.Errorf(
				"工具结果预览合计仍超过 %d bytes",
				ToolMessageMaxBytes,
			)
		}
	}
	return result, stats, nil
}

func shrinkStoredPreviews(results []llm.ToolResult, total int) int {
	type candidate struct {
		index int
		size  int
	}
	var candidates []candidate
	for index, result := range results {
		if result.StoredPath == "" {
			continue
		}
		candidates = append(candidates, candidate{index: index, size: len(result.Output)})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].size == candidates[j].size {
			return candidates[i].index < candidates[j].index
		}
		return candidates[i].size > candidates[j].size
	})
	for _, item := range candidates {
		if total <= ToolMessageMaxBytes {
			break
		}
		output := results[item.index].Output
		minimum := strings.Index(output, "预览：\n")
		if minimum < 0 {
			continue
		}
		minimum += len("预览：\n")
		target := len(output) - (total - ToolMessageMaxBytes)
		if target < minimum {
			target = minimum
		}
		shrunk := truncateUTF8(output, target)
		total -= len(output) - len(shrunk)
		results[item.index].Output = shrunk
	}
	return total
}

func (m *Manager) spill(result *llm.ToolResult) (int, error) {
	if result.StoredPath != "" {
		return 0, nil
	}
	directory := filepath.Join(m.workspaceRoot, ".mewcode", "tool-results", m.sessionID)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return 0, fmt.Errorf("创建工具结果存盘目录失败: %w", err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return 0, fmt.Errorf("设置工具结果存盘目录权限失败: %w", err)
	}

	m.mu.Lock()
	m.nextFile++
	sequence := m.nextFile
	m.mu.Unlock()

	name := fmt.Sprintf(
		"%06d_%s_%s.txt",
		sequence,
		sanitizeName(result.Name),
		sanitizeName(result.ToolCallID),
	)
	absolutePath := filepath.Join(directory, name)
	file, err := os.OpenFile(absolutePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, fmt.Errorf("创建工具结果文件失败: %w", err)
	}
	content := result.Output
	if _, err := file.WriteString(content); err != nil {
		_ = file.Close()
		return 0, fmt.Errorf("写入工具结果文件失败: %w", err)
	}
	if err := file.Close(); err != nil {
		return 0, fmt.Errorf("关闭工具结果文件失败: %w", err)
	}
	if err := os.Chmod(absolutePath, 0o600); err != nil {
		return 0, fmt.Errorf("设置工具结果文件权限失败: %w", err)
	}
	relativePath, err := filepath.Rel(m.workspaceRoot, absolutePath)
	if err != nil {
		return 0, fmt.Errorf("生成工具结果相对路径失败: %w", err)
	}
	relativePath = filepath.ToSlash(relativePath)
	originalBytes := len(content)
	result.Output = spillPreview(result.Name, relativePath, content)
	result.StoredPath = relativePath
	result.OriginalBytes = originalBytes
	return originalBytes, nil
}

func spillPreview(toolName, path, content string) string {
	header := fmt.Sprintf(
		"[完整工具结果已存盘]\n工具：%s\n原始大小：%d bytes\n路径：%s\n预览：\n",
		toolName,
		len(content),
		path,
	)
	if len(header) >= PreviewMaxBytes {
		return truncateUTF8(header, PreviewMaxBytes)
	}
	preview := truncateUTF8(content, PreviewMaxBytes-len(header))
	return header + preview
}

func truncateUTF8(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(value) <= limit {
		return value
	}
	end := limit
	for end > 0 && !utf8.ValidString(value[:end]) {
		end--
	}
	return value[:end]
}

func sanitizeName(value string) string {
	var builder strings.Builder
	for _, character := range value {
		if (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '-' || character == '_' {
			builder.WriteRune(character)
		} else {
			builder.WriteByte('_')
		}
		if builder.Len() >= 40 {
			break
		}
	}
	if builder.Len() == 0 {
		return "tool"
	}
	return builder.String()
}

func newSessionID() string {
	value := make([]byte, 8)
	if _, err := rand.Read(value); err == nil {
		return hex.EncodeToString(value)
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func cloneMessages(messages []llm.Message) []llm.Message {
	cloned := make([]llm.Message, len(messages))
	for index, message := range messages {
		cloned[index] = message
		cloned[index].Reasoning = append([]llm.ReasoningBlock(nil), message.Reasoning...)
		cloned[index].ToolResults = append([]llm.ToolResult(nil), message.ToolResults...)
		cloned[index].VerbatimUsers = append([]string(nil), message.VerbatimUsers...)
		cloned[index].ToolCalls = make([]llm.ToolCall, len(message.ToolCalls))
		for callIndex, call := range message.ToolCalls {
			cloned[index].ToolCalls[callIndex] = call
			cloned[index].ToolCalls[callIndex].Arguments =
				append([]byte(nil), call.Arguments...)
		}
	}
	return cloned
}

func EstimateTokens(
	systemPrompt string,
	messages []llm.Message,
	tools []llm.ToolDefinition,
) int64 {
	total := estimateText(systemPrompt)
	for _, message := range messages {
		total += 6
		total += estimateText(message.Role)
		total += estimateText(message.Content)
		total += estimateText(message.ReasoningContent)
		for _, call := range message.ToolCalls {
			total += 8 + estimateText(call.Name) + estimateText(string(call.Arguments))
		}
		for _, result := range message.ToolResults {
			total += 8 + estimateText(result.Name) + estimateText(result.Output)
		}
	}
	for _, definition := range tools {
		total += 12
		total += estimateText(definition.Name)
		total += estimateText(definition.Description)
		total += estimateText(string(definition.InputSchema))
	}
	return total
}

func estimateText(value string) int64 {
	var ascii int64
	var nonASCII int64
	for _, character := range value {
		if character <= 0x7f {
			ascii++
		} else {
			nonASCII++
		}
	}
	return (ascii+3)/4 + nonASCII
}

func (m *Manager) ShouldCompact(estimatedTokens int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.contextWindow <= 0 || m.autoDisabled {
		return false
	}
	return float64(estimatedTokens) >= float64(m.contextWindow)*TriggerRatio
}

func (m *Manager) FailureState() (failures int, disabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.consecutiveFailures, m.autoDisabled
}

func (m *Manager) recordFailure() (failures int, disabled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.consecutiveFailures++
	if m.consecutiveFailures >= MaxFailures {
		m.autoDisabled = true
	}
	return m.consecutiveFailures, m.autoDisabled
}

func (m *Manager) recordSuccess() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.consecutiveFailures = 0
	m.autoDisabled = false
}
