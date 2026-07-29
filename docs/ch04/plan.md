# ch04 ReAct Agent 循环技术方案

## 1. 实施边界

ch04 是对 ch03 Agent Loop 的增量整理，不重做 Provider tool-use、动态工具发现、Registry、Executor 或六个基础工具。

约束：

- 保留 `protocol: anthropic` 与 `protocol: openai` 配置。
- DeepSeek 继续复用 OpenAI-compatible Provider。
- 保留 `12` 次模型调用和 `24` 次工具调用上限。
- 保留 ch03 写类逐次确认，不扩展权限规则。
- 不新增第三方依赖。
- 不修改工具参数、结果格式和 Workspace 安全边界。
- 只修改与状态机、事件、调度、模式和取消直接相关的代码。

## 2. 总体结构

```text
TUI / CLI
  ├─ RunOptions{Mode}
  └─ consume <-chan agent.Event
                  │
                  ▼
             ReAct Runner
       ┌──────────┼──────────┐
       ▼          ▼          ▼
   Provider   Tool Scheduler  Trace
                  │
          ┌───────┴────────┐
          ▼                ▼
     parallel reads   exclusive writes
```

职责：

- `llm`：输出正文与 thinking 增量，聚合完整 Completion。
- `agent`：状态转换、决策、事件发送、上限、plan-only 和 Trace。
- `scheduler`：按写屏障划分批次，执行并回收工具任务。
- `tool`：提供稳定的 read/write 分类。
- `tui`：切换模式、审批、显示事件，不参与循环决策。

## 3. 文件级方案

| 操作 | 文件 | 目的 |
|---|---|---|
| 修改 | `internal/llm/provider.go` | 增加统一 thinking 增量 |
| 修改 | `internal/llm/anthropic.go` | 转发 Anthropic thinking delta |
| 修改 | `internal/llm/openai.go` | 转发 reasoning_content delta |
| 修改 | `internal/agent/agent.go` | ReAct 状态机、决策、RunMode、事件和 Trace |
| 新建 | `internal/agent/scheduler.go` | 读批次并发与写屏障调度 |
| 修改 | `internal/agent/agent_test.go` | 状态、事件、模式、取消和上限测试 |
| 新建 | `internal/agent/scheduler_test.go` | 并发、互斥、顺序和取消测试 |
| 新建 | `internal/tool/access.go` | 工具 read/write 分类，未知默认 write |
| 新建 | `internal/tool/access_test.go` | 分类回归测试 |
| 修改 | `internal/tui/tui.go` | 保存 Agent 模式和事件状态 |
| 修改 | `internal/tui/stream.go` | 消费新事件，处理 `/plan` 与 `/act` |
| 修改 | `internal/tui/view.go` | 展示 thinking 状态和 plan-only |
| 修改 | `internal/tui/tui_test.go` | 模式、事件和取消测试 |
| 修改 | `internal/prompt/prompt.go` | 增加固定 plan-only 最小指令 |

不修改 YAML、`go.mod`、`go.sum`、六个工具实现文件和 Conversation 的持久化策略。

## 4. 核心类型

### 4.1 RunMode 与 RunOptions

```go
type RunMode string

const (
    ModeAct      RunMode = "act"
    ModePlanOnly RunMode = "plan_only"
)

type RunOptions struct {
    Mode  RunMode
    Hooks ToolHooks
}
```

零值 Mode 归一化为 `ModeAct`。未知 Mode 在启动 Run 前返回错误事件，不调用 Provider。

### 4.2 AgentState

```go
type AgentState string

const (
    StateReady           AgentState = "ready"
    StateCallingModel    AgentState = "calling_model"
    StateDeciding        AgentState = "deciding"
    StateExecutingReads  AgentState = "executing_reads"
    StateExecutingWrites AgentState = "executing_writes"
    StateWaitingApproval AgentState = "waiting_approval"
    StateWaitingPlanApproval AgentState = "waiting_plan_approval"
    StateFinalizing      AgentState = "finalizing"
    StateCompleted       AgentState = "completed"
    StateCancelled       AgentState = "cancelled"
    StateFailed          AgentState = "failed"
)
```

状态只由 Agent 协调 goroutine 写入，工具 worker 不直接修改状态。

### 4.3 Event

```go
type EventType string

const (
    EventUserMessage      EventType = "user_message"
    EventThinkingDelta    EventType = "thinking_delta"
    EventModelTextDelta   EventType = "model_text_delta"
    EventToolCallStarted  EventType = "tool_call_started"
    EventToolResult       EventType = "tool_result"
    EventApprovalRequired EventType = "approval_required"
    EventPlanReady        EventType = "plan_ready"
    EventFinalReply       EventType = "final_reply"
    EventCancelled        EventType = "cancelled"
    EventError            EventType = "error"
)

type Event struct {
    Type       EventType
    State      AgentState
    Mode       RunMode
    Iteration  int
    CallIndex  int
    Text       string
    Call       *llm.ToolCall
    ToolResult *llm.ToolResult
    Approval   *ApprovalRequest
    Turn       *TurnResult
    Err        error
}
```

指针字段在发送前复制，避免 worker 和消费者共享可变切片。

### 4.4 ToolHooks

```go
type ToolExecution struct {
    Mode      RunMode
    Iteration int
    CallIndex int
    Call      llm.ToolCall
}

type ToolHooks struct {
    BeforeTool func(context.Context, ToolExecution) error
    AfterTool  func(context.Context, ToolExecution, llm.ToolResult)
}
```

hook 是同步拦截位：

- `BeforeTool` 返回错误时不执行工具，错误转成 ToolResult。
- `AfterTool` 只能观察 Executor 返回的最终结果，不改变结果。
- hook 必须使用同一 context。
- 本章不增加 hook 链、优先级或策略配置。

## 5. Provider thinking 流

统一 StreamEvent 增加：

```go
type StreamEvent struct {
    TextDelta     string
    ThinkingDelta string
    Done          *Completion
    Err           error
}
```

`StreamRequest` 增加一个最小附加指令字段：

```go
type StreamRequest struct {
    Messages              []Message
    Tools                 []ToolDefinition
    AdditionalInstruction string
}
```

Provider 在该字段非空时，将它作为一段附加 system instruction 拼到现有固定 SystemPrompt；不实现模板、优先级或多来源 prompt builder。

Anthropic：

- 收到 `ThinkingDelta` 时立即填入统一事件。
- 继续调用 `Message.Accumulate`，完整保存 thinking/signature/redacted data。

OpenAI-compatible：

- 从 `Delta.JSON.ExtraFields["reasoning_content"]` 解析字符串。
- 同时追加 Provider 内部聚合器并产生统一 thinking 增量。
- 标准 OpenAI 缺少字段时不发送。

Agent 不将 thinking 拼入 Reply。

## 6. ReAct 状态机算法

协调 goroutine 持有：

- 当前 state 和 mode
- iteration/tool call 计数器
- 当前激活工具集合
- Trace
- 本 Iteration 的正文缓冲
- terminal event 是否已发送

伪代码：

```text
emit user_message

for iteration = 1..12:
    check context
    state = calling_model
    stream provider events
    emit thinking_delta / model_text_delta
    append completed assistant to trace

    state = deciding
    decision = decide(completion)

    if final and mode == plan_only:
        emit plan_ready
        wait for approval
        if rejected: emit cancelled and return
        mode = act
        append approved-plan instruction to trace
        continue

    if final:
        reply = completion.message.content
        emit final_reply
        return

    if tool calls exceed remaining limit:
        append paired error results
        emit error
        return

    results = scheduler.execute(tool calls)
    append ordered tool results to trace

emit iteration limit error
```

`decide` 是无副作用纯函数，用表驱动测试覆盖停止原因、工具调用、上限和冲突组合。

## 7. Scheduler 方案

### 7.1 分类

`internal/tool/access.go`：

```go
type AccessMode string

const (
    AccessRead  AccessMode = "read"
    AccessWrite AccessMode = "write"
)

func AccessModeFor(name string) AccessMode
```

使用只读 allowlist；未知名称返回 `AccessWrite`。

### 7.2 批次构造

```go
type toolBatch struct {
    Access AccessMode
    Calls  []indexedCall
}
```

扫描规则：

- 相邻 read 合并。
- 每个 write 单独形成一个 batch。
- batch 顺序与模型顺序相同。

### 7.3 执行

read batch：

1. 协调器按原顺序执行 plan guard 与 BeforeTool。
2. 通过拦截的调用由协调器按原顺序发出 started 事件并启动 worker。
3. 被 BeforeTool 拦截的调用直接形成错误结果，不启动 worker。
4. worker 只调用 Executor，并将 indexed result 发送到内部结果 channel。
5. 协调器收到结果后执行 AfterTool，并按完成顺序发出 result 事件。
6. 结果写入预分配数组的原索引。
7. 等待全部 worker 退出后进入下一 batch。

write batch：

1. 检查 plan-only。
2. 执行 BeforeTool。
3. 走现有确认适配。
4. 确认通过后发出 tool_call_started。
5. 同步调用 Executor。
6. 执行 AfterTool。
7. 发出结果事件。

AfterTool 只在 Executor 实际返回后调用；plan guard、BeforeTool 拒绝和用户拒绝不会伪装成一次已执行工具。

plan guard、BeforeTool 或用户确认拦截的调用仍会产生 tool_result 事件，但不会产生 tool_call_started。

为避免竞态：

- worker 不写 Trace、active tools、Agent state 或外部 channel。
- 外部事件统一由协调 goroutine发送。
- 外部事件 channel 只由 Run goroutine关闭。

### 7.4 search_tools

`search_tools` 按 read 执行。搜索输出只有在整个 batch 回收后由协调器解析并合并到 active 集合。

当前响应中与 search_tools 并列但尚未激活的工具仍返回“未激活”错误，下一 Iteration 才可执行。

## 8. Plan-only

### 8.1 指令

通过固定函数返回最小附加指令：

```text
当前为 plan-only：可以读取和分析项目，但不得修改文件或执行命令；最终输出可执行步骤、涉及文件、验证方式和风险，等待用户批准。
```

不引入模板系统或多段 prompt builder。

### 8.2 拦截

Scheduler 在任何 hook、确认和 Executor 之前检查：

```text
if mode == plan_only && access == write:
    result.IsError = true
    result.Output = "当前处于 plan-only，未执行写工具"
```

该结果正常回填模型，不产生 Run 级 error。

### 8.3 TUI

- idle 输入 `/plan`：切换模式，打印状态，不调用模型。
- idle 输入 `/act`：切换模式，打印状态，不调用模型。
- running/confirming 时不处理模式切换。
- plan-only 状态栏显示 `PLAN`。
- 新用户请求读取当前 Mode 的值并传给 RunOptions。
- 计划生成后展示 `plan_ready` 审批。
- 用户批准后在同一个 Run 中自动切换为 act 并继续执行；拒绝则结束，不执行计划。
- 计划批准后仍保留具体写工具的逐次确认。

## 9. 取消与一致性

Run 内创建派生 context，并保证统一 cancel。

取消路径：

1. Provider streaming 的 send/receive 监听 context。
2. Scheduler 停止启动后续 batch。
3. 已启动 read worker 由 Executor context 结束。
4. 协调器等待 worker channel 关闭。
5. 对未产生结果的调用构造取消 ToolResult。
6. Trace 追加完整 tool result 消息。
7. state 设为 cancelled。
8. 发出 EventCancelled。
9. 关闭事件 channel。

终端事件通过局部布尔值或单一 `finish` 函数保证只执行一次，不需要 `sync.Once` 跨 goroutine关闭外部 channel。

## 10. TUI 适配

TUI 保留现有 Model 主结构，仅替换事件分支：

- `user_message`：通常已由 submit 打印，避免重复。
- `thinking_delta`：更新折叠状态或仅显示“Thinking”。
- `model_text_delta`：流式更新当前 Iteration 文本。
- `tool_call_started`：把之前的中间文本移入 scrollback，开始工具状态。
- `tool_result`：打印摘要。
- `approval_required`：进入确认状态。
- `plan_ready`：打印计划并询问是否自动进入 act；批准后继续等待同一 Run 的事件。
- `final_reply`：只使用 `TurnResult.Reply` 完成 Markdown 渲染。
- `cancelled`：清理临时状态并恢复 idle 或退出。
- `error`：显示错误并恢复 idle。

中间 Iteration 文本不得累计到最终 Reply。

running/confirming 下 Ctrl+C 只取消当前 Run，处理 cancelled 后恢复 idle；idle 下 Ctrl+C 退出程序。

## 11. 测试策略

### 11.1 状态与事件

- 单轮纯文本。
- 多轮工具循环。
- thinking 与正文交错。
- end_turn、无工具、未知 stop reason。
- 冲突 stop reason。
- 唯一终端事件。
- channel 关闭顺序。

### 11.2 Scheduler

使用可控阻塞假工具和原子计数器验证：

- 两个 read 同时处于执行状态。
- write 最大并发数始终为 1。
- read 与 write 不重叠。
- 写屏障后的 read 不提前。
- 结果事件可按完成顺序。
- 回填结果按调用顺序。
- 单个 read 失败不取消同批其他 read。

### 11.3 Plan-only

- read 正常执行。
- write/edit/bash 均不执行。
- 未知工具按 write 拦截。
- 拦截发生在 hook、审批和 Executor 之前。
- 拦截结果回填后模型输出计划。
- 计划批准后同一 Run 自动进入 act 并继续 ReAct。
- 计划拒绝后不调用 act Provider。
- `/plan`、`/act` 状态正确。

### 11.4 取消

- Provider streaming 取消。
- 并发 read 批次取消。
- 写工具执行取消。
- 审批等待取消。
- context deadline。
- 消费者停止读取并取消。
- 取消后无 worker 泄漏、无悬空 tool call、无 final_reply。

### 11.5 回归

- 动态 search_tools。
- ch03 写类确认。
- Anthropic extended thinking。
- DeepSeek reasoning_content。
- 纯文本流式和 Markdown。
- 12/24 上限。

## 12. 验证顺序

```bash
gofmt -l .
go test ./internal/tool -run Access -count=1
go test ./internal/llm -run 'Anthropic|OpenAI' -race -count=1
go test ./internal/agent -race -count=1
go test ./internal/tui -race -count=1
go test ./... -race -count=1
go vet ./...
go build ./...
```

最后在 tmux 中使用真实 DeepSeek 验证 act、plan-only、计划批准后自动执行、并发读、写确认和取消。
