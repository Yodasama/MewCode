package conversation

import "mewcode/internal/llm"

// Conversation 保存当前进程内成功完成的对话轮次。
type Conversation struct {
	messages []llm.Message
}

func (c *Conversation) AddUser(text string) {
	c.messages = append(c.messages, llm.Message{Role: "user", Content: text})
}

func (c *Conversation) AddAssistant(text string) {
	c.messages = append(c.messages, llm.Message{Role: "assistant", Content: text})
}

func (c *Conversation) Append(messages ...llm.Message) {
	for _, message := range messages {
		c.messages = append(c.messages, cloneMessage(message))
	}
}

// Messages 返回历史副本。
func (c *Conversation) Messages() []llm.Message {
	messages := make([]llm.Message, len(c.messages))
	for index, message := range c.messages {
		messages[index] = cloneMessage(message)
	}
	return messages
}

func cloneMessage(message llm.Message) llm.Message {
	cloned := message
	cloned.Reasoning = append([]llm.ReasoningBlock(nil), message.Reasoning...)
	cloned.ToolResults = append([]llm.ToolResult(nil), message.ToolResults...)
	cloned.ToolCalls = make([]llm.ToolCall, len(message.ToolCalls))
	for index, call := range message.ToolCalls {
		cloned.ToolCalls[index] = call
		cloned.ToolCalls[index].Arguments = append([]byte(nil), call.Arguments...)
	}
	return cloned
}
