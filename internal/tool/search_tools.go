package tool

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode"
)

const SearchToolsName = "search_tools"

type SearchTools struct {
	registry *Registry
}

type searchToolsInput struct {
	Query string `json:"query"`
}

type ToolSummary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type SearchToolsOutput struct {
	Tools []ToolSummary `json:"tools"`
}

type scoredTool struct {
	summary ToolSummary
	score   int
}

var searchAliases = map[string][]string{
	"read_file":  {"read", "file", "inspect", "查看", "读取", "文件"},
	"glob":       {"glob", "find", "path", "pattern", "查找", "路径", "文件"},
	"grep":       {"grep", "search", "content", "regex", "搜索", "内容", "正则"},
	"write_file": {"write", "create", "overwrite", "写入", "创建", "覆盖", "文件"},
	"edit_file":  {"edit", "replace", "modify", "编辑", "替换", "修改", "文件"},
	"bash":       {"bash", "shell", "command", "terminal", "命令", "终端", "执行"},
}

func NewSearchTools(registry *Registry) *SearchTools {
	return &SearchTools{registry: registry}
}

func (t *SearchTools) Name() string {
	return SearchToolsName
}

func (t *SearchTools) Description() string {
	var lines []string
	for _, registered := range t.registry.List() {
		if registered.Name() == SearchToolsName {
			continue
		}
		lines = append(lines, registered.Name()+" — "+registered.Description())
	}
	return "按能力搜索可用工具。需要工作区信息或操作时先搜索准确工具名；激活后优先使用专用工具，不用 bash 代替。\n可用工具目录：\n" +
		strings.Join(lines, "\n")
}

func (t *SearchTools) InputSchema() json.RawMessage {
	return schema(`{
		"type":"object",
		"properties":{"query":{"type":"string","minLength":1}},
		"required":["query"],
		"additionalProperties":false
	}`)
}

func (t *SearchTools) Execute(_ context.Context, input json.RawMessage) (Result, error) {
	var args searchToolsInput
	if err := decodeInput(t.Name(), input, &args); err != nil {
		return Result{}, err
	}
	query := strings.ToLower(strings.TrimSpace(args.Query))
	if query == "" {
		return Result{}, newToolError(t.Name(), ErrInvalidInput, "query 不能为空", nil)
	}
	tokens := tokenize(query)
	var matches []scoredTool
	for _, registered := range t.registry.List() {
		name := registered.Name()
		if name == SearchToolsName {
			continue
		}
		description := strings.ToLower(registered.Description())
		score := 0
		if strings.Contains(query, strings.ToLower(name)) {
			score += 100
		}
		for _, token := range tokens {
			if token == "" {
				continue
			}
			if strings.Contains(strings.ToLower(name), token) {
				score += 20
			}
			if strings.Contains(description, token) {
				score += 5
			}
			for _, alias := range searchAliases[name] {
				if token == alias || strings.Contains(token, alias) || strings.Contains(alias, token) {
					score += 10
					break
				}
			}
		}
		if score > 0 {
			matches = append(matches, scoredTool{
				summary: ToolSummary{Name: name, Description: registered.Description()},
				score:   score,
			})
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		return matches[i].summary.Name < matches[j].summary.Name
	})
	output := SearchToolsOutput{Tools: make([]ToolSummary, len(matches))}
	for index, match := range matches {
		output.Tools[index] = match.summary
	}
	data, err := json.Marshal(output)
	if err != nil {
		return Result{}, newToolError(t.Name(), ErrExecutionFailed, "无法编码搜索结果", err)
	}
	return Result{Output: string(data)}, nil
}

func tokenize(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool {
		return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}
