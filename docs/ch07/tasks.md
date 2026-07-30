# ch07 MCP 客户端与远端工具集成开发任务

## T1：MCP 配置和分层合并

- 增加 `mcp_servers` mapping 与 stdio/Streamable HTTP 专属字段。
- 校验名称、URL、transport、timeout、env/header key 和互斥字段。
- global/project 按名称合并，project 同名覆盖。
- `${ENV_VAR}` 在连接时展开，缺失变量隔离到单个 server。

**验证：**

```bash
go test ./internal/config ./internal/mcp -run 'TestLoadMCP|TestLoadLayeredMCP|TestExpand' -race -count=1
```

## T2：JSON-RPC 消息层

- 定义 request、response、notification 和 RPC error。
- 单调 ID、pending map、并发安全和乱序 response 匹配。
- context timeout 清理 pending 并发送 cancellation notification。
- 处理 server ping 和未知反向 request。

**验证：**

```bash
go test ./internal/mcp -run 'TestClient' -race -count=1
```

## T3：MCP 生命周期和工具协议

- initialize、版本协商、initialized notification。
- tools/list cursor 分页和重复 cursor 防护。
- tools/call 参数与 result 解析。
- 兼容稳定版与批准的较早协议版本。

**验证：**

```bash
go test ./internal/mcp -run 'TestClientLifecycle|TestClientRejects' -race -count=1
```

## T4：stdio transport

- 启动并缓存子进程。
- newline JSON-RPC framing、并发写锁、16 MiB 消息上限。
- 排空 stderr，处理非法 stdout 和进程退出。
- stdin → graceful wait → terminate 的关闭流程。

**验证：**

```bash
go test ./internal/mcp -run 'TestStdioTransport|TestMCPStdioHelperProcess' -race -count=1
```

## T5：Streamable HTTP transport

- POST JSON-RPC，处理 202、JSON 和 SSE response。
- GET SSE listener、session/protocol headers 和 DELETE shutdown。
- SSE event/data/id/retry 与 Last-Event-ID resume。
- 404 session expiry 后重新 initialize 并单次重试。
- 自定义 headers 和严格 Content-Type/status 检查。

**验证：**

```bash
go test ./internal/mcp -run 'TestStreamableHTTP|TestHTTPTransport|TestClientReinitializes' -race -count=1
```

## T6：远端 Tool adapter

- 公开名称 namespace、字符规范化、64 字符上限和稳定 hash。
- 转发 description、inputSchema、arguments 和远端原始名称。
- 格式化 text/structured/multimodal result，处理 isError。
- 限制输出为 1 MiB。

**验证：**

```bash
go test ./internal/mcp -run 'TestRemoteTool|TestPublicTool' -race -count=1
```

## T7：连接 Manager 与 Registry 接入

- 每个 server 连接、握手和发现一次。
- 注册前完成所有名称/schema 冲突检查。
- 成功 Client 缓存，失败 server 隔离。
- 退出按名称稳定关闭 Client。

**验证：**

```bash
go test ./internal/mcp -run 'TestManager' -race -count=1
```

## T8：权限和 timeout 接入

- MCP 工具按 write 风险处理。
- 权限规则允许 namespaced MCP 工具。
- session/project/global 精确授权可复用。
- 通过可选 `TimeoutTool` 向 Executor 提供 server timeout。

**验证：**

```bash
go test ./internal/permission ./internal/tool ./internal/mcp -run 'TestMCPTool|TestExecutor|TestRemoteTool' -race -count=1
```

## T9：main、banner 和示例配置

- 在内置工具之后、`search_tools` 之前连接并注册 MCP 工具。
- banner 展示 connected/unavailable 状态。
- TUI 结束后关闭 Manager。
- 更新安全占位符示例，不读取或提交真实配置。

**验证：**

```bash
go test ./cmd/mewcode ./internal/tui ./internal/prompt -count=1
```

## T10：全量回归与 tmux 验收

```bash
gofmt -l .
GOCACHE=/tmp/mewcode-go-cache go test ./... -race -count=1
GOCACHE=/tmp/mewcode-go-cache go build ./...
```

在 tmux 中启动本地 mock MCP server 和 MewCode，输入真实工具请求，逐项完成
`docs/ch07/checklist.md`。
