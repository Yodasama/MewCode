package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type pendingResponse struct {
	message Message
	err     error
}

// Client 实现 JSON-RPC 异步请求匹配和 MCP 生命周期。
type Client struct {
	transport Transport
	info      Implementation

	nextID         atomic.Int64
	initMu         sync.Mutex
	initGeneration atomic.Uint64
	mu             sync.Mutex
	pending        map[string]chan pendingResponse
	closed         bool
	done           chan struct{}
}

func NewClient(transport Transport, info Implementation) (*Client, error) {
	if transport == nil {
		return nil, fmt.Errorf("MCP transport 不能为空")
	}
	if info.Name == "" || info.Version == "" {
		return nil, fmt.Errorf("MCP clientInfo 不完整")
	}
	client := &Client{
		transport: transport,
		info:      info,
		pending:   make(map[string]chan pendingResponse),
		done:      make(chan struct{}),
	}
	go client.readLoop()
	return client, nil
}

func (c *Client) Initialize(ctx context.Context) (InitializeResult, error) {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	result, err := c.initializeLocked(ctx)
	if err == nil {
		c.initGeneration.Add(1)
	}
	return result, err
}

func (c *Client) initializeLocked(ctx context.Context) (InitializeResult, error) {
	var result InitializeResult
	err := c.request(ctx, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      c.info,
	}, &result, false)
	if err != nil {
		return InitializeResult{}, fmt.Errorf("MCP initialize 失败: %w", err)
	}
	if !supportedProtocolVersions[result.ProtocolVersion] {
		return InitializeResult{}, fmt.Errorf(
			"MCP server 返回不支持的协议版本 %q", result.ProtocolVersion,
		)
	}
	if transport, ok := c.transport.(initializedTransport); ok {
		transport.SetProtocolVersion(result.ProtocolVersion)
	}
	if err := c.Notify(ctx, "notifications/initialized", nil); err != nil {
		return InitializeResult{}, fmt.Errorf("发送 MCP initialized 通知失败: %w", err)
	}
	if transport, ok := c.transport.(initializedTransport); ok {
		transport.StartListening()
	}
	return result, nil
}

func (c *Client) ListTools(ctx context.Context) ([]ToolDefinition, error) {
	var tools []ToolDefinition
	cursor := ""
	seen := make(map[string]bool)
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page ListToolsResult
		if err := c.Request(ctx, "tools/list", params, &page); err != nil {
			return nil, fmt.Errorf("MCP tools/list 失败: %w", err)
		}
		tools = append(tools, page.Tools...)
		if page.NextCursor == "" {
			return tools, nil
		}
		if seen[page.NextCursor] {
			return nil, fmt.Errorf("MCP tools/list 返回重复 cursor %q", page.NextCursor)
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
}

func (c *Client) CallTool(
	ctx context.Context,
	name string,
	arguments json.RawMessage,
) (CallToolResult, error) {
	if name == "" {
		return CallToolResult{}, fmt.Errorf("MCP tool name 不能为空")
	}
	if len(arguments) == 0 {
		arguments = json.RawMessage(`{}`)
	}
	var result CallToolResult
	if err := c.Request(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	}, &result); err != nil {
		return CallToolResult{}, fmt.Errorf("MCP tools/call %q 失败: %w", name, err)
	}
	return result, nil
}

func (c *Client) Request(
	ctx context.Context,
	method string,
	params any,
	result any,
) error {
	return c.request(ctx, method, params, result, true)
}

func (c *Client) request(
	ctx context.Context,
	method string,
	params any,
	result any,
	retrySession bool,
) error {
	if ctx == nil {
		return fmt.Errorf("MCP request context 不能为空")
	}
	id := c.nextID.Add(1)
	idRaw := json.RawMessage(strconv.FormatInt(id, 10))
	paramsRaw, err := marshalParams(params)
	if err != nil {
		return err
	}
	response := make(chan pendingResponse, 1)
	key := string(idRaw)
	generation := c.initGeneration.Load()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("MCP client 已关闭")
	}
	c.pending[key] = response
	c.mu.Unlock()

	message := Message{
		JSONRPC: "2.0",
		ID:      idRaw,
		Method:  method,
		Params:  paramsRaw,
	}
	if err := c.transport.Send(ctx, message); err != nil {
		c.removePending(key)
		if ctx.Err() != nil {
			c.notifyCancellation(id, ctx.Err())
			return ctx.Err()
		}
		if retrySession && errors.Is(err, ErrSessionExpired) && method != "initialize" {
			if initializeErr := c.reinitialize(ctx, generation); initializeErr != nil {
				return fmt.Errorf("恢复 MCP HTTP session 失败: %w", initializeErr)
			}
			return c.request(ctx, method, params, result, false)
		}
		return err
	}
	select {
	case received := <-response:
		if received.err != nil {
			return received.err
		}
		if received.message.Error != nil {
			return received.message.Error
		}
		if result == nil {
			return nil
		}
		if len(received.message.Result) == 0 {
			return fmt.Errorf("MCP response %s 缺少 result", key)
		}
		if err := json.Unmarshal(received.message.Result, result); err != nil {
			return fmt.Errorf("解析 MCP response %s 失败: %w", key, err)
		}
		return nil
	case <-ctx.Done():
		c.removePending(key)
		c.notifyCancellation(id, ctx.Err())
		return ctx.Err()
	case <-c.done:
		c.removePending(key)
		return errors.New("MCP client 已关闭")
	}
}

func (c *Client) notifyCancellation(id int64, reason error) {
	cancelCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = c.Notify(cancelCtx, "notifications/cancelled", map[string]any{
		"requestId": id,
		"reason":    reason.Error(),
	})
}

func (c *Client) reinitialize(ctx context.Context, generation uint64) error {
	c.initMu.Lock()
	defer c.initMu.Unlock()
	if c.initGeneration.Load() != generation {
		return nil
	}
	if _, err := c.initializeLocked(ctx); err != nil {
		return err
	}
	c.initGeneration.Add(1)
	return nil
}

func (c *Client) Notify(ctx context.Context, method string, params any) error {
	paramsRaw, err := marshalParams(params)
	if err != nil {
		return err
	}
	return c.transport.Send(ctx, Message{
		JSONRPC: "2.0",
		Method:  method,
		Params:  paramsRaw,
	})
}

func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	close(c.done)
	pending := c.pending
	c.pending = make(map[string]chan pendingResponse)
	c.mu.Unlock()
	for _, response := range pending {
		response <- pendingResponse{err: errors.New("MCP client 已关闭")}
	}
	return c.transport.Close()
}

func (c *Client) readLoop() {
	for {
		select {
		case message, ok := <-c.transport.Incoming():
			if !ok {
				_ = c.Close()
				return
			}
			c.handleIncoming(message)
		case <-c.done:
			return
		}
	}
}

func (c *Client) handleIncoming(message Message) {
	if message.JSONRPC != "2.0" {
		return
	}
	if isResponse(message) {
		key := string(message.ID)
		c.mu.Lock()
		response := c.pending[key]
		delete(c.pending, key)
		c.mu.Unlock()
		if response != nil {
			response <- pendingResponse{message: message}
		}
		return
	}
	if isRequest(message) {
		go c.respondToServerRequest(message)
	}
	// 当前未声明 logging、roots、sampling 或 elicitation capability；
	// 相应 notification 无需回复，未知 notification 也按 JSON-RPC 语义忽略。
}

func (c *Client) respondToServerRequest(request Message) {
	response := Message{JSONRPC: "2.0", ID: request.ID}
	if request.Method == "ping" {
		response.Result = json.RawMessage(`{}`)
	} else {
		response.Error = &RPCError{
			Code:    -32601,
			Message: "Method not found",
		}
	}
	_ = c.transport.Send(context.Background(), response)
}

func (c *Client) removePending(key string) {
	c.mu.Lock()
	delete(c.pending, key)
	c.mu.Unlock()
}

func marshalParams(params any) (json.RawMessage, error) {
	if params == nil {
		return nil, nil
	}
	if raw, ok := params.(json.RawMessage); ok {
		return raw, nil
	}
	value, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("编码 MCP params 失败: %w", err)
	}
	return value, nil
}
