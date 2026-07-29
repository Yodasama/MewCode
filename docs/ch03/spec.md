# ch03 工具系统需求规格

## 1. 背景

MewCode 已具备纯对话能力，以及独立可测试的工具运行时和六个基础工具。本次继续扩展 ch03，把工具运行时接入 Provider、agent loop 与 TUI，使模型能够动态发现并实际调用工具。

本章采用按需工具发现：每轮开始只向模型提供轻量的 `search_tools`，模型搜索后才在当前请求中加载相关工具的完整 JSON Schema。

## 2. 目标

- 保留统一 `Tool` interface、`Registry`、`Executor` 和六个基础工具。
- 新增始终可见的 `search_tools` 元工具。
- 支持 Anthropic、OpenAI 和 DeepSeek-compatible tool-use。
- 支持流式工具调用、工具执行结果回传和多轮 agent loop。
- 让 TUI 展示工具调用过程，并确认有副作用的工具。
- 保存进程内完整工具轨迹，保持多轮上下文。
- 继续支持 SSE 流式正文和现有纯文本对话。

## 3. 功能需求

### 3.1 动态工具发现

- 新增注册名为 `search_tools` 的元工具。
- `search_tools` 的说明中携带六个工具的轻量目录，只包含名称和一句话说明，不包含完整 Schema。
- 每个用户请求开始时，只向模型发送 `search_tools` 的完整定义。
- 模型通过 `{"query":"..."}` 搜索工具。
- MewCode 根据名称、说明和关键词匹配 Registry 中的工具。
- 搜索结果返回工具名称和说明，同时把匹配工具加入当前请求的可用工具集。
- 后续模型请求继续发送 `search_tools`，并发送当前请求已加载工具的完整 Schema。
- 已加载工具只在当前用户请求中有效；下一轮重新开始发现。
- `search_tools` 不搜索或返回自身。
- 无匹配属于成功结果，不终止 agent loop。

### 3.2 Provider 统一协议

- Provider 层增加协议无关的 `ToolDefinition`、`ToolCall`、`ToolResult` 和结构化消息类型。
- `ToolDefinition` 来源于 `Tool.Name()`、`Description()` 和 `InputSchema()`。
- Provider 请求接收当前可用工具列表。
- 流式事件同时支持正文增量、工具调用增量、工具调用完成、思考内容和结束原因。
- TUI 与 agent loop 不直接依赖 Anthropic 或 OpenAI SDK 类型。

### 3.3 OpenAI 与 DeepSeek

- 请求使用 Chat Completions 的 `tools` 和 `tool_choice:auto`。
- DeepSeek 继续使用 `protocol: openai` 和自定义 `base_url`，不新增配置协议。
- 流式聚合 `delta.tool_calls` 中分段到达的 ID、名称和 JSON 参数。
- 将 assistant 的完整 `tool_calls` 消息加入历史。
- 工具执行结果使用 `role:tool`、`tool_call_id` 和文本结果回传。
- 工具参数必须经过现有严格 JSON 校验，不能直接信任模型输出。
- 对 OpenAI-compatible 响应中的 `reasoning_content` 进行保留和回传，以兼容 DeepSeek thinking 工具调用。
- 不识别的扩展字段不能影响标准 OpenAI 工具调用。

### 3.4 Anthropic

- 请求工具映射为 `name`、`description` 和 `input_schema`。
- 流式聚合 `tool_use` block 和分段 JSON 输入。
- assistant 消息保存完整的 text、thinking 和 `tool_use` content blocks。
- 工具结果使用紧随其后的 user `tool_result` blocks 回传。
- 工具失败或用户拒绝时设置 `is_error:true`。
- extended thinking 继续生效，并保持 Anthropic 要求的消息顺序。

### 3.5 Agent loop

- 一轮用户请求最多进行 `12` 次模型调用。
- 一轮最多执行 `24` 次工具。
- 模型一次返回多个工具调用时，按返回顺序串行执行。
- 每次执行前按名称从 Registry 查找，并通过 Executor 执行。
- 工具成功、失败或被拒绝的结果都回传模型，由模型决定下一步。
- 达到限制、Provider 出错或 context 取消时停止循环并显示明确错误。
- 模型不再返回工具调用时，把最终文本提交为本轮回复。
- agent loop 运行期间不允许提交第二条用户请求。

### 3.6 权限确认

- 自动执行：`search_tools`、`read_file`、`glob`、`grep`。
- 逐次确认：`write_file`、`edit_file`、`bash`。
- 确认界面展示工具名和截断后的参数摘要。
- `y` 或 `Y` 允许。
- `n`、`N`、Esc 或 Enter 拒绝。
- 用户拒绝后不执行工具，将拒绝作为工具错误回传模型。
- 等待确认时不接受普通对话输入。
- `Ctrl+C` 在等待确认时仍可取消并退出。

### 3.7 TUI 展示

- 展示工具搜索、工具调用、执行中、成功、失败和拒绝状态。
- 已完成工具调用进入终端 scrollback。
- 工具结果只展示摘要，不把大文件或完整命令输出全部铺到终端。
- 模型最终文本继续流式显示，并在结束后进行 Markdown 定型。
- 状态栏区分模型思考、等待确认、执行工具和生成回复。

### 3.8 对话历史

- 保存 user 消息、assistant 工具调用、tool result 和 assistant 最终回复的完整顺序。
- Provider 请求使用完整结构化历史。
- TUI 只保存和展示精简视图。
- DeepSeek `reasoning_content` 在工具调用后的后续请求中保留。
- 退出进程后历史清空，不增加磁盘持久化。

### 3.9 基础工具

保留以下工具及现有行为：

- `read_file`
- `glob`
- `grep`
- `write_file`
- `edit_file`
- `bash`

文件工具继续受 Workspace 边界保护；`EditFile` 继续保持多段顺序替换和整批原子性；`Bash` 继续使用默认超时、输出限制和进程组终止。

## 4. 非功能需求

- 协议隔离：Provider 负责协议转换，agent loop 只使用统一结构。
- 安全性：未加载的工具不能执行；修改类工具未获确认不能执行。
- 参数安全：模型生成的参数继续经过工具自身的严格 JSON 校验和 Workspace 边界检查。
- 可取消性：模型流、等待确认和工具执行共享同一轮 context；取消后不能遗留 goroutine 或 Bash 子进程。
- 循环安全：模型轮数和工具次数使用独立硬上限。
- 流式正确性：跨多个 SSE chunk 的工具名称和参数必须按 call ID/index 正确重组。
- 顺序正确性：assistant tool call 与对应 tool result 在历史中严格相邻并保持 Provider 要求的角色顺序。
- 错误恢复：单次工具错误或用户拒绝不能导致程序退出，模型仍可继续推理。
- 确定性：多个工具调用按模型返回顺序串行执行。
- 上下文控制：默认只发送轻量目录；完整 Schema 仅在当前请求被发现后加载。
- 隐私性：权限界面和错误信息不得显示 API key，也不能泄露工作目录外的绝对路径。
- 兼容性：现有 Anthropic、OpenAI 纯文本流式对话继续工作；OpenAI-compatible DeepSeek 使用同一 Provider。
- 可测试性：Provider tool-use 使用本地模拟 SSE；agent loop 使用 fake Provider；自动化测试不依赖真实 API。
- 可观测性：TUI 明确显示当前是搜索、确认、执行还是生成阶段。
- 回归要求：`go test ./... -race`、`go vet ./...` 和 `go build ./...` 通过。

## 5. 非目标

ch03 仍不包含：

- 完整 OS 沙箱、容器隔离或网络隔离。
- Bash 命令白名单或黑名单。
- “本次会话始终允许”等持久权限规则。
- 并发执行多个工具。
- 对话或工具轨迹的磁盘持久化。
- 跨用户请求保留已加载工具。
- MCP 工具、远程工具服务器或第三方插件系统。
- Anthropic 服务端工具。
- OpenAI 内置工具和 Responses API；继续使用 Chat Completions。
- DeepSeek 专用的新配置协议。
- 完整上下文压缩、摘要或 token 预算管理。
- 自动重试有副作用的工具。
- diff 预览、撤销或自动备份。
- Windows shell 和进程组支持。
- 修改现有六个基础工具的核心语义。

## 6. 验收标准

- 每轮初始模型请求只包含 `search_tools`，不包含六个工具的完整 Schema。
- `search_tools` 能返回相关工具，并使下一次请求加载其完整 Schema。
- 已加载工具在同一 agent loop 中保持可用，下一轮用户请求重新清空。
- Anthropic 模拟 SSE 能正确聚合 `tool_use` 参数并接收 `tool_result`。
- OpenAI 模拟 SSE 能正确聚合分段 `tool_calls` 并接收 `role:tool` 结果。
- DeepSeek-compatible 测试证明工具协议复用 OpenAI Provider。
- DeepSeek thinking 工具调用的 `reasoning_content` 被保存并回传。
- 模型能够完成“搜索 `read_file` → 调用 `read_file` → 根据内容回答”的完整循环。
- 工具参数非法、工具不存在或执行失败时，错误回传模型且程序不退出。
- 一次返回多个工具调用时按顺序执行。
- 第 `13` 次模型调用前停止，并报告模型轮数超限。
- 第 `25` 次工具调用前停止，并报告工具次数超限。
- `read_file`、`glob`、`grep` 无需确认即可执行。
- `write_file`、`edit_file`、`bash` 未确认前不能执行。
- `y/Y` 能允许执行；`n/N`、Esc 和 Enter 能拒绝执行。
- 拒绝结果被回传模型，模型可以继续生成最终回复。
- TUI 能显示搜索、调用、确认、执行、成功、失败和拒绝状态。
- 超长参数和结果在 TUI 中被安全截断。
- 完整工具轨迹进入模型上下文，下一轮对话能引用先前工具操作。
- agent loop 期间 Ctrl+C 能取消 Provider 和工具执行，并正常恢复终端。
- 原有无工具纯文本对话继续流式工作。
- `go test ./... -race -count=1`、`go vet ./...`、`go build ./...` 全部通过。
- tmux 使用真实 DeepSeek 配置完成：
  1. 询问 `go.mod` 的 module 名称。
  2. 模型调用 `search_tools`。
  3. 加载并调用 `read_file`。
  4. 根据真实文件内容回答 `mewcode`。
- tmux 验证一次 `write_file` 或 `edit_file` 的允许与拒绝流程，且拒绝时文件不变。
