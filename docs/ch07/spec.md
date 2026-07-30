# ch07 MCP 客户端与远端工具集成需求规格

## 1. 背景

ch03 已建立统一 `Tool`、`Registry` 和 `Executor`，ch04–ch06 已补齐 Agent
调度、动态工具发现与权限边界，但工具仍全部由 MewCode 进程内实现。ch07
增加标准 MCP client，使外部 MCP server 暴露的工具可以复用现有调用链。

MCP 的消息信封遵循 JSON-RPC 2.0；MCP 在此基础上规定生命周期、能力协商、
工具方法与传输语义。本章按稳定协议版本 `2025-11-25` 发起协商，并兼容
`2025-06-18`、`2025-03-26` 返回版本。

规范依据：

- <https://modelcontextprotocol.io/specification/2025-11-25/basic/lifecycle>
- <https://modelcontextprotocol.io/specification/2025-11-25/basic/transports>
- <https://modelcontextprotocol.io/specification/2025-11-25/server/tools>

## 2. 目标

- 实现带唯一请求 ID、异步响应匹配、通知和反向请求处理的 JSON-RPC 2.0
  MCP client。
- 支持标准 stdio 与 Streamable HTTP transport。
- 完成 `initialize` → `notifications/initialized` → `tools/list` →
  `tools/call` 生命周期。
- 支持 `tools/list` cursor 分页。
- 将远端工具包装为现有 `tool.Tool`，注册后 Agent 无需区分本地与 MCP 工具。
- 每个 server 在进程生命周期内复用同一个已握手 Client 和底层连接或子进程。
- 在 global/project 配置中声明 server，支持命令、参数、URL、env、headers
  和 timeout。
- 单个 server 不可用时隔离失败，保留内置工具和其他 MCP server。

## 3. 非目标

- 不实现旧版 `2024-11-05` HTTP+SSE transport。
- 不实现 resources、prompts、roots、sampling、elicitation、tasks 或 OAuth
  授权流程。
- 不动态增删已注册工具；本章接收但忽略
  `notifications/tools/list_changed`，重启后重新发现。
- 不信任远端 `readOnlyHint`、`destructiveHint` 等 annotations 作为权限事实。
- 不允许 MCP server 扩大文件 Workspace 或 shell 硬安全边界；远端系统自身
  的隔离和认证由 server 负责。
- 不提供 TUI 图形化 server 管理或运行时新增配置。

## 4. 配置

配置位于既有项目 `.mewcode/config.yaml` 和全局
`~/.mewcode/config.yaml`：

```yaml
mcp_servers:
  local-tools:
    transport: stdio
    command: node
    args: ["./server.js"]
    env:
      API_TOKEN: "${LOCAL_MCP_TOKEN}"
    timeout: 30s

  remote-tools:
    transport: streamable_http
    url: https://example.com/mcp
    headers:
      Authorization: "Bearer ${REMOTE_MCP_TOKEN}"
    timeout: 45s
```

规则：

- `mcp_servers` 使用 server 名到配置的 mapping。
- 名称只能包含字母、数字、`_` 和 `-`。
- global 与 project 按名称合并；同名 server 由 project 完整覆盖。
- `stdio` 必须设置 `command`，可设置 `args`、`env`、`timeout`。
- `streamable_http` 必须设置合法的 `http/https url`，可设置 `headers`、
  `timeout`。
- `timeout` 使用 Go duration，省略时为 `30s`，显式值必须大于零。
- `env` 和 `headers` 中的 `${ENV_VAR}` 在启动时展开；变量缺失只使该 server
  不可用，不回显变量值。
- transport 专属字段不能混用，未知字段继续由 YAML strict decode 拒绝。

## 5. JSON-RPC 与生命周期

### 5.1 消息和并发

- 所有消息必须包含 `jsonrpc: "2.0"`。
- Client 请求使用进程内单调递增数值 ID。
- 发送前创建 pending channel；接收循环按原始 ID 关联 response，允许并发
  请求乱序完成。
- JSON-RPC error 转为包含 code/message 的 Go error。
- 请求 context 超时时删除 pending，并尽力发送
  `notifications/cancelled`。
- server 发起 `ping` request 时返回空 result；未声明能力的其他反向请求返回
  `-32601 Method not found`。
- 未知 notification 按 JSON-RPC 语义忽略，不发送 response。

### 5.2 初始化

严格顺序：

```text
initialize
  → 校验协商 protocolVersion
  → 设置 transport protocol version
  → notifications/initialized
  → tools/list（逐页）
  → 注册 adapter
```

Client capabilities 为空，表示本章不声明 roots、sampling、elicitation 或 tasks。
server 返回不支持的协议版本时关闭连接并将该 server 标记为不可用。

### 5.3 工具调用

- 发现使用 `tools/list`，跟随 `nextCursor` 直到为空；重复 cursor 视为协议错误。
- 调用使用 `tools/call`，参数包含远端原始 `name` 和 JSON `arguments`。
- 纯 text content 按顺序用换行连接。
- structured content、image、audio、resource 等非纯文本结果保留为 JSON。
- `isError: true` 转为工具执行错误。
- 送入模型的 MCP 工具输出最大 1 MiB，超出时追加
  `[output truncated]`。

## 6. stdio transport

- Client 启动配置的子进程。
- stdin/stdout 使用逐行 UTF-8 JSON-RPC，每行一条且 JSON 内不含原始换行。
- stdout 出现非法 JSON、关闭或进程退出时终止 transport。
- stderr 仅作为 server 日志排空，不把 stderr 内容误判为协议错误。
- 写 stdin 使用 mutex，保证并发请求不会交叉。
- 关闭顺序为关闭 stdin、等待退出、超时后取消/终止子进程。
- 同一 server 的工具调用始终复用同一子进程。

## 7. Streamable HTTP transport

- 每条 client 消息使用独立 HTTP POST。
- POST `Accept` 同时包含 `application/json` 和 `text/event-stream`。
- notification/response 接受 `202 Accepted`。
- request response 同时支持单个 JSON 对象和 SSE stream。
- 初始化响应返回 `MCP-Session-Id` 时，后续 POST/GET/DELETE 必须携带。
- 初始化后请求携带协商得到的 `MCP-Protocol-Version`。
- 启动可选 GET SSE listener；`405 Method Not Allowed` 表示 server 不支持。
- SSE 支持多行 data、event ID 和 retry；POST stream 在响应前断开时使用
  `Last-Event-ID` GET 恢复并遵守 retry。
- 带 session 的 POST 返回 404 时清除 session、重新 initialize，并只重试
  原请求一次；并发恢复由初始化 generation 合并。
- 关闭时取消 GET/SSE，并对有 session 的 endpoint 尽力发送 DELETE。
- HTTP body 解析上限为 16 MiB，拒绝未知 Content-Type 和非 2xx 状态。

## 8. 工具适配与注册

公开工具名格式：

```text
mcp__<server_name>__<sanitized_remote_tool_name>
```

- 非 `[A-Za-z0-9_-]` 字符替换为 `_`。
- 名称最多 64 字符；超长时截断并附加原始 server/tool 的稳定 hash。
- 规范化后冲突、与已注册工具冲突、空名称或非法 inputSchema 会使该 server
  整体不可用，不能留下引用已关闭 Client 的半注册工具。
- Description 增加 `[MCP <server>]` 来源前缀。
- InputSchema 原样提供给 Provider。
- adapter 持有缓存 Client，不在 `Execute` 时重新连接或重新发现。

## 9. 权限和 Agent 行为

- MCP 工具名加入权限规则合法名称范围。
- MCP 工具不属于内建 read allowlist，因此按 write 风险处理。
- `plan-only` 拒绝 MCP 工具调用。
- `default` 要求 HITL；`strict` 同样询问；`permissive` 默认放行。
- `y/s/p/g/n` 与本地工具一致，session/project/global 可保存精确 MCP 工具规则。
- 远端 annotations 仅作为未使用元数据保存，不能降低权限。
- MCP 调用仍经过 active tool 检查、权限规则、hook 和 Executor timeout。

## 10. 启动、故障隔离与关闭

- 配置语法或字段错误是启动错误。
- server 启动、网络、握手、版本、发现或 schema 错误只禁用该 server。
- 启动 banner 显示每个 server 的 connected/tool count 或 unavailable 原因。
- 成功 Client 由 Manager 按 server 名缓存。
- MewCode 退出时关闭全部 Client；关闭错误在 TUI 正常退出后返回。

## 11. 验收

- 自动化测试覆盖消息 ID 乱序、生命周期、分页、反向请求、stdio 子进程、
  HTTP JSON/SSE、session/version headers、SSE resume、session 恢复、adapter、
  配置合并、失败隔离、权限记忆、timeout 和关闭。
- 全量 `go test ./... -race -count=1`、`go build ./...` 与 `gofmt -l .`
  通过。
- tmux 使用本地 mock MCP stdio server 完成真实对话：模型发现 MCP 工具、
  请求权限、调用工具并在回复中使用结果；同时核对本清单。
