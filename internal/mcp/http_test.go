package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStreamableHTTPJSONSSESessionAndReverseRequest(t *testing.T) {
	var mu sync.Mutex
	var initialized bool
	var deleted bool
	var pingResponse bool
	httpClient := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method == http.MethodGet {
			return testHTTPResponse(http.StatusMethodNotAllowed, "", ""), nil
		}
		if request.Method == http.MethodDelete {
			if request.Header.Get("MCP-Session-Id") == "session-1" {
				mu.Lock()
				deleted = true
				mu.Unlock()
			}
			return testHTTPResponse(http.StatusNoContent, "", ""), nil
		}
		var message Message
		if err := json.NewDecoder(request.Body).Decode(&message); err != nil {
			return nil, err
		}
		if message.Method != "initialize" {
			if request.Header.Get("MCP-Session-Id") != "session-1" ||
				request.Header.Get("MCP-Protocol-Version") != ProtocolVersion {
				return testHTTPResponse(http.StatusBadRequest, "text/plain", "missing MCP headers"), nil
			}
		}
		switch message.Method {
		case "initialize":
			response := testHTTPResponse(http.StatusOK, "application/json", mustJSON(rpcResult(message.ID, map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]string{"name": "http", "version": "1"},
			})))
			response.Header.Set("MCP-Session-Id", "session-1")
			return response, nil
		case "notifications/initialized":
			mu.Lock()
			initialized = true
			mu.Unlock()
			return testHTTPResponse(http.StatusAccepted, "", ""), nil
		case "tools/list":
			body := fmt.Sprintf("id: event-1\ndata: %s\n\n", mustJSON(Message{
				JSONRPC: "2.0",
				ID:      json.RawMessage(`"reverse-1"`),
				Method:  "ping",
			}))
			body += fmt.Sprintf("data: %s\n\n", mustJSON(rpcResult(message.ID, map[string]any{
				"tools": []map[string]any{{
					"name": "remote", "description": "remote tool",
					"inputSchema": map[string]any{"type": "object"},
				}},
			})))
			return testHTTPResponse(http.StatusOK, "text/event-stream", body), nil
		case "tools/call":
			return testHTTPResponse(http.StatusOK, "application/json", mustJSON(rpcResult(message.ID, map[string]any{
				"content": []map[string]string{{"type": "text", "text": "remote-ok"}},
			}))), nil
		case "":
			if string(message.ID) == `"reverse-1"` && string(message.Result) == "{}" {
				mu.Lock()
				pingResponse = true
				mu.Unlock()
			}
			return testHTTPResponse(http.StatusAccepted, "", ""), nil
		default:
			return testHTTPResponse(http.StatusBadRequest, "text/plain", "unexpected method"), nil
		}
	})}

	transport, err := NewHTTPTransport(context.Background(), HTTPOptions{
		URL:    "https://example.test/mcp",
		Client: httpClient,
		Headers: map[string]string{
			"Authorization": "Bearer test-placeholder",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(transport, Implementation{Name: "test", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := client.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 1 || tools[0].Name != "remote" {
		t.Fatalf("tools = %#v", tools)
	}
	result, err := client.CallTool(ctx, "remote", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if result.Content[0].Text != "remote-ok" {
		t.Fatalf("result = %#v", result)
	}
	deadline := time.Now().Add(time.Second)
	for {
		mu.Lock()
		ready := initialized && pingResponse
		mu.Unlock()
		if ready || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !initialized || !pingResponse || !deleted {
		t.Fatalf(
			"initialized=%v pingResponse=%v deleted=%v",
			initialized, pingResponse, deleted,
		)
	}
}

func TestHTTPTransportRejectsUnexpectedContentType(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return testHTTPResponse(http.StatusOK, "text/plain", "not MCP"), nil
	})}
	transport, err := NewHTTPTransport(context.Background(), HTTPOptions{
		URL: "https://example.test/mcp", Client: client,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transport.Close() }()
	err = transport.Send(context.Background(), Message{
		JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "test",
	})
	if err == nil || !strings.Contains(err.Error(), "Content-Type") {
		t.Fatalf("Send() error = %v", err)
	}
}

func TestHTTPTransportResumesPostSSEByEventID(t *testing.T) {
	var resumed bool
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method == http.MethodPost {
			return testHTTPResponse(
				http.StatusOK,
				"text/event-stream",
				"id: cursor-1\nretry: 1\ndata:\n\n",
			), nil
		}
		if request.Header.Get("Last-Event-ID") != "cursor-1" {
			return testHTTPResponse(http.StatusBadRequest, "text/plain", "missing cursor"), nil
		}
		resumed = true
		return testHTTPResponse(
			http.StatusOK,
			"text/event-stream",
			`data: {"jsonrpc":"2.0","id":1,"result":{"ok":true}}`+"\n\n",
		), nil
	})}
	transport, err := NewHTTPTransport(context.Background(), HTTPOptions{
		URL: "https://example.test/mcp", Client: client,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transport.Close() }()
	if err := transport.Send(context.Background(), Message{
		JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if !resumed {
		t.Fatal("未使用 Last-Event-ID 恢复 SSE")
	}
	select {
	case message := <-transport.Incoming():
		if string(message.ID) != "1" {
			t.Fatalf("message = %#v", message)
		}
	case <-time.After(time.Second):
		t.Fatal("未收到恢复后的 response")
	}
}

func TestClientReinitializesExpiredHTTPSession(t *testing.T) {
	var mu sync.Mutex
	sessionNumber := 0
	callAttempts := 0
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method == http.MethodGet {
			return testHTTPResponse(http.StatusMethodNotAllowed, "", ""), nil
		}
		if request.Method == http.MethodDelete {
			return testHTTPResponse(http.StatusNoContent, "", ""), nil
		}
		var message Message
		if err := json.NewDecoder(request.Body).Decode(&message); err != nil {
			return nil, err
		}
		switch message.Method {
		case "initialize":
			mu.Lock()
			sessionNumber++
			current := sessionNumber
			mu.Unlock()
			response := testHTTPResponse(http.StatusOK, "application/json", mustJSON(rpcResult(
				message.ID,
				map[string]any{
					"protocolVersion": ProtocolVersion,
					"capabilities":    map[string]any{},
					"serverInfo":      map[string]string{"name": "test", "version": "1"},
				},
			)))
			response.Header.Set("MCP-Session-Id", fmt.Sprintf("session-%d", current))
			return response, nil
		case "notifications/initialized":
			return testHTTPResponse(http.StatusAccepted, "", ""), nil
		case "test":
			mu.Lock()
			callAttempts++
			attempt := callAttempts
			mu.Unlock()
			if attempt == 1 {
				return testHTTPResponse(http.StatusNotFound, "text/plain", "expired"), nil
			}
			return testHTTPResponse(http.StatusOK, "application/json", mustJSON(rpcResult(
				message.ID, map[string]bool{"ok": true},
			))), nil
		default:
			return testHTTPResponse(http.StatusAccepted, "", ""), nil
		}
	})}
	transport, err := NewHTTPTransport(context.Background(), HTTPOptions{
		URL: "https://example.test/mcp", Client: client,
	})
	if err != nil {
		t.Fatal(err)
	}
	mcpClient, err := NewClient(transport, Implementation{Name: "test", Version: "1"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mcpClient.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := mcpClient.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	var result map[string]bool
	if err := mcpClient.Request(ctx, "test", map[string]any{}, &result); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sessionNumber != 2 || callAttempts != 2 || !result["ok"] {
		t.Fatalf(
			"sessions=%d attempts=%d result=%#v",
			sessionNumber, callAttempts, result,
		)
	}
}

func mustJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(data)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func testHTTPResponse(status int, contentType, body string) *http.Response {
	header := make(http.Header)
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
