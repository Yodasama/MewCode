# ch07 MCP 客户端与远端工具集成验收清单

> 状态：`[ ]` 未执行，`[x]` 通过，`[!]` 失败，`[-]` 外部阻塞。

## A. 配置

- [x] A1：`mcp_servers` 支持多个具名 server。
- [x] A2：stdio 支持 command、args、env、timeout。
- [x] A3：Streamable HTTP 支持 URL、headers、timeout。
- [x] A4：transport 专属字段混用和未知字段启动失败。
- [x] A5：timeout 使用合法正 duration，缺省为 30s。
- [x] A6：global/project 按名称合并，同名 project 覆盖。
- [x] A7：`${ENV_VAR}` 正确展开，缺失变量不泄露值且只禁用对应 server。

## B. JSON-RPC 和生命周期

- [x] B1：所有消息使用 `jsonrpc: "2.0"`。
- [x] B2：并发请求 ID 唯一，乱序 response 正确关联。
- [x] B3：RPC error 保留 code 和 message。
- [x] B4：首个协议操作是 initialize。
- [x] B5：成功后发送 notifications/initialized。
- [x] B6：不支持的协商版本关闭对应 server。
- [x] B7：tools/list 跟随 nextCursor，重复 cursor 失败。
- [x] B8：tools/call 使用远端原始名称和 JSON arguments。
- [x] B9：server ping 得到空 result。
- [x] B10：未知反向 request 得到 -32601，notification 不回包。
- [x] B11：请求取消清理 pending 并尽力发送 cancellation。

## C. stdio

- [x] C1：client 启动配置的 server 子进程。
- [x] C2：stdin/stdout 使用一行一条 UTF-8 JSON-RPC。
- [x] C3：并发写不会交叉。
- [x] C4：stderr 日志不被当作协议消息。
- [x] C5：非法 stdout、EOF 或子进程退出会终止 client。
- [x] C6：多个工具调用复用同一子进程。
- [x] C7：关闭 stdin 后等待退出，超时会终止进程。

## D. Streamable HTTP

- [x] D1：每条 client 消息使用 POST。
- [x] D2：Accept 同时声明 application/json 和 text/event-stream。
- [x] D3：notification/response 接受 202。
- [x] D4：request 同时解析 JSON 和 SSE response。
- [x] D5：后续请求携带 MCP-Session-Id 和 MCP-Protocol-Version。
- [x] D6：GET 405 被视为不支持独立 listener，而非 server 故障。
- [x] D7：SSE 支持 data、id、retry 和 Last-Event-ID resume。
- [x] D8：带 session 的 404 触发重新握手并单次重试。
- [x] D9：关闭有 session 的 client 时发送 DELETE。
- [x] D10：未知 Content-Type、非 2xx 和超大 body 明确失败。

## E. Tool adapter 和 Registry

- [x] E1：公开名称为 `mcp__server__tool` namespace。
- [x] E2：非法字符规范化，超长名称使用稳定 hash 且不超过 64 字符。
- [x] E3：description 标注 MCP server 来源。
- [x] E4：inputSchema 原样提供给 Agent Provider。
- [x] E5：纯文本结果按顺序合并。
- [x] E6：structured/multimodal 结果保留为 JSON。
- [x] E7：isError 转为工具错误。
- [x] E8：结果超过 1 MiB 时安全截断。
- [x] E9：冲突或非法 schema 不留下半注册工具。
- [x] E10：`search_tools` 能发现并激活 MCP 工具。

## F. 缓存、权限和故障隔离

- [x] F1：每个成功 server 只建立一个缓存 Client。
- [x] F2：工具 Execute 不重新握手或发现。
- [x] F3：单个 server 失败不影响内置工具和其他 server。
- [x] F4：banner 展示每个 server 的连接状态和工具数。
- [x] F5：MCP 工具按 write 风险处理。
- [x] F6：default/strict 需要 HITL，permissive 默认放行。
- [x] F7：plan-only 拒绝 MCP 工具。
- [x] F8：session/project/global 可记住精确 MCP 工具授权。
- [x] F9：远端 annotations 不降低权限。
- [x] F10：配置 timeout 同时控制握手、发现和后续调用。
- [x] F11：退出关闭所有 Client、HTTP stream 和 stdio 子进程。

## G. 自动化和回归

- [x] G1：`gofmt -l .` 无输出。
- [x] G2：`go test ./internal/mcp -race -count=1` 通过。
- [x] G3：`go test ./internal/config ./internal/tool ./internal/permission -race -count=1` 通过。
- [x] G4：`go test ./... -race -count=1` 通过。
- [x] G5：`go build ./...` 通过。
- [x] G6：没有读取、修改或提交真实 `.mewcode/config.yaml`、token 或密钥。
- [x] G7：diff 仅包含 ch07 相关实现、测试、示例和文档。

## H. tmux 端到端

- [x] H1：tmux 中启动本地 MCP stdio mock server 与 MewCode。
- [x] H2：banner 显示 server connected 和发现工具数。
- [x] H3：真实对话先通过 search_tools 找到 MCP 工具。
- [x] H4：default 权限模式展示 MCP 工具审批。
- [x] H5：批准后 server 收到 tools/call，模型正确引用远端结果。
- [x] H6：第二次调用复用同一 server 进程/会话。
- [x] H7：MewCode 退出后 mock server 同步退出，无残留进程。

## 验收记录

- 日期：2026-07-30
- Go 版本：`go1.26.5 darwin/arm64`
- 分支：`chapter/ch07`
- 协议：MCP `2025-11-25`
- 自动化：`go test ./... -race -count=1`、`go vet ./...`、
  `go build ./...`、`gofmt -l .` 全部通过。
- tmux 会话：`mewcode-ch07-e2e`、`mewcode-ch07-mock`，验收后均已清理。
- Provider：本地 OpenAI-compatible SSE mock，无真实 API key。
- MCP：本地 stdio mock，公开工具 `mcp__local__echo`。
- 结果：banner 显示 `local connected (1 tools)`；第一轮经
  `search_tools` 激活工具并出现 default HITL，选择 session 授权后返回
  `MCP-E2E: hello`；第二轮无重复审批。server 日志确认两次调用均由
  PID `11563` 完成，退出记录为 `EXIT pid=11563 calls=2`。
- 清理：临时配置、mock 源码、二进制、日志和 `/private/tmp` 工作目录均已删除；
  用户已有 `docs/plan/`、`hello.txt`、`note.txt` 未修改。
