# ch03 工具运行时开发任务

> 模块路径：`mewcode`，主要新增包为 `internal/tool`。
>
> 执行原则：每项任务先编写能复现预期行为的失败测试，再完成最小实现，最后执行该任务的验证命令。

## 文件清单

| 操作 | 文件 | 职责 |
|---|---|---|
| 新建 | `internal/tool/tool.go` | `Tool`、`Result`、`ExecuteOptions` 与输入解析辅助 |
| 新建 | `internal/tool/errors.go` | `ToolError` 和稳定错误类别 |
| 新建 | `internal/tool/registry.go` | 并发安全工具注册表 |
| 新建 | `internal/tool/executor.go` | 工具分发、超时、取消和 panic 恢复 |
| 新建 | `internal/tool/workspace.go` | 路径边界、遍历和原子写入辅助 |
| 新建 | `internal/tool/builtins.go` | 六个内置工具的集中注册 |
| 新建 | `internal/tool/read_file.go` | `ReadFile` |
| 新建 | `internal/tool/glob.go` | `Glob` |
| 新建 | `internal/tool/grep.go` | `Grep` |
| 新建 | `internal/tool/write_file.go` | `WriteFile` |
| 新建 | `internal/tool/edit_file.go` | `EditFile` |
| 新建 | `internal/tool/bash.go` | `Bash` |
| 新建 | `internal/tool/*_test.go` | 单元测试和独立集成测试 |
| 修改 | `go.mod`、`go.sum` | 增加并锁定 `doublestar/v4` |

明确不修改 `cmd/mewcode`、`internal/llm`、`internal/tui`、`internal/conversation`、`internal/config` 和 `internal/prompt`。

## T1：定义核心类型与错误模型

**文件：**

- `internal/tool/tool.go`
- `internal/tool/errors.go`
- `internal/tool/tool_test.go`
- `internal/tool/errors_test.go`

**依赖：** 无

**步骤：**

1. 先为 JSON 输入解析编写测试，覆盖合法输入、非法 JSON、未知字段和尾随多余 JSON。
2. 定义 `Tool` interface、`Result` 和 `ExecuteOptions`。
3. 实现严格 JSON 解码辅助，启用未知字段拒绝。
4. 定义稳定错误类别：
   - `invalid_input`
   - `not_found`
   - `path_denied`
   - `timeout`
   - `execution_failed`
   - `output_limit`
5. 定义 `ToolError`，包含工具名、类别、安全信息和原始错误。
6. 测试 `errors.Is`/`errors.As`、错误文本和敏感绝对路径不外泄。

**验证：**

```bash
go test ./internal/tool -run 'TestDecode|TestToolError' -count=1
```

## T2：实现 Registry

**文件：**

- `internal/tool/registry.go`
- `internal/tool/registry_test.go`

**依赖：** T1

**步骤：**

1. 使用测试假工具编写注册与查找测试。
2. 实现 `Register`，拒绝 nil 工具、空名称和重复名称。
3. 实现 `Get`，未知名称返回 `not_found`。
4. 实现 `List`，返回按名称排序的新切片。
5. 使用 `sync.RWMutex` 保护内部 map。
6. 添加并发注册、查找与列出测试，测试中不依赖执行顺序。

**验证：**

```bash
go test ./internal/tool -run TestRegistry -race -count=1
```

## T3：实现 Executor

**文件：**

- `internal/tool/executor.go`
- `internal/tool/executor_test.go`

**依赖：** T1、T2

**步骤：**

1. 编写立即成功、等待 context、返回普通错误和 panic 的测试假工具。
2. 实现 Executor 构造函数，默认超时为 `30s`。
3. 实现按名称从 Registry 查找并执行工具。
4. 未提供单次超时时使用默认值；单次超时不为正数时返回 `invalid_input`。
5. 父 context 已取消时不得调用工具。
6. 将 deadline 映射为 `timeout`，保留主动取消原因。
7. 捕获工具 panic 并转为 `execution_failed`。
8. 已经是 `ToolError` 的错误不重复包装；普通错误补充工具名和类别。
9. 验证工具在失败时返回的部分 Result 不被丢弃。

**验证：**

```bash
go test ./internal/tool -run TestExecutor -race -count=1
```

## T4：实现 Workspace 与原子写入

**文件：**

- `internal/tool/workspace.go`
- `internal/tool/workspace_test.go`

**依赖：** T1

**步骤：**

1. 使用 `t.TempDir()` 创建工作目录和外部目录。
2. 先编写路径安全测试，覆盖：
   - 正常相对路径
   - 空路径
   - 绝对路径
   - `..` 越界
   - 相似字符串前缀目录
   - 文件符号链接越界
   - 目录符号链接越界
   - 待创建文件的父目录符号链接越界
3. 构造 Workspace 时将根目录绝对化并解析符号链接。
4. 实现已有路径和待创建路径的独立解析方法。
5. 使用 `filepath.Rel` 判断边界，不使用字符串前缀。
6. 实现不跟随符号链接的目录遍历辅助，并在回调间检查 context。
7. 实现同目录临时文件、完整写入、权限设置、复查路径和 rename 的原子写入辅助。
8. 测试原子写入成功、权限保留、失败时原文件不变和临时文件清理。

**验证：**

```bash
go test ./internal/tool -run 'TestWorkspace|TestAtomicWrite' -race -count=1
```

## T5：实现 ReadFile

**文件：**

- `internal/tool/read_file.go`
- `internal/tool/read_file_test.go`

**依赖：** T1、T4

**步骤：**

1. 编写表驱动测试，覆盖完整读取、`offset`、`limit` 和行号从 1 开始。
2. 测试空文件、末尾无换行、中文 UTF-8 和超过行数范围。
3. 测试目录、缺失文件、NUL 字节、非法 UTF-8 和越界路径。
4. 测试输出达到 `1 MiB` 后包含截断标记。
5. 实现名称、说明、JSON Schema 和严格输入解析。
6. 使用 Workspace 解析路径并读取普通文本文件。
7. 格式化带行号的输出，并同时执行行数和字节上限。
8. 在读取循环中响应 context 取消。

**验证：**

```bash
go test ./internal/tool -run TestReadFile -count=1
```

## T6：引入 doublestar 并实现 Glob

**文件：**

- `go.mod`
- `go.sum`
- `internal/tool/glob.go`
- `internal/tool/glob_test.go`

**依赖：** T1、T4

**步骤：**

1. 增加 `github.com/bmatcuk/doublestar/v4` 直接依赖并执行 `go mod tidy`。
2. 编写 `*`、`?`、字符类和 `**` 的匹配测试。
3. 测试非法 pattern、空 pattern、非法 limit 和超过最大 limit。
4. 测试结果只包含普通文件，使用相对 `/` 路径并按字典序排序。
5. 测试目录符号链接不会被进入，外部文件不会出现在结果中。
6. 测试达到 `1000` 条上限时返回截断标记。
7. 实现名称、说明、JSON Schema 和严格输入解析。
8. 使用 Workspace 遍历，用 `doublestar.Match` 匹配相对路径。
9. 遍历过程中响应 context 取消。

**验证：**

```bash
go test ./internal/tool -run TestGlob -count=1
go mod tidy
```

## T7：实现 Grep

**文件：**

- `internal/tool/grep.go`
- `internal/tool/grep_test.go`

**依赖：** T1、T4、T6

**步骤：**

1. 编写基础正则匹配和无匹配测试。
2. 测试 `path` 默认值、子目录范围和文件 `glob` 过滤。
3. 测试 `ignore_case`、中文内容、多个文件及多行结果。
4. 断言结果格式为 `相对路径:行号:内容`，顺序按路径和行号稳定。
5. 测试非法正则、非法 glob、非法 limit 和越界 path。
6. 测试跳过目录、符号链接、NUL 字节及非法 UTF-8 文件。
7. 测试单行超过 `1 MiB`、结果达到 `1000` 条及 context 取消。
8. 实现名称、说明、JSON Schema 和严格输入解析。
9. 使用 Workspace 遍历，先应用 glob，再逐行执行正则。

**验证：**

```bash
go test ./internal/tool -run TestGrep -count=1
```

## T8：实现 WriteFile

**文件：**

- `internal/tool/write_file.go`
- `internal/tool/write_file_test.go`

**依赖：** T1、T4

**步骤：**

1. 编写创建新文件、完整覆盖和写入空内容测试。
2. 测试自动创建多层父目录。
3. 测试新文件权限 `0644`，覆盖时保留原权限。
4. 测试目录目标、绝对路径、`..` 和符号链接越界。
5. 测试内容超过 `10 MiB`。
6. 注入可控失败或使用文件系统条件触发失败，断言原文件不变且无临时文件。
7. 实现名称、说明、JSON Schema 和严格输入解析。
8. 使用 Workspace 的原子写入辅助完成创建和覆盖。

**验证：**

```bash
go test ./internal/tool -run TestWriteFile -count=1
```

## T9：实现多段原子 EditFile

**文件：**

- `internal/tool/edit_file.go`
- `internal/tool/edit_file_test.go`

**依赖：** T1、T4

**步骤：**

1. 编写单段替换和多段顺序替换测试。
2. 添加前一段产生后一段匹配内容的顺序语义测试。
3. 测试 edits 为空、`old_text` 为空、无匹配和多匹配。
4. 测试第二段失败时第一段也不写入磁盘。
5. 测试中文、多行文本、替换为空和相同文本替换。
6. 测试目录、二进制文件、非法 UTF-8、越界路径和超过 `10 MiB`。
7. 测试成功后保留权限，写回失败时原文件不变且无临时文件。
8. 实现名称、说明、JSON Schema 和严格输入解析。
9. 在内存副本中按顺序唯一匹配，全部成功后调用原子写入。

**验证：**

```bash
go test ./internal/tool -run TestEditFile -count=1
```

## T10：实现 Bash

**文件：**

- `internal/tool/bash.go`
- `internal/tool/bash_test.go`

**依赖：** T1、T4

**步骤：**

1. 编写 stdout、stderr 和成功退出码测试。
2. 编写非零退出测试，断言同时得到 `execution_failed`、退出码和已捕获输出。
3. 测试空命令与未知 JSON 字段。
4. 测试初始工作目录为 Workspace 根目录。
5. 分别生成超过 `1 MiB` 的 stdout 和 stderr，验证独立截断和截断标记。
6. 使用短单次超时测试 shell 被及时终止。
7. 启动带子进程的命令，取消 context 后验证整个进程组终止。
8. 实现限量并发输出缓冲，避免 stdout/stderr 管道互相阻塞。
9. 使用 `bash -lc` 启动命令，并配置 Unix 进程组。
10. 超时或取消时终止进程组并等待回收，避免僵尸进程。

**验证：**

```bash
go test ./internal/tool -run TestBash -race -count=1
```

## T11：集中注册与独立集成测试

**文件：**

- `internal/tool/builtins.go`
- `internal/tool/builtins_test.go`
- `internal/tool/integration_test.go`

**依赖：** T2、T3、T5、T6、T7、T8、T9、T10

**步骤：**

1. 实现内置工具集中注册函数，共享同一个 Workspace。
2. 断言 Registry 中恰好存在六个批准名称，且排序稳定。
3. 在临时目录中通过统一 Executor 执行：
   - `write_file` 创建文件
   - `read_file` 读取文件
   - `edit_file` 多段修改
   - `glob` 找到文件
   - `grep` 找到修改内容
   - `bash` 从工作目录读取或检查文件
4. 验证所有调用不依赖 LLM、API key 和网络。
5. 验证未知工具和某个失败工具不会破坏 Registry 或后续调用。

**验证：**

```bash
go test ./internal/tool -run 'TestBuiltins|TestToolIntegration' -race -count=1
```

## T12：全量回归与 tmux 冒烟验收

**文件：**

- 不新增实现文件。
- 验收结果记录在 `docs/ch03/checklist.md`。

**依赖：** T11

**步骤：**

1. 格式化本章新增 Go 文件。
2. 执行包级测试、全量 race 测试、vet 和 build。
3. 检查本章只新增 `internal/tool` 并修改 Go 依赖文件，未改变现有对话层。
4. 在 tmux 中启动现有 MewCode。
5. 使用已有可用配置发送一条真实纯对话请求，确认启动、流式输出和退出没有回归。
6. 若没有可用 API key，将 tmux 真实对话项标为外部条件阻塞，不伪造通过结果。
7. 按 `docs/ch03/checklist.md` 逐项记录实际命令和结论。

**验证：**

```bash
gofmt -l internal/tool
go test ./internal/tool -count=1
go test ./internal/tool -race -count=1
go test ./... -race -count=1
go vet ./...
go build ./...
```

## T13：扩展统一 LLM 消息与 Conversation

**文件：**

- `internal/llm/provider.go`
- `internal/conversation/conversation.go`
- `internal/conversation/conversation_test.go`

**依赖：** T12

**步骤：**

1. 先为结构化消息的深拷贝编写失败测试。
2. 定义 ToolDefinition、ToolCall、ToolResult、ReasoningBlock、StreamRequest 和 Completion。
3. 将 Provider.Stream 参数改为 StreamRequest。
4. 保留文本增量能力，并让 Done 携带完整 Completion。
5. 将 Conversation 改为 Append 完整消息，Messages 返回深拷贝。
6. 更新受接口影响的现有测试假实现，不改变其测试语义。

**验证：**

```bash
go test ./internal/conversation ./internal/llm -count=1
```

## T14：实现动态 search_tools

**文件：**

- `internal/tool/search_tools.go`
- `internal/tool/search_tools_test.go`

**依赖：** T13

**步骤：**

1. 为轻量目录、准确名称、关键词、稳定排序和无匹配编写测试。
2. 实现 search_tools 的 Name、Description、InputSchema 和 Execute。
3. Description 只包含 Registry 工具名称和一句话说明。
4. 搜索时排除 search_tools 自身。
5. 输出稳定 JSON，供 agent 解析并激活工具。

**验证：**

```bash
go test ./internal/tool -run TestSearchTools -race -count=1
```

## T15：接入 Anthropic tool-use

**文件：**

- `internal/llm/anthropic.go`
- `internal/llm/anthropic_test.go`

**依赖：** T13

**步骤：**

1. 扩展模拟 SSE，包含 thinking、signature、tool_use 和分段 JSON。
2. 使用 Message.Accumulate 聚合完整响应。
3. 将 ToolDefinition 转成 Anthropic ToolParam。
4. 将统一结构化历史转成 text、thinking、tool_use 和 tool_result blocks。
5. 保留 extended thinking 的 signature 与 redacted data。
6. 工具错误映射为 is_error。
7. 保持纯文本 SSE 测试通过。

**验证：**

```bash
go test ./internal/llm -run Anthropic -race -count=1
```

## T16：接入 OpenAI 与 DeepSeek tool-use

**文件：**

- `internal/llm/openai.go`
- `internal/llm/openai_test.go`

**依赖：** T13

**步骤：**

1. 扩展模拟 SSE，覆盖分段 ID、name、arguments 和 tool_calls finish reason。
2. 使用 ChatCompletionAccumulator 聚合 tool calls。
3. 将 ToolDefinition 转成 Chat Completions function tools。
4. 将 assistant tool_calls 和 role tool 结果转换为 SDK 参数。
5. 从 ExtraFields 聚合 DeepSeek reasoning_content。
6. 通过 SetExtraFields 在后续 assistant 消息中回传 reasoning_content。
7. 覆盖空 choices、未知扩展字段和纯文本流式回归。

**验证：**

```bash
go test ./internal/llm -run OpenAI -race -count=1
```

## T17：实现 Agent Loop 与动态加载

**文件：**

- `internal/agent/agent.go`
- `internal/agent/agent_test.go`

**依赖：** T14、T15、T16

**步骤：**

1. 用 fake Provider 编写 search → load → read → final 的失败测试。
2. 实现 agent 事件、TurnResult 和 Run。
3. 每个用户请求只初始化 search_tools。
4. 解析 search_tools JSON 并稳定扩充当前请求工具集合。
5. 未加载工具只返回错误，不能执行。
6. 按顺序串行执行多个工具调用。
7. 成功或失败都形成完整 ToolResult 组并继续请求。
8. 实现 12 次模型调用与 24 次工具调用硬上限。
9. 确保返回 Trace 不包含悬空 tool call。

**验证：**

```bash
go test ./internal/agent -run 'TestAgent|TestToolDiscovery|TestLimits' -race -count=1
```

## T18：实现工具审批与取消

**文件：**

- `internal/agent/agent.go`
- `internal/agent/agent_test.go`

**依赖：** T17

**步骤：**

1. 测试读取类工具不请求审批。
2. 测试 write_file、edit_file 和 bash 必须等待审批。
3. 实现容量为 1 的审批响应 channel。
4. 允许后执行；拒绝后生成错误 ToolResult。
5. 限制参数摘要为 2 KiB。
6. 等待审批与执行过程中同时监听 context。
7. 测试取消后无阻塞 goroutine 或遗留工具执行。

**验证：**

```bash
go test ./internal/agent -run 'TestApproval|TestCancel' -race -count=1
```

## T19：最小修改入口与 System Prompt

**文件：**

- `cmd/mewcode/main.go`
- `cmd/mewcode/main_test.go`
- `internal/prompt/prompt.go`
- `internal/prompt/prompt_test.go`

**依赖：** T14、T18

**步骤：**

1. 更新 system prompt，加入 search_tools 使用和工具结果安全规则。
2. main 使用 cwd 构造 Workspace、Registry、Builtins、search_tools 和 Executor。
3. 将 Registry 与 Executor 注入 TUI。
4. 工具运行时构造失败作为启动错误。
5. 不修改配置格式和 Provider 选择行为。

**验证：**

```bash
go test ./cmd/mewcode ./internal/prompt -count=1
```

## T20：最小接入 TUI Agent 事件与审批

**文件：**

- `internal/tui/tui.go`
- `internal/tui/stream.go`
- `internal/tui/view.go`
- `internal/tui/tui_test.go`

**依赖：** T18、T19

**步骤：**

1. 将 streaming 状态替换为 agent running 和 confirming。
2. submit 启动 Agent.Run，不再直接调用 Provider.Stream。
3. 处理文本、工具状态、审批、完成和错误事件。
4. y/Y 允许，n/N/Esc/Enter 拒绝。
5. 工具参数摘要和结果摘要按批准上限显示。
6. agent 期间禁止第二次提交。
7. Ctrl+C 取消审批和执行。
8. 保持现有流式正文、Markdown、provider 选择和窗口适配测试通过。
9. 只有现有三个文件无法清晰容纳时才新增 TUI 文件。

**验证：**

```bash
go test ./internal/tui -race -count=1
```

## T21：全量验证与 tmux 工具调用验收

**文件：**

- `docs/ch03/checklist.md`

**依赖：** T20

**步骤：**

1. 执行格式、包级 race、全量 race、vet 和 build。
2. tmux 使用 `go run ./cmd/mewcode` 与真实 DeepSeek 配置。
3. 验证 search_tools → read_file → 回答 go.mod module 的完整链路。
4. 拒绝一次 write/edit，确认文件不变。
5. 允许一次 write/edit，确认临时测试文件改变。
6. 清理验收创建的临时文件。
7. `/exit` 正常恢复终端并结束 tmux。
8. 按真实结果更新 checklist；不伪造模型不支持项。

**验证：**

```bash
gofmt -l .
go test ./internal/tool ./internal/agent ./internal/llm ./internal/tui -race -count=1
go test ./... -race -count=1
go vet ./...
go build ./...
```

## 任务依赖关系

```text
T1 ──┬── T2 ── T3 ───────────────────────────┐
     └── T4 ──┬── T5 ────────────────────────┤
              ├── T6 ── T7 ──────────────────┤
              ├── T8 ────────────────────────┤
              ├── T9 ────────────────────────┤
              └── T10 ───────────────────────┤
                                             ▼
                                            T11 ── T12 ── T13
                                                        ├── T14
                                                        ├── T15
                                                        └── T16
                                                             │
                                             T14 ──┬──────────┤
                                             T15 ──┤          ▼
                                             T16 ──┘         T17 ── T18
                                                                    ├── T19
                                                                    └── T20
                                                                         ▼
                                                                        T21
```

## 完成定义

只有同时满足以下条件，ch03 实现才算完成：

- T1–T21 全部完成或明确记录外部阻塞原因。
- 六个工具可通过统一 Registry 和 Executor 独立调用。
- 模型能通过 search_tools 动态发现并调用六个工具。
- Anthropic、OpenAI 和 DeepSeek-compatible tool-use 均通过协议测试。
- 修改类工具在 TUI 中逐次确认。
- 安全边界、超时、错误、输出限制和原子性均有自动化测试。
- `go test ./... -race -count=1`、`go vet ./...`、`go build ./...` 通过。
- `docs/ch03/checklist.md` 已按真实结果填写。
- 未实现 spec 中列出的非目标。
