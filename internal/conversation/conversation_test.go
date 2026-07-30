package conversation

import (
	"encoding/json"
	"testing"

	"mewcode/internal/llm"
)

func TestConversationMessages(t *testing.T) {
	t.Parallel()
	var conv Conversation
	conv.AddUser("你好")
	conv.AddAssistant("你好，有什么可以帮你？")

	got := conv.Messages()
	if len(got) != 2 || got[0].Role != "user" || got[1].Role != "assistant" {
		t.Fatalf("Messages() = %#v", got)
	}

	got[0].Content = "已修改"
	if conv.Messages()[0].Content != "你好" {
		t.Fatal("Messages() 没有返回副本")
	}
}

func TestStructuredMessagesAreDeepCopied(t *testing.T) {
	conversation := &Conversation{}
	message := llm.Message{
		Role:             "assistant",
		Content:          "done",
		ReasoningContent: "reason",
		Reasoning:        []llm.ReasoningBlock{{Text: "thinking", Signature: "sig"}},
		ToolCalls: []llm.ToolCall{{
			ID:        "call-1",
			Name:      "read_file",
			Arguments: json.RawMessage(`{"path":"go.mod"}`),
		}},
		ToolResults:   []llm.ToolResult{{ToolCallID: "call-1", Output: "module mewcode"}},
		VerbatimUsers: []string{"原始用户消息"},
	}
	conversation.Append(message)

	first := conversation.Messages()
	first[0].Reasoning[0].Text = "changed"
	first[0].ToolCalls[0].Arguments[0] = 'X'
	first[0].ToolResults[0].Output = "changed"
	first[0].VerbatimUsers[0] = "changed"

	second := conversation.Messages()
	if second[0].Reasoning[0].Text != "thinking" {
		t.Fatal("Reasoning 未深拷贝")
	}
	if string(second[0].ToolCalls[0].Arguments) != `{"path":"go.mod"}` {
		t.Fatal("ToolCall Arguments 未深拷贝")
	}
	if second[0].ToolResults[0].Output != "module mewcode" {
		t.Fatal("ToolResults 未深拷贝")
	}
	if second[0].VerbatimUsers[0] != "原始用户消息" {
		t.Fatal("VerbatimUsers 未深拷贝")
	}

	conversation.Replace([]llm.Message{{Role: llm.RoleUser, Content: "替换后"}})
	replaced := conversation.Messages()
	if len(replaced) != 1 || replaced[0].Content != "替换后" {
		t.Fatalf("Replace 后历史 = %#v", replaced)
	}
}
