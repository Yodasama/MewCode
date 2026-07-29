# ch04 ReAct Agent 循环开发任务

> 基线：ch03 已完成动态工具发现、Provider tool-use、串行 Agent Loop、写类确认和结构化 Trace。
>
> 原则：每项任务先补能失败的测试，再做最小实现；不得顺手重构六个工具或引入后续章节能力。

## 文件清单

| 操作 | 文件 | 职责 |
|---|---|---|
| 修改 | `internal/llm/provider.go` | 统一 thinking 增量 |
| 修改 | `internal/llm/anthropic.go` | Anthropic thinking 流 |
| 修改 | `internal/llm/openai.go` | OpenAI-compatible reasoning 流 |
| 修改 | `internal/llm/anthropic_test.go` | Anthropic thinking 与附加指令测试 |
| 修改 | `internal/llm/openai_test.go` | OpenAI-compatible reasoning 与附加指令测试 |
| 修改 | `internal/agent/agent.go` | ReAct 状态机、事件、决策、RunMode、取消 |
| 新建 | `internal/agent/scheduler.go` | 读并发、写屏障和顺序回填 |
| 修改 | `internal/agent/agent_test.go` | Agent 状态、事件、模式、取消测试 |
| 新建 | `internal/agent/scheduler_test.go` | 工具调度并发测试 |
| 新建 | `internal/tool/access.go` | read/write 分类 |
| 新建 | `internal/tool/access_test.go` | 分类测试 |
| 修改 | `internal/tui/tui.go` | 保存模式与新事件状态 |
| 修改 | `internal/tui/stream.go` | 消费事件、切换 plan/act |
| 修改 | `internal/tui/view.go` | thinking 与 plan-only 展示 |
| 修改 | `internal/tui/tui_test.go` | TUI 模式和取消测试 |
| 修改 | `internal/prompt/prompt.go` | plan-only 固定最小指令 |
| 修改 | `internal/prompt/prompt_test.go` | 模式指令测试 |
| 修改 | `docs/ch04/checklist.md` | 最终验收记录 |

明确不修改：

- YAML 配置格式。
- `go.mod` 和 `go.sum`。
- 六个基础工具的参数、结果和核心行为。
- Workspace、Registry、Executor 的既有安全语义。
- Conversation 的进程级生命周期。

## T1：建立 ch04 基线与失败用例

**文件：**

- `internal/agent/agent_test.go`
- `internal/tui/tui_test.go`

**依赖：** ch03 完成状态

**步骤：**

1. 运行 ch03 全量测试、race、vet 和 build，记录基线。
2. 使用 fake Provider 固定以下响应脚本：
   - 单轮纯文本。
   - thinking + 正文。
   - 一轮多个 read。
   - read → write → read。
   - plan-only 请求 write。
   - Provider 阻塞后取消。
3. 添加终端事件唯一性与 Trace 无悬空调用断言。
4. 确认新增测试在实现前按预期失败，不修改旧测试语义。

**验证：**

```bash
go test ./internal/agent ./internal/tui -run 'TestReAct|TestPlanOnly|TestAgentEvents' -count=1
```

## T2：扩展 Provider thinking 事件

**文件：**

- `internal/llm/provider.go`
- `internal/llm/anthropic.go`
- `internal/llm/openai.go`
- `internal/llm/anthropic_test.go`
- `internal/llm/openai_test.go`

**依赖：** T1

**步骤：**

1. 给 `llm.StreamEvent` 增加 `ThinkingDelta`。
2. 给 `StreamRequest` 增加 `AdditionalInstruction`，只支持单段固定附加指令。
3. Provider 只在该字段非空时附加到现有 SystemPrompt。
4. Anthropic 模拟 SSE 覆盖分段 thinking、signature、redacted thinking 与正文。
5. Anthropic 转发可见 thinking delta，同时继续聚合完整 reasoning block。
6. OpenAI-compatible 模拟 SSE 覆盖分段 `reasoning_content`。
7. OpenAI Provider 同时转发 thinking delta并保留后续请求回传。
8. 标准 OpenAI 缺少 reasoning 字段时不产生空事件。
9. Provider 错误和纯文本流式行为保持不变。

**验证：**

```bash
go test ./internal/llm -run 'Anthropic|OpenAI' -race -count=1
```

## T3：定义 ReAct 状态、事件与决策函数

**文件：**

- `internal/agent/agent.go`
- `internal/agent/agent_test.go`

**依赖：** T1、T2

**步骤：**

1. 定义 `RunMode`、`RunOptions`、`AgentState` 和新的事件类型。
2. Event 增加 Mode、State、Iteration 和 CallIndex。
3. 实现无副作用的 `decide(completion, counters)`。
4. 表驱动覆盖：
   - end_turn 无工具。
   - stop 无工具。
   - 未知 stop reason 无工具。
   - tool_use 有工具。
   - 终止原因与工具调用冲突。
   - 第 13 个 Iteration。
   - 第 25 个 ToolCall。
5. 保证 terminal event 只能是 final、cancelled、error 三者之一。
6. 保留现有 ApprovalRequest 所需字段。

**验证：**

```bash
go test ./internal/agent -run 'TestDecision|TestTerminalEvent|TestRunMode' -count=1
```

## T4：将现有循环整理为 ReAct Runner

**文件：**

- `internal/agent/agent.go`
- `internal/agent/agent_test.go`

**依赖：** T3

**步骤：**

1. Run 开始时发送一次 user_message。
2. Provider 流期间转发 thinking_delta 和 model_text_delta。
3. 每次完整 Completion 后进入 deciding。
4. 有工具调用时执行并回填，随后进入下一 Iteration。
5. 无工具调用时只使用终止 Iteration 正文形成 Reply。
6. 中间 Iteration 正文保留在 Trace，但不拼入最终 Reply。
7. Provider 错误、空 Completion、停止原因冲突走 error 终态。
8. 保持每轮只初始化 `search_tools` 的 ch03 语义。

**验证：**

```bash
go test ./internal/agent -run 'TestReAct|TestIntermediateText|TestToolDiscovery' -race -count=1
```

## T5：实现工具访问分类

**文件：**

- `internal/tool/access.go`
- `internal/tool/access_test.go`

**依赖：** T1

**步骤：**

1. 定义 `AccessRead` 与 `AccessWrite`。
2. 将 `search_tools`、`read_file`、`glob`、`grep` 分类为 read。
3. 将 `write_file`、`edit_file`、`bash` 分类为 write。
4. 未知和空名称默认 write。
5. 不修改现有 Tool interface 和六个工具实现。

**验证：**

```bash
go test ./internal/tool -run TestAccessMode -race -count=1
```

## T6：实现读并发与写屏障 Scheduler

**文件：**

- `internal/agent/scheduler.go`
- `internal/agent/scheduler_test.go`
- `internal/agent/agent.go`

**依赖：** T4、T5

**步骤：**

1. 将相邻 read 合并成 batch，每个 write 形成独立 batch。
2. 使用可控阻塞假工具证明两个 read 真正重叠。
3. 证明 write 与任何 read/write 都不重叠。
4. 证明 write 后的 read 不会提前执行。
5. read worker 只执行工具并回传 indexed result。
6. 协调器按实际完成顺序发送 result 事件。
7. 预分配结果槽位，按模型原调用顺序回填 ToolResults。
8. 单个 read 失败不取消同 batch 其他 read。
9. batch 结束后统一合并 search_tools 激活结果。
10. race 测试下无共享状态写冲突。

**验证：**

```bash
go test ./internal/agent -run 'TestScheduler|TestReadBatch|TestWriteBarrier' -race -count=1
```

## T7：加入执行 hook 并保留最小确认

**文件：**

- `internal/agent/agent.go`
- `internal/agent/scheduler.go`
- `internal/agent/agent_test.go`
- `internal/tui/stream.go`

**依赖：** T6

**步骤：**

1. 定义 `ToolExecution` 和 `ToolHooks`。
2. 在 Executor 前调用 BeforeTool。
3. BeforeTool 返回错误时形成工具错误结果，不升级为 Run 错误。
4. Executor 返回后调用 AfterTool，成功和失败均覆盖。
5. hook 接收同一个 Run context。
6. 保留 ch03 写类逐次确认，可通过现有适配或 BeforeTool 等价路径工作。
7. 不实现持久授权、风险评分、规则配置和 hook 链。

**验证：**

```bash
go test ./internal/agent ./internal/tui -run 'TestToolHook|TestApproval' -race -count=1
```

## T8：实现 plan-only

**文件：**

- `internal/agent/agent.go`
- `internal/agent/scheduler.go`
- `internal/agent/agent_test.go`
- `internal/prompt/prompt.go`
- `internal/prompt/prompt_test.go`

**依赖：** T6、T7

**步骤：**

1. 零值 Mode 归一化为 act，拒绝未知 Mode。
2. 添加固定 plan-only 最小指令。
3. 通过 `AdditionalInstruction` 传递模式指令；act 模式保持空值。
4. plan-only 的 read 工具正常执行。
5. write/edit/bash 在 hook、审批和 Executor 之前拦截。
6. 未知工具按 write 拦截。
7. 拦截结果使用 `IsError:true` 并说明当前为 plan-only。
8. 将结果回填模型，直到模型输出无工具的计划。
9. 输出计划时发送 `plan_ready`，等待用户审批，不发送整个任务的 `final_reply`。
10. 批准后保留 Trace 和工具激活状态，在同一个 Run 中自动切换 act 并继续 ReAct。
11. 拒绝或取消后不进入 act，工作区保持不变。
12. 计划批准不跳过具体写工具的逐次确认。

**验证：**

```bash
go test ./internal/agent ./internal/prompt -run 'TestPlanOnly|TestModePrompt' -race -count=1
```

## T9：实现取消、deadline 与 Trace 收尾

**文件：**

- `internal/agent/agent.go`
- `internal/agent/scheduler.go`
- `internal/agent/agent_test.go`
- `internal/agent/scheduler_test.go`

**依赖：** T4、T6、T8

**步骤：**

1. 测试 Provider 流阻塞时取消。
2. 测试并发 read batch 中途取消。
3. 测试 write 执行和审批等待时取消。
4. 测试父 context deadline。
5. 取消后不再启动后续 batch 或 Iteration。
6. 等待已启动 worker 退出后关闭事件 channel。
7. 给未配对 ToolCall 补取消 ToolResult。
8. 取消只发送 cancelled，不发送 final 或 error。
9. deadline 的终态和错误原因可识别。
10. 使用 goroutine 计数、可控 channel 和 race 测试排除明显泄漏。

**验证：**

```bash
go test ./internal/agent -run 'TestCancel|TestDeadline|TestTraceConsistency' -race -count=1
```

## T10：适配 TUI 模式与事件

**文件：**

- `internal/tui/tui.go`
- `internal/tui/stream.go`
- `internal/tui/view.go`
- `internal/tui/tui_test.go`

**依赖：** T3、T4、T8、T9

**步骤：**

1. TUI 保存当前 RunMode，默认 act。
2. idle 下 `/plan` 与 `/act` 只切换模式，不请求模型。
3. running/confirming 时禁止切换。
4. 状态栏显示 plan-only。
5. 分别处理 user、thinking、text、tool start、tool result、tool approval、plan ready、final、cancelled 和 error。
6. thinking 默认只显示状态或折叠内容，不混入最终正文。
7. 工具调用前的中间正文进入 scrollback，不拼入最终 Reply。
8. 计划批准后自动显示 act，并继续消费同一个 Run 的事件。
9. running/confirming 下 Ctrl+C 取消 Run 并恢复 idle；idle 下 Ctrl+C 退出。
10. 保持 provider 选择、窗口 resize、Markdown 和输入行为。

**验证：**

```bash
go test ./internal/tui -race -count=1
```

## T11：全量自动化回归

**文件：**

- 所有受影响测试

**依赖：** T2–T10

**步骤：**

1. 执行 gofmt。
2. 执行包级 agent、llm、tool、tui race 测试。
3. 执行全量 race。
4. 执行 vet 与 build。
5. 确认 `go mod tidy` 不产生变化。
6. 确认 ch03 动态发现、审批、DeepSeek reasoning 和 Claude thinking 测试仍通过。
7. 确认没有新增依赖或配置字段。

**验证：**

```bash
gofmt -l .
go test ./internal/tool ./internal/llm ./internal/agent ./internal/tui -race -count=1
go test ./... -race -count=1
go vet ./...
go build ./...
```

## T12：tmux 真实端到端验收

**文件：**

- `docs/ch04/checklist.md`

**依赖：** T11

**步骤：**

1. 在 tmux 中启动最新 MewCode。
2. act 模式提出需要多个 read 工具的真实项目问题。
3. 观察 thinking、正文、工具开始、工具结果与最终回复事件。
4. 验证工具循环至少包含两个 Iteration。
5. 输入 `/plan`，请求一个会修改文件的任务。
6. 验证 read 可以执行，write 被拦截，文件保持不变，并显示计划审批。
7. 批准计划，确认自动切换 act、继续同一任务，并对具体写工具再次确认。
8. 批准写工具，确认完成修改、验证并输出最终回复。
9. 发起可安全取消的长任务并按 Ctrl+C，确认回到 idle 且无残留进程和悬空状态。
10. 取消后再发送一条普通请求，确认会话仍可用。
11. 输入 `/exit`，清理 tmux 和临时文件。
12. 按真实结果更新 checklist，不把模型未触发的路径伪造为通过。

**验证：**

```bash
tmux new-session -s mewcode-ch04
mewcode
```

## 依赖关系

```text
T1 ──┬── T2 ── T3 ── T4 ──┬── T6 ── T7 ── T8 ──┐
     └────────── T5 ────────┘                    │
                          T4 ── T6 ── T9 ─────────┤
                          T3 ── T4 ── T8 ── T10 ──┤
                                                  ▼
                                                 T11 ── T12
```

## 完成定义

ch04 只有同时满足以下条件才算完成：

- T1–T12 全部完成或记录明确外部阻塞。
- ReAct 循环拥有可验证状态与唯一终端事件。
- 事件流覆盖用户、thinking、正文、工具、最终、取消和错误。
- 连续 read 并发，write 屏障不被跨越。
- plan-only 不产生工作区修改。
- 取消和 deadline 后无悬空调用或明显 goroutine/进程泄漏。
- ch03 能力无回归。
- 全量 race、vet 和 build 通过。
- checklist 按真实自动化和 tmux 结果填写。
