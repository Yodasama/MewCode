# ch04 ReAct Agent 循环验收清单

> 状态：`[ ]` 未执行，`[x]` 通过，`[!]` 失败，`[-]` 外部阻塞。
>
> 只有实际执行并观察结果后才能勾选。失败与阻塞项必须写入验收记录。

## P. 验收前置条件

- [x] P1：ch03 checklist 已全部通过。
- [x] P2：当前工作目录为 MewCode 项目根目录。
- [x] P3：Go 版本满足 `go.mod`。
- [x] P4：自动化测试不依赖真实 API key 或外部网络。
- [x] P5：真实 API 验收只读取现有配置，不打印或记录 api_key。
- [x] P6：没有新增依赖和 YAML 配置字段。

## A. 范围与兼容性

- [x] A1：ch04 是对现有 Agent Loop 的增量修改，没有重写工具系统。
- [x] A2：六个基础工具的输入、输出、路径边界和超时语义未改变。
- [x] A3：Anthropic、OpenAI 和 DeepSeek-compatible Provider 均继续可用。
- [x] A4：DeepSeek 仍使用 `protocol: openai`。
- [x] A5：ch03 的动态 search_tools 与写类确认没有回归。
- [x] A6：未实现复杂 prompt、完整权限、子 Agent 或其他非目标。
- [x] A7：修改文件均能直接追溯到 ch04 需求。

## B. ReAct 状态机

- [x] B1：一条用户请求对应一个 Run。
- [x] B2：一次 Provider 请求对应一个 Iteration。
- [x] B3：纯文本响应经过 calling_model → deciding → finalizing → completed。
- [x] B4：含工具响应经过 calling_model → deciding → executing → calling_model。
- [x] B5：状态只由 Agent 协调 goroutine 修改。
- [x] B6：非法状态转换被测试捕获或返回明确错误。
- [x] B7：end_turn 且无工具调用时结束。
- [x] B8：无工具调用时结束，即使停止原因不是已知终止值。
- [x] B9：工具调用与冲突终止原因同时出现时不执行工具并报告协议错误。
- [x] B10：第 13 个 Iteration 前停止。
- [x] B11：第 25 个 ToolCall 前停止。
- [x] B12：每个 Run 恰好产生一个终端状态。

## C. 统一事件流

- [x] C1：Run 返回只读事件 channel。
- [x] C2：user_message 每个 Run 只发送一次。
- [x] C3：thinking_delta 按流式增量发送。
- [x] C4：model_text_delta 按流式增量发送。
- [x] C5：tool_call_started 包含 Iteration、CallIndex 和完整 ToolCall。
- [x] C6：tool_result 包含原 CallIndex 和 ToolResult。
- [x] C7：approval_required 继续支持 ch03 确认流程。
- [x] C8：成功只发送一次 final_reply。
- [x] C9：取消只发送一次 cancelled，不同时发送 final_reply 或 error。
- [x] C10：不可恢复错误只发送一次 error。
- [x] C11：终端事件后 channel 关闭且无后续事件。
- [x] C12：消费者取消 context 后，Agent 不阻塞在事件发送。
- [x] C13：事件中的指针和 JSON 参数没有共享可变数据竞态。

## D. Provider Thinking

- [x] D1：`llm.StreamEvent` 提供统一 ThinkingDelta。
- [x] D2：Anthropic thinking delta 实时转发。
- [x] D3：Anthropic signature 和 redacted thinking 仍完整保留。
- [x] D4：redacted thinking 不作为可见文本事件输出。
- [x] D5：DeepSeek reasoning_content 实时转发。
- [x] D6：DeepSeek reasoning_content 在工具回填后的请求中继续保留。
- [x] D7：标准 OpenAI 无 reasoning 字段时不产生空 thinking 事件。
- [x] D8：thinking 不拼入最终 Reply。
- [x] D9：Provider 纯文本流式回归通过。
- [x] D10：AdditionalInstruction 只在非空时附加到现有 SystemPrompt。
- [x] D11：act 模式不发送 plan-only 附加指令。

## E. 工具分类

- [x] E1：search_tools 为 read。
- [x] E2：read_file 为 read。
- [x] E3：glob 为 read。
- [x] E4：grep 为 read。
- [x] E5：write_file 为 write。
- [x] E6：edit_file 为 write。
- [x] E7：bash 为 write。
- [x] E8：未知和空工具名默认 write。
- [x] E9：分类没有修改现有 Tool interface。

## F. 并发读与写屏障

- [x] F1：连续两个 read 工具确实重叠执行。
- [x] F2：一个 read 失败不取消同批其他 read。
- [x] F3：read batch 全部结束后才进入 write。
- [x] F4：write 执行时没有其他 read 或 write 在运行。
- [x] F5：多个 write 严格串行。
- [x] F6：write 后的 read 不提前到 write 之前。
- [x] F7：示例 `read A, read B, write C, read D, read E, write F` 按批准屏障执行。
- [x] F8：工具开始事件按模型调用顺序发送。
- [x] F9：并发结果事件可以按实际完成顺序发送。
- [x] F10：回填模型的 ToolResults 保持原调用顺序。
- [x] F11：Trace 中 ToolResults 保持原调用顺序。
- [x] F12：search_tools 激活集合只由协调器合并。
- [x] F13：同响应中的未激活工具不能依赖并列 search_tools 绕过校验。
- [x] F14：Scheduler race 测试无数据竞争。

## G. 执行 Hook

- [x] G1：BeforeTool 在审批和 Executor 前调用。
- [x] G2：BeforeTool 能读取 Mode、Iteration、CallIndex 和 ToolCall。
- [x] G3：BeforeTool 错误转成 ToolResult，不终止整个 Run。
- [x] G4：Executor 成功或失败返回后均调用 AfterTool。
- [x] G5：AfterTool 收到 Executor 的最终 ToolResult。
- [x] G6：hook 使用 Run context，取消后不继续等待。
- [x] G7：未实现 hook 链、策略配置或持久权限。
- [x] G8：ch03 写类逐次确认仍然工作。
- [x] G9：被 plan guard、BeforeTool 或用户确认拦截的调用不产生 tool_call_started。
- [x] G10：被拦截调用仍产生错误 tool_result。

## H. Plan-only

- [x] H1：Mode 零值默认为 act。
- [x] H2：未知 Mode 在调用 Provider 前失败。
- [x] H3：plan-only 只加入固定最小模式指令。
- [x] H4：plan-only 可以执行 search_tools、read_file、glob、grep。
- [x] H5：plan-only 不执行 write_file。
- [x] H6：plan-only 不执行 edit_file。
- [x] H7：plan-only 不执行 bash。
- [x] H8：未知工具在 plan-only 中按 write 拦截。
- [x] H9：write 拦截发生在 hook、审批和 Executor 之前。
- [x] H10：拦截结果为 `IsError:true`，并说明当前处于 plan-only。
- [x] H11：拦截结果回填模型，模型可以继续生成计划。
- [x] H12：计划完成时发送 `plan_ready`，不误发整个任务的 `final_reply`。
- [x] H13：批准后保留 Trace，在同一个 Run 中自动切换 act。
- [x] H14：批准后的 Provider 请求不再携带 plan-only 指令。
- [x] H15：拒绝或取消计划后不进入 act。
- [x] H16：批准计划不跳过具体写工具的逐次确认。
- [x] H17：计划批准前工作区内容保持不变。

## I. TUI / CLI 模式与展示

- [x] I1：默认状态为 act。
- [x] I2：idle 输入 `/plan` 切换 plan-only，不请求模型。
- [x] I3：idle 输入 `/act` 恢复 act，不请求模型。
- [x] I4：running 和 confirming 时不能切换模式。
- [x] I5：状态栏清晰显示 plan-only。
- [x] I6：thinking 默认折叠或只显示状态，不混入正文。
- [x] I7：中间 Iteration 文本可以展示，但不重复成为最终回复。
- [x] I8：工具开始、结果、审批、取消和错误事件均有对应显示。
- [x] I9：Agent 运行期间不能提交第二条普通消息。
- [x] I10：纯文本 SSE 与最终 Markdown 渲染不回归。
- [x] I11：provider 选择、窗口 resize 和多行输入不回归。
- [x] I12：计划审批界面明确提示是否自动进入 ACT。
- [x] I13：批准计划后状态栏自动恢复 act，无需重新输入 `/act`。

## J. 取消、超时与一致性

- [x] J1：Provider streaming 期间 cancel 能结束 Run。
- [x] J2：并发 read batch 期间 cancel 能结束所有 worker。
- [x] J3：write 工具期间 cancel 能结束执行。
- [x] J4：审批等待期间 cancel 不阻塞。
- [x] J5：父 context deadline 能终止 Run。
- [x] J6：单工具 Executor timeout 继续生效。
- [x] J7：取消后不启动后续 batch。
- [x] J8：取消后不启动下一 Iteration。
- [x] J9：取消前已启动 worker 全部退出后才关闭事件 channel。
- [x] J10：取消时为未配对 ToolCall 补错误 ToolResult。
- [x] J11：取消 Trace 不包含悬空 tool call。
- [x] J12：达到上限的 Trace 不包含悬空 tool call。
- [x] J13：取消不产生 final_reply。
- [x] J14：Bash 取消后无残留测试子进程。
- [x] J15：race 测试无竞态或明显 goroutine 泄漏。
- [x] J16：running/confirming 下 Ctrl+C 取消后回到 idle。
- [x] J17：idle 下 Ctrl+C 正常退出程序。

## K. Trace 与最终回复

- [x] K1：Trace 保持 Provider 可重放的角色顺序。
- [x] K2：每个 assistant tool call 有且只有一个对应 ToolResult。
- [x] K3：并发工具不改变 Trace 中 ToolResult 顺序。
- [x] K4：中间 Iteration 正文保存在 Trace。
- [x] K5：`TurnResult.Reply` 只包含终止 Iteration 正文。
- [x] K6：工具前说明文字不会与最终回复重复拼接。
- [x] K7：成功 Run 的完整 Trace 进入 Conversation。
- [x] K8：失败和取消提供可诊断、可重放的部分 Trace，但不伪装为成功回复。
- [x] K9：Conversation Messages 深拷贝回归通过。
- [x] K10：结构完整的失败和取消 Trace 延续 ch03 行为保存在进程内 Conversation。

## L. 自动化验证

- [x] L1：`gofmt -l .` 无输出。
- [x] L2：`go mod tidy` 前后 `go.mod`、`go.sum` 不变。
- [x] L3：`go test ./internal/tool -race -count=1` 通过。
- [x] L4：`go test ./internal/llm -race -count=1` 通过。
- [x] L5：`go test ./internal/agent -race -count=1` 通过。
- [x] L6：`go test ./internal/tui -race -count=1` 通过。
- [x] L7：`go test ./... -race -count=1` 通过。
- [x] L8：`go vet ./...` 无告警。
- [x] L9：`go build ./...` 成功。
- [x] L10：测试无 panic、race、明显 goroutine 或子进程泄漏。
- [x] L11：没有读取、打印或记录真实 api_key。

## M. tmux 真实端到端

- [x] M1：tmux 中启动最新 `mewcode`。
- [x] M2：act 模式完成至少两个 Iteration 的真实 ReAct 请求。
- [x] M3：真实请求触发多个 read 工具并得到正确最终回复。
- [x] M4：TUI 显示 thinking、正文、工具开始和工具结果。
- [x] M5：输入 `/plan` 后状态栏显示 plan-only。
- [x] M6：plan-only 请求修改文件时可以先读取项目。
- [x] M7：plan-only 中 write/edit/bash 未执行且工作区不变。
- [x] M8：plan-only 输出计划并显示 `[y/N]` 审批。
- [x] M9：批准计划后自动切换 act，并在同一个任务中继续调用工具。
- [x] M10：计划批准后，具体 write/edit/bash 仍单独请求确认。
- [x] M11：批准具体写工具后完成修改、验证并输出最终回复。
- [x] M12：长任务 Ctrl+C 后停止且没有残留测试进程。
- [x] M13：取消后可以正常退出或开始新请求。
- [x] M14：`/exit` 正常恢复终端。
- [x] M15：tmux 会话和验收临时文件已清理。

## N. 文档一致性

- [x] N1：实现与 `docs/ch04/spec.md` 一致。
- [x] N2：实现与 `docs/ch04/plan.md` 一致。
- [x] N3：`docs/ch04/tasks.md` 的 T1–T12 均完成或记录阻塞。
- [x] N4：未实现非目标能力。
- [x] N5：所有失败、阻塞和已知限制写入验收记录。

## 验收记录

- 日期：2026-07-28
- Go 版本：`go1.26.5 darwin/arm64`
- Provider：DeepSeek，使用 `protocol: openai`
- 自动化结果：`gofmt`、`go mod tidy` 稳定性检查、分包 race、全量 race、`go vet`、`go build` 均通过。
- act ReAct 结果：真实请求经 `search_tools` 激活工具，并读取 `go.mod` 与 `cmd/mewcode/main.go`；最终正确说明 module 和入口流程。
- plan→act 结果：状态栏显示 `PLAN`，先用 `glob` 检查根目录并输出计划；批准计划后自动切换 act，在同一个 Run 中请求 `write_file` 确认，批准后写入并用 `read_file` 验证 `plan-act-loop-ok`，最终回复确认任务完成。
- 取消结果：真实 `bash sleep 30` 经确认后执行，Ctrl+C 返回 `Cancelled` 和 idle，无残留 `sleep`；随后新请求正常回答，`/exit` 正常退出。
- 未通过项：无。
- 外部阻塞项：无。
- 已知限制：
  - `bash` 仍不是 OS 沙箱，按 write 分类只影响调度和模式拦截。
  - read 并发只发生在相邻 read 调用之间，不跨 write 屏障重排。
  - plan-only 是执行限制，不是形式化证明；模型输出的计划仍需用户判断。
  - hook 只是扩展点，不提供完整权限策略。
  - 调用方若停止消费事件，必须同时取消 context。
