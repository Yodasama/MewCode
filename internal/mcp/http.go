package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var ErrSessionExpired = errors.New("MCP HTTP session 已失效")

type HTTPOptions struct {
	URL     string
	Headers map[string]string
	Client  *http.Client
}

// HTTPTransport 实现 MCP Streamable HTTP，而不是旧版 HTTP+SSE transport。
type HTTPTransport struct {
	url     string
	headers map[string]string
	client  *http.Client
	ctx     context.Context
	cancel  context.CancelFunc

	mu              sync.RWMutex
	sessionID       string
	protocolVersion string
	closed          bool
	listening       bool
	listenCancel    context.CancelFunc
	listenSequence  uint64
	incoming        chan Message
	wg              sync.WaitGroup
}

func NewHTTPTransport(ctx context.Context, options HTTPOptions) (*HTTPTransport, error) {
	if ctx == nil {
		return nil, fmt.Errorf("HTTP context 不能为空")
	}
	if options.URL == "" {
		return nil, fmt.Errorf("MCP HTTP URL 不能为空")
	}
	client := options.Client
	if client == nil {
		client = &http.Client{}
	}
	transportCtx, cancel := context.WithCancel(ctx)
	return &HTTPTransport{
		url:      options.URL,
		headers:  cloneStrings(options.Headers),
		client:   client,
		ctx:      transportCtx,
		cancel:   cancel,
		incoming: make(chan Message, 64),
	}, nil
}

func (t *HTTPTransport) Send(ctx context.Context, message Message) error {
	if ctx == nil {
		return fmt.Errorf("HTTP send context 不能为空")
	}
	if !t.beginOperation() {
		return fmt.Errorf("MCP HTTP transport 已关闭")
	}
	defer t.wg.Done()

	data, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("编码 MCP HTTP 消息失败: %w", err)
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, t.url, bytes.NewReader(data),
	)
	if err != nil {
		return fmt.Errorf("创建 MCP HTTP request 失败: %w", err)
	}
	sessionUsed := t.applyHeaders(request, "application/json, text/event-stream")
	request.Header.Set("Content-Type", "application/json")
	response, err := t.client.Do(request)
	if err != nil {
		return fmt.Errorf("发送 MCP HTTP request 失败: %w", err)
	}
	defer response.Body.Close()
	t.captureSession(response.Header)
	if response.StatusCode == http.StatusNotFound && sessionUsed != "" {
		t.clearSession(sessionUsed)
		return ErrSessionExpired
	}
	if response.StatusCode == http.StatusAccepted {
		return nil
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return httpStatusError(response)
	}
	found, lastEventID, retry, err := t.consumeResponse(response, message.ID)
	if err != nil {
		return err
	}
	if hasID(message.ID) && !found && lastEventID != "" {
		return t.resumeSSE(ctx, message.ID, lastEventID, retry)
	}
	if hasID(message.ID) && !found {
		return fmt.Errorf("MCP HTTP response 未包含 request id %s", message.ID)
	}
	return nil
}

func (t *HTTPTransport) Incoming() <-chan Message {
	return t.incoming
}

func (t *HTTPTransport) SetProtocolVersion(version string) {
	t.mu.Lock()
	t.protocolVersion = version
	t.mu.Unlock()
}

func (t *HTTPTransport) StartListening() {
	t.mu.Lock()
	if t.closed || t.listening {
		t.mu.Unlock()
		return
	}
	listenCtx, cancel := context.WithCancel(t.ctx)
	t.listening = true
	t.listenCancel = cancel
	t.listenSequence++
	sequence := t.listenSequence
	t.wg.Add(1)
	t.mu.Unlock()
	go func() {
		defer t.wg.Done()
		defer func() {
			t.mu.Lock()
			if t.listenSequence == sequence {
				t.listening = false
				t.listenCancel = nil
			}
			t.mu.Unlock()
		}()
		t.listenLoop(listenCtx)
	}()
}

func (t *HTTPTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	sessionID := t.sessionID
	protocolVersion := t.protocolVersion
	if t.listenCancel != nil {
		t.listenCancel()
	}
	t.mu.Unlock()

	if sessionID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		request, err := http.NewRequestWithContext(ctx, http.MethodDelete, t.url, nil)
		if err == nil {
			for key, value := range t.headers {
				request.Header.Set(key, value)
			}
			request.Header.Set("MCP-Session-Id", sessionID)
			if protocolVersion != "" {
				request.Header.Set("MCP-Protocol-Version", protocolVersion)
			}
			response, requestErr := t.client.Do(request)
			if requestErr == nil {
				_ = response.Body.Close()
			}
		}
		cancel()
	}
	t.cancel()
	t.wg.Wait()
	close(t.incoming)
	return nil
}

func (t *HTTPTransport) listenLoop(ctx context.Context) {
	lastEventID := ""
	retry := time.Duration(0)
	for {
		if retry > 0 {
			if err := waitContext(ctx, retry); err != nil {
				return
			}
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, t.url, nil)
		if err != nil {
			return
		}
		sessionUsed := t.applyHeaders(request, "text/event-stream")
		if lastEventID != "" {
			request.Header.Set("Last-Event-ID", lastEventID)
		}
		response, err := t.client.Do(request)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		if response.StatusCode == http.StatusMethodNotAllowed {
			_ = response.Body.Close()
			return
		}
		if response.StatusCode == http.StatusNotFound && sessionUsed != "" {
			_ = response.Body.Close()
			t.clearSession(sessionUsed)
			return
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			_ = response.Body.Close()
			continue
		}
		_, eventID, nextRetry, consumeErr := t.consumeResponse(response, nil)
		_ = response.Body.Close()
		if eventID != "" {
			lastEventID = eventID
		}
		if nextRetry > 0 {
			retry = nextRetry
		} else {
			retry = time.Second
		}
		if consumeErr != nil && ctx.Err() != nil {
			return
		}
	}
}

func (t *HTTPTransport) resumeSSE(
	ctx context.Context,
	expectedID json.RawMessage,
	lastEventID string,
	retry time.Duration,
) error {
	if retry <= 0 {
		retry = time.Second
	}
	for {
		if err := waitContext(ctx, retry); err != nil {
			return err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, t.url, nil)
		if err != nil {
			return fmt.Errorf("创建 MCP SSE resume request 失败: %w", err)
		}
		sessionUsed := t.applyHeaders(request, "text/event-stream")
		request.Header.Set("Last-Event-ID", lastEventID)
		response, err := t.client.Do(request)
		if err != nil {
			return fmt.Errorf("恢复 MCP SSE 失败: %w", err)
		}
		if response.StatusCode == http.StatusNotFound && sessionUsed != "" {
			_ = response.Body.Close()
			t.clearSession(sessionUsed)
			return ErrSessionExpired
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			statusErr := httpStatusError(response)
			_ = response.Body.Close()
			return statusErr
		}
		found, eventID, nextRetry, consumeErr := t.consumeResponse(response, expectedID)
		_ = response.Body.Close()
		if consumeErr != nil {
			return consumeErr
		}
		if found {
			return nil
		}
		if eventID == "" {
			return fmt.Errorf("恢复的 MCP SSE 未包含 request id %s", expectedID)
		}
		lastEventID = eventID
		if nextRetry > 0 {
			retry = nextRetry
		}
	}
}

func (t *HTTPTransport) consumeResponse(
	response *http.Response,
	expectedID json.RawMessage,
) (bool, string, time.Duration, error) {
	contentType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil {
		return false, "", 0, fmt.Errorf("MCP HTTP Content-Type 非法: %w", err)
	}
	switch contentType {
	case "application/json":
		data, err := io.ReadAll(io.LimitReader(response.Body, maxMessageBytes+1))
		if err != nil {
			return false, "", 0, fmt.Errorf("读取 MCP JSON response 失败: %w", err)
		}
		if len(data) > maxMessageBytes {
			return false, "", 0, fmt.Errorf("MCP JSON response 超过大小上限")
		}
		found, err := t.dispatchJSON(data, expectedID)
		return found, "", 0, err
	case "text/event-stream":
		return t.consumeSSE(response.Body, expectedID)
	default:
		return false, "", 0, fmt.Errorf("MCP HTTP 不支持 Content-Type %q", contentType)
	}
}

func (t *HTTPTransport) consumeSSE(
	reader io.Reader,
	expectedID json.RawMessage,
) (bool, string, time.Duration, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxMessageBytes)
	var dataLines []string
	lastEventID := ""
	retry := time.Duration(0)
	found := false
	flush := func() error {
		if len(dataLines) == 0 {
			return nil
		}
		data := strings.Join(dataLines, "\n")
		dataLines = dataLines[:0]
		if data == "" {
			return nil
		}
		matched, err := t.dispatchJSON([]byte(data), expectedID)
		found = found || matched
		return err
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return found, lastEventID, retry, err
			}
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "data":
			dataLines = append(dataLines, value)
		case "id":
			lastEventID = value
		case "retry":
			milliseconds, err := strconv.Atoi(value)
			if err == nil && milliseconds >= 0 {
				retry = time.Duration(milliseconds) * time.Millisecond
			}
		}
	}
	if err := flush(); err != nil {
		return found, lastEventID, retry, err
	}
	if err := scanner.Err(); err != nil {
		return found, lastEventID, retry, fmt.Errorf("读取 MCP SSE 失败: %w", err)
	}
	return found, lastEventID, retry, nil
}

func (t *HTTPTransport) dispatchJSON(data []byte, expectedID json.RawMessage) (bool, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return false, nil
	}
	var messages []Message
	if data[0] == '[' {
		if err := json.Unmarshal(data, &messages); err != nil {
			return false, fmt.Errorf("解析 MCP JSON-RPC batch 失败: %w", err)
		}
	} else {
		var message Message
		if err := json.Unmarshal(data, &message); err != nil {
			return false, fmt.Errorf("解析 MCP JSON-RPC 消息失败: %w", err)
		}
		messages = []Message{message}
	}
	found := false
	for _, message := range messages {
		if message.JSONRPC != "2.0" {
			return false, fmt.Errorf("MCP 消息缺少 jsonrpc 2.0")
		}
		if hasID(expectedID) && string(message.ID) == string(expectedID) && isResponse(message) {
			found = true
		}
		select {
		case t.incoming <- message:
		case <-t.ctx.Done():
			return found, t.ctx.Err()
		}
	}
	return found, nil
}

func (t *HTTPTransport) applyHeaders(request *http.Request, accept string) string {
	t.mu.RLock()
	sessionID := t.sessionID
	protocolVersion := t.protocolVersion
	t.mu.RUnlock()
	for key, value := range t.headers {
		request.Header.Set(key, value)
	}
	request.Header.Set("Accept", accept)
	if sessionID != "" {
		request.Header.Set("MCP-Session-Id", sessionID)
	}
	if protocolVersion != "" {
		request.Header.Set("MCP-Protocol-Version", protocolVersion)
	}
	return sessionID
}

func (t *HTTPTransport) captureSession(header http.Header) {
	sessionID := header.Get("MCP-Session-Id")
	if sessionID == "" {
		return
	}
	for _, value := range []byte(sessionID) {
		if value < 0x21 || value > 0x7e {
			return
		}
	}
	t.mu.Lock()
	t.sessionID = sessionID
	t.mu.Unlock()
}

func (t *HTTPTransport) beginOperation() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return false
	}
	t.wg.Add(1)
	return true
}

func (t *HTTPTransport) clearSession(expected string) {
	t.mu.Lock()
	if t.sessionID != expected {
		t.mu.Unlock()
		return
	}
	if t.listenCancel != nil {
		t.listenCancel()
		t.listenCancel = nil
	}
	t.listenSequence++
	t.listening = false
	t.sessionID = ""
	t.protocolVersion = ""
	t.mu.Unlock()
}

func httpStatusError(response *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	message := strings.TrimSpace(string(data))
	if message == "" {
		message = response.Status
	}
	return fmt.Errorf("MCP HTTP %s: %s", response.Status, message)
}

func waitContext(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		duration = time.Second
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func cloneStrings(values map[string]string) map[string]string {
	cloned := make(map[string]string, len(values))
	for key, value := range values {
		cloned[key] = value
	}
	return cloned
}
