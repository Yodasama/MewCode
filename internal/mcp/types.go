package mcp

import (
	"context"
	"encoding/json"
	"fmt"
)

const (
	ProtocolVersion = "2025-11-25"
	maxMessageBytes = 16 << 20
)

var supportedProtocolVersions = map[string]bool{
	"2025-11-25": true,
	"2025-06-18": true,
	"2025-03-26": true,
}

// Message 是 MCP 使用的 JSON-RPC 2.0 消息信封。
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("MCP JSON-RPC error %d: %s", e.Code, e.Message)
}

// Transport 只负责消息收发；请求 ID 匹配和 MCP 生命周期由 Client 管理。
type Transport interface {
	Send(context.Context, Message) error
	Incoming() <-chan Message
	Close() error
}

type initializedTransport interface {
	SetProtocolVersion(string)
	StartListening()
}

type Implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type InitializeResult struct {
	ProtocolVersion string          `json:"protocolVersion"`
	Capabilities    json.RawMessage `json:"capabilities"`
	ServerInfo      Implementation  `json:"serverInfo"`
	Instructions    string          `json:"instructions,omitempty"`
}

type ToolDefinition struct {
	Name         string          `json:"name"`
	Title        string          `json:"title,omitempty"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Annotations  json.RawMessage `json:"annotations,omitempty"`
}

type ListToolsResult struct {
	Tools      []ToolDefinition `json:"tools"`
	NextCursor string           `json:"nextCursor,omitempty"`
}

type CallToolResult struct {
	Content           []Content       `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError,omitempty"`
}

type Content struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Data     string          `json:"data,omitempty"`
	MIMEType string          `json:"mimeType,omitempty"`
	Resource json.RawMessage `json:"resource,omitempty"`
	URI      string          `json:"uri,omitempty"`
	Name     string          `json:"name,omitempty"`
	Raw      json.RawMessage `json:"-"`
}

func (c *Content) UnmarshalJSON(data []byte) error {
	type alias Content
	var value alias
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*c = Content(value)
	c.Raw = append(c.Raw[:0], data...)
	return nil
}

func isRequest(message Message) bool {
	return message.Method != "" && hasID(message.ID)
}

func isResponse(message Message) bool {
	return message.Method == "" && hasID(message.ID)
}

func hasID(id json.RawMessage) bool {
	return len(id) > 0 && string(id) != "null"
}
