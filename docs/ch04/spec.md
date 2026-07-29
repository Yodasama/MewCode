# ch04 ReAct Agent 循环需求规格

## 1. 背景

ch03 已完成 Provider tool-use、动态工具发现、基础 Agent Loop、工具审批和 TUI 展示。当前循环可以完成“模型请求 → 工具执行 → 结果回填”，但状态、事件和调度逻辑仍集中在一个流程中，并且多个工具只能串行执行。

ch04 在不重做工具系统和 Provider 协议的前提下，把现有循环整理为明确的 ReAct 状态机，补齐统一事件流、读工具并发调度、`plan-only` 模式，以及取消和超时下的状态一致性。

## 2. 目标

- 使用 ReAct 范式组织单个用户请求的多轮模型与工具交互。
- 用统一的只读事件 channel 暴露 Agent 执行过程。
- 对每轮结果作出明确的“继续、完成、失败、取消”决策。
- 连续读类工具可并发执行，写类工具保持互斥和串行。
- 支持只读取和规划、不执行修改的 `plan-only` 模式。
- Provider 流、并发工具、审批等待均响应同一个外部 context。
- 取消、超时或达到上限时不留下悬空工具调用和错误状态。
- 保留 ch03 的动态工具发现、结构化历史和最小审批能力。

## 3. 核心术语

- **Run**：处理一条用户消息的完整生命周期。
- **Iteration**：一次 LLM 请求及其响应处理；一次 Run 可以包含多个 Iteration。
- **ReAct 循环**：LLM 响应包含工具调用时执行工具并回填结果，否则形成最终回复。
- **RunMode**：
  - `act`：允许执行读类和写类工具，写类继续走 ch03 的确认流程。
  - `plan_only`：只执行读类工具，写类调用被拦截，不修改工作区。
- **读类工具**：`search_tools`、`read_file`、`glob`、`grep`。
- **写类工具**：`write_file`、`edit_file`、`bash`。`bash` 可能产生任意副作用，因此始终按写类处理。
- **终端事件**：`final_reply`、`cancelled` 或 `error`；每次 Run 必须且只能产生一个终端事件。

## 4. 功能需求

### 4.1 ReAct 循环

每个 Run 按以下流程执行：

1. 发出用户消息事件。
2. 构造当前结构化历史与本轮已激活工具。
3. 调用 Provider，并转发 thinking 与正文增量。
4. 聚合完整 assistant 响应。
5. 根据停止原因和工具调用决定下一状态。
6. 若需要工具：
   - 校验工具是否已激活。
   - 按访问类别调度。
   - 将每个结果按原工具调用顺序组成 ToolResult 消息。
   - 回填上下文并进入下一 Iteration。
7. 若不需要工具，发出最终回复事件并结束。

单个工具失败不是 Run 级错误。它必须形成 `IsError:true` 的 ToolResult，由模型在下一 Iteration 决定如何恢复。

### 4.2 状态机

Agent 至少包含以下状态：

- `ready`
- `calling_model`
- `deciding`
- `executing_reads`
- `executing_writes`
- `waiting_approval`
- `finalizing`
- `completed`
- `cancelled`
- `failed`

合法主路径：

```text
ready
  → calling_model
  → deciding
      ├─ finalizing → completed
      ├─ executing_reads ─┐
      ├─ executing_writes ├→ calling_model
      └─ waiting_approval ┘
```

任意非终态都可以因 context 取消进入 `cancelled`，因不可恢复错误进入 `failed`。

### 4.3 每轮决策规则

决策按以下优先级执行：

| 条件 | 决策 |
|---|---|
| context 已取消或到期 | 取消 Run |
| Provider 返回错误或没有完整 Completion | Run 失败 |
| 已达到最大 Iteration，仍需继续 | Run 失败并报告轮数上限 |
| `end_turn`、`stop` 等终止原因且没有工具调用 | 形成最终回复 |
| 没有工具调用 | 形成最终回复 |
| 存在工具调用且停止原因表示 tool-use | 执行工具并继续 |
| 终止原因与工具调用同时出现且语义冲突 | 协议错误，不执行工具 |

沿用 ch03 上限：

- 每个 Run 最多 `12` 个 Iteration。
- 每个 Run 最多接受 `24` 个工具调用。

达到上限时，当前 Trace 中的每个 assistant tool call 仍必须存在配对的错误 ToolResult，不得留下悬空调用。

停止原因冲突时同样为响应中的每个 ToolCall 生成协议错误 ToolResult，再进入 failed，保证部分 Trace 仍可重放。

### 4.4 统一事件流

`Agent.Run` 返回只读 channel。上层只依赖统一事件，不依赖 Provider SDK 类型。

事件至少包含：

- `user_message`
- `thinking_delta`
- `model_text_delta`
- `tool_call_started`
- `tool_result`
- `approval_required`（保留 ch03 能力）
- `plan_ready`
- `final_reply`
- `cancelled`
- `error`

每个事件至少携带：

- 事件类型
- Iteration 编号
- 当前 RunMode
- 与事件相关的文本、ToolCall、ToolResult、最终 TurnResult 或错误

事件语义：

- 用户消息只发送一次。
- thinking 与正文保持流式，不等待完整 Completion。
- redacted thinking 不输出原文，只保存在结构化消息中。
- 工具开始事件按模型返回顺序发送。
- 并发读工具的结果事件按实际完成顺序发送，并携带原调用索引。
- 回填 LLM 的 ToolResult 必须恢复为模型原调用顺序。
- plan-only 生成计划后发送一次 `plan_ready`，等待用户批准，不把计划误报为整个任务的 `final_reply`。
- 成功时只发送一次 `final_reply`。
- 取消时只发送一次 `cancelled`，不能同时发送 `error`。
- 不可恢复错误时只发送一次 `error`。
- terminal event 发送后关闭 channel，不再发送其他事件。

外部消费者若停止读取，必须取消 context；Agent 的所有 channel 发送同时监听 context，避免永久阻塞。

### 4.5 Thinking 事件

- `llm.StreamEvent` 增加协议无关的 thinking 增量。
- Anthropic 的 `thinking_delta` 转成统一增量，同时继续聚合 signature 与 redacted thinking。
- OpenAI-compatible 的 `reasoning_content` 增量转成统一 thinking 增量。
- 标准 OpenAI 没有 reasoning 内容时不产生 thinking 事件。
- Agent 原样转发 thinking 事件。
- TUI 可以选择隐藏、折叠或仅显示状态；Agent 不替上层决定展示策略。
- thinking 仍进入结构化 Trace，以满足后续 Provider 回传要求。

### 4.6 工具分类与分批执行

工具访问类别由 `internal/tool` 提供统一分类：

- read：`search_tools`、`read_file`、`glob`、`grep`
- write：`write_file`、`edit_file`、`bash`
- 未知工具默认按 write 处理

调度采用“写操作作为屏障”的规则，保持模型调用语义：

1. 按模型返回顺序扫描 ToolCall。
2. 连续的 read 调用组成一个并发批次。
3. 遇到 write 调用时，等待前一个 read 批次全部结束。
4. write 调用独占执行，多个 write 严格串行。
5. write 之后的连续 read 形成新的并发批次，不能提前到 write 之前。

示例：

```text
read A, read B, write C, read D, read E, write F

执行顺序：
parallel(A, B) → C → parallel(D, E) → F
```

其他规则：

- 同一 read 批次共享 Run context，但每个工具仍保留 Executor 的单次超时。
- 一个 read 失败不取消同批其他 read。
- context 取消会取消整个批次。
- 工具结果写入预分配槽位，最终按原 ToolCall 顺序回填。
- `search_tools` 的激活结果在当前批次结束后统一合并；同一模型响应中的未激活工具不能依赖本批搜索结果绕过激活校验。

### 4.7 执行前后拦截位

Agent 在工具执行前后提供最小 hook：

- `BeforeTool`
- `AfterTool`

hook 可以观察 RunMode、Iteration、调用索引、ToolCall 和结果。

本章不实现通用权限规则、持久授权、命令风险分析或策略配置。ch03 已有的写类逐次确认可以通过执行前 hook 或等价适配层继续工作，但不得在本章扩展成完整权限系统。

### 4.8 Plan-only 模式

- RunMode 是每次 Run 的显式输入，默认值为 `act`。
- TUI 使用 `/plan` 切换到 `plan_only`，使用 `/act` 恢复执行模式。
- 当前模式显示在状态栏。
- `plan_only` 仍允许动态发现全部工具，使模型了解可用能力。
- read 工具按正常规则执行。
- write 工具在执行前被拦截，不进入 Executor，也不弹出执行确认。
- 每个被拦截的 write 调用形成 `IsError:true` 的 ToolResult，错误信息明确说明当前处于 plan-only。
- Agent 将拦截结果回填模型，让模型继续生成纯文本计划。
- 模型形成计划后发送 `plan_ready` 并进入 `waiting_plan_approval`，不结束当前 Run。
- 用户批准后，Agent 在同一个 Run 中自动切换为 act，保留原始任务、计划、读取结果和已激活工具，继续 ReAct 执行。
- 用户拒绝或取消时不进入 act，并以 cancelled 结束当前 Run。
- 计划批准不代表批准具体写操作；write/edit/bash 仍沿用逐次确认。
- TUI 同步切换到 act，用户不需要重新输入 `/act` 或重复原始任务。

plan-only 只增加一条固定的最小模式指令，不在本章引入复杂 system prompt 拼装。

该指令通过 `StreamRequest.AdditionalInstruction` 传给 Provider；Provider 只在字段非空时把它附加到现有固定 SystemPrompt。act 模式不设置附加指令。

### 4.9 取消与超时

- Run、Provider 流、审批等待、hook 和所有工具执行共享同一个父 context。
- 调用方可以通过 `context.WithCancel` 或 `context.WithTimeout` 控制整个 Run。
- Executor 继续负责单工具默认超时。
- 收到取消后：
  1. 不再启动新工具。
  2. 取消正在进行的 Provider 或工具调用。
  3. 等待已启动的 worker 退出。
  4. 为当前 assistant 中尚未配对的工具调用补充取消 ToolResult。
  5. 保存一致的部分 Trace。
  6. 发出一次 `cancelled` 并关闭事件 channel。
- 取消不是普通工具失败，也不是 Provider 错误。
- 取消后不得产生最终回复，不得继续下一 Iteration。
- Bash 子进程组终止继续由现有 Executor/Bash 实现保证。

### 4.10 Trace 与最终回复

- Trace 按 Provider 可重放的角色顺序保存 user、assistant、tool result 和最终 assistant。
- 并发执行不能改变 ToolResult 在 Trace 中的原调用顺序。
- 每个 assistant tool call 必须有且只有一个对应 ToolResult。
- 中间 Iteration 的模型正文可以作为事件展示并保存在 Trace，但不能与最终回复直接拼接。
- `TurnResult.Reply` 只等于终止 Iteration 的 assistant 正文，避免工具调用前后的说明文字被重复拼入最终回复。
- 成功、失败和取消都返回可诊断且可重放的结构化 Trace。
- TUI 延续 ch03 行为，将结构完整的部分 Trace 保存到进程内 Conversation；取消或错误不能留下无法被 Provider 重放的消息。

### 4.11 TUI / CLI 消费

- TUI 只消费 Agent 事件，不直接驱动 ReAct 内部状态。
- 用户消息、thinking 状态、模型正文、工具开始、工具结果、计划审批、最终回复和错误分别处理。
- Agent 运行期间禁止提交第二条普通消息。
- `/plan`、`/act` 只在 idle 状态切换。
- plan-only 状态栏必须清晰可见。
- `plan_ready` 展示计划审批；批准后自动显示 act 状态并继续消费同一事件流。
- running 或 confirming 时第一次 Ctrl+C 取消当前 Run，收到 cancelled 后回到 idle。
- idle 时 Ctrl+C 退出程序。
- 纯文本无工具回复继续保持 SSE 流式显示和最终 Markdown 渲染。

## 5. 非功能需求

- **最小改动**：复用 ch03 Provider、Registry、Executor、Conversation 和 TUI，不重写六个工具。
- **无新增依赖**：并发调度使用 Go 标准库。
- **并发安全**：通过 `go test -race`；事件 channel 只能由协调器关闭一次。
- **确定性**：模型回填和 Trace 顺序稳定，只有读工具完成事件的时间顺序允许变化。
- **无泄漏**：取消或超时后不遗留 Agent worker、审批等待或 Bash 子进程。
- **错误隔离**：普通工具错误不升级为 Run 错误。
- **协议隔离**：Agent 不引用 Anthropic 或 OpenAI SDK 类型。
- **兼容性**：Anthropic、OpenAI、DeepSeek-compatible 后端均支持相同事件语义。
- **可测试性**：使用 fake Provider、可控阻塞工具和本地模拟 SSE，不依赖真实 API。
- **可观察性**：每个事件包含 Iteration 与工具调用索引。
- **安全默认值**：未知工具按 write 分类；plan-only 下不得执行。

## 6. 明确非目标

本章不实现：

- 复杂 system prompt 拼装、上下文压缩或 token 预算管理。
- 完整权限策略、持久授权、命令白名单/黑名单或风险评分。
- Agent 递归调用、子 Agent 或子任务委派。
- 无人值守自动审批计划。
- 工具依赖图、跨写屏障重排或投机执行。
- 工具失败自动重试。
- 对话、计划或 Trace 的磁盘持久化。
- MCP、远程工具、插件协议或新工具实现。
- OS 沙箱、容器隔离或网络隔离。
- 多用户并发会话调度。
- 修改 ch03 六个基础工具的输入输出语义。
- 其他后续章节能力。

## 7. 验收标准

- 纯文本响应经过一个 Iteration 结束，并产生一次 final_reply。
- 工具响应完成“LLM → 工具 → 回填 → LLM”的多 Iteration ReAct 循环。
- end_turn、无工具、轮数上限、用户取消均产生正确且唯一的终端状态。
- 用户消息、thinking、正文、工具开始、工具结果、最终回复、取消和错误事件可被独立消费。
- Anthropic thinking 与 DeepSeek reasoning_content 都能流式转成 thinking 事件。
- 连续 read 工具确实并发。
- write 工具不会与任何工具并发，多个 write 严格串行。
- 写屏障前后的 read 不发生跨屏障重排。
- 并发结果回填与 Trace 保持模型原调用顺序。
- plan-only 中 read 正常执行，write 不进入 Executor，并收到明确错误 ToolResult。
- plan-only 最终只输出计划，不修改工作区。
- `/plan`、`/act` 与状态栏模式展示正确。
- 外部 cancel 和 deadline 能停止 Provider、审批等待和并发工具。
- 取消、超时和上限终止后 Trace 不包含悬空 tool call。
- 中间 Iteration 文本不会被重复拼入最终 Reply。
- ch03 动态工具发现、写类确认和纯文本流式能力不回归。
- `gofmt -l .` 无输出。
- `go test ./... -race -count=1`、`go vet ./...`、`go build ./...` 全部通过。
- tmux 使用真实 DeepSeek 验证普通 ReAct、并发读取、plan-only 拦截、取消和模式恢复。
