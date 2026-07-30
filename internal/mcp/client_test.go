package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"
)

type fakeTransport struct {
	incoming chan Message
	sent     chan Message
	close    sync.Once
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{
		incoming: make(chan Message, 32),
		sent:     make(chan Message, 32),
	}
}

func (t *fakeTransport) Send(_ context.Context, message Message) error {
	t.sent <- message
	return nil
}

func (t *fakeTransport) Incoming() <-chan Message {
	return t.incoming
}

func (t *fakeTransport) Close() error {
	t.close.Do(func() { close(t.incoming) })
	return nil
}

func TestClientMatchesConcurrentResponsesByID(t *testing.T) {
	transport := newFakeTransport()
	client, err := NewClient(transport, Implementation{Name: "test", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	results := make(chan string, 2)
	for _, label := range []string{"first", "second"} {
		label := label
		go func() {
			var result struct {
				Value string `json:"value"`
			}
			err := client.Request(context.Background(), "echo", map[string]string{
				"value": label,
			}, &result)
			if err != nil {
				results <- "error:" + err.Error()
				return
			}
			results <- result.Value
		}()
	}
	first := <-transport.sent
	second := <-transport.sent
	transport.incoming <- rpcResult(second.ID, map[string]string{"value": "second"})
	transport.incoming <- rpcResult(first.ID, map[string]string{"value": "first"})

	got := map[string]bool{<-results: true, <-results: true}
	if !got["first"] || !got["second"] {
		t.Fatalf("乱序匹配结果 = %#v", got)
	}
}

func TestClientLifecyclePaginationCallAndServerRequests(t *testing.T) {
	transport := newFakeTransport()
	client, err := NewClient(transport, Implementation{Name: "mewcode", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	serverDone := make(chan error, 1)
	go func() {
		initialize := <-transport.sent
		if initialize.Method != "initialize" {
			serverDone <- fmt.Errorf("首个方法 = %s", initialize.Method)
			return
		}
		transport.incoming <- rpcResult(initialize.ID, map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "fake", "version": "1"},
		})
		initialized := <-transport.sent
		if initialized.Method != "notifications/initialized" || hasID(initialized.ID) {
			serverDone <- fmt.Errorf("initialized 消息非法: %#v", initialized)
			return
		}
		listOne := <-transport.sent
		transport.incoming <- rpcResult(listOne.ID, map[string]any{
			"tools": []map[string]any{{
				"name": "one", "description": "first",
				"inputSchema": map[string]any{"type": "object"},
			}},
			"nextCursor": "page-2",
		})
		listTwo := <-transport.sent
		var params map[string]any
		_ = json.Unmarshal(listTwo.Params, &params)
		if params["cursor"] != "page-2" {
			serverDone <- fmt.Errorf("第二页 cursor = %#v", params["cursor"])
			return
		}
		transport.incoming <- rpcResult(listTwo.ID, map[string]any{
			"tools": []map[string]any{{
				"name": "two", "inputSchema": map[string]any{"type": "object"},
			}},
		})
		call := <-transport.sent
		transport.incoming <- Message{
			JSONRPC: "2.0",
			ID:      json.RawMessage(`"server-ping"`),
			Method:  "ping",
		}
		transport.incoming <- rpcResult(call.ID, map[string]any{
			"content": []map[string]string{{"type": "text", "text": "ok"}},
		})
		pingResponse := <-transport.sent
		if string(pingResponse.ID) != `"server-ping"` ||
			string(pingResponse.Result) != "{}" {
			serverDone <- fmt.Errorf("ping response = %#v", pingResponse)
			return
		}
		serverDone <- nil
	}()

	if _, err := client.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	tools, err := client.ListTools(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 || tools[0].Name != "one" || tools[1].Name != "two" {
		t.Fatalf("tools = %#v", tools)
	}
	result, err := client.CallTool(context.Background(), "two", json.RawMessage(`{"x":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Content) != 1 || result.Content[0].Text != "ok" {
		t.Fatalf("call result = %#v", result)
	}
	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("等待 fake server 超时")
	}
}

func TestClientRejectsUnsupportedNegotiatedVersion(t *testing.T) {
	transport := newFakeTransport()
	client, err := NewClient(transport, Implementation{Name: "test", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	go func() {
		request := <-transport.sent
		transport.incoming <- rpcResult(request.ID, map[string]any{
			"protocolVersion": "2099-01-01",
			"capabilities":    map[string]any{},
			"serverInfo":      map[string]string{"name": "future", "version": "1"},
		})
	}()
	if _, err := client.Initialize(context.Background()); err == nil {
		t.Fatal("不支持的协议版本未被拒绝")
	}
}

func TestClientReturnsRPCErrorAndCleansCancelledPending(t *testing.T) {
	t.Run("RPC error", func(t *testing.T) {
		transport := newFakeTransport()
		client, err := NewClient(transport, Implementation{Name: "test", Version: "1"})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = client.Close() }()
		go func() {
			request := <-transport.sent
			transport.incoming <- Message{
				JSONRPC: "2.0",
				ID:      request.ID,
				Error:   &RPCError{Code: -32602, Message: "bad params"},
			}
		}()
		err = client.Request(context.Background(), "bad", map[string]any{}, &struct{}{})
		var rpcErr *RPCError
		if !errors.As(err, &rpcErr) || rpcErr.Code != -32602 {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("cancel", func(t *testing.T) {
		transport := newFakeTransport()
		client, err := NewClient(transport, Implementation{Name: "test", Version: "1"})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = client.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		err = client.Request(ctx, "slow", map[string]any{}, &struct{}{})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v", err)
		}
		first := <-transport.sent
		second := <-transport.sent
		if first.Method != "slow" || second.Method != "notifications/cancelled" {
			t.Fatalf("sent = %#v, %#v", first, second)
		}
		client.mu.Lock()
		pending := len(client.pending)
		client.mu.Unlock()
		if pending != 0 {
			t.Fatalf("pending = %d", pending)
		}
	})
}

func rpcResult(id json.RawMessage, result any) Message {
	data, err := json.Marshal(result)
	if err != nil {
		panic(err)
	}
	return Message{JSONRPC: "2.0", ID: id, Result: data}
}

func numericID(id json.RawMessage) int64 {
	value, _ := strconv.ParseInt(string(id), 10, 64)
	return value
}
