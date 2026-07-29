# ch05 模块化提示词与缓存验收清单

> 状态：`[ ]` 未执行，`[x]` 通过，`[!]` 失败，`[-]` 外部阻塞。

## A. 固定提示词

- [x] A1：固定指令拆分为七个职责模块。
- [x] A2：模块按 Priority、ID 确定性排序。
- [x] A3：重复 ID、空 ID 或空内容返回明确错误。
- [x] A4：固定模块不包含 cwd、时间、Git、模式或轮次。
- [x] A5：现有工作区工具行为要求没有回归。

## B. 动态 instruction

- [x] B1：存在协议无关 `instruction` role。
- [x] B2：消息使用 `<system-reminder type="...">` 标签。
- [x] B3：标签属性和正文完成安全转义。
- [x] B4：OpenAI-compatible 映射为带标签的 user 消息，并由固定规则声明其运行时 instruction 语义。
- [x] B5：Anthropic 映射为带标签的 user block。
- [x] B6：instruction 不进入 Trace 和 Conversation。

## C. 环境上下文

- [x] C1：每个 Run 采集一次环境并跨 Iteration 保持一致。
- [x] C2：包含 cwd、OS、arch、时间和时区。
- [x] C3：Git 工作树包含分支和简短状态。
- [x] C4：非 Git 目录或 Git 不可用不导致 Run 失败。
- [x] C5：环境位于历史和当前用户消息之前。

## D. 模式与工具提醒

- [x] D1：plan-only 第 1、5、9 轮使用完整指令。
- [x] D2：其他 plan-only 轮次使用精简指令。
- [x] D3：切换 act 后不再注入 plan-only。
- [x] D4：新增工具在下一轮收到一次上线提醒。
- [x] D5：提醒不会作为用户输入显示或被保存。
- [x] D6：每个 Run 首轮提醒历史工具不会自动继承激活状态。

## E. 工具规则

- [x] E1：全局规则要求优先专用工具而不是 bash。
- [x] E2：全局规则要求编辑或覆盖前先读。
- [x] E3：`edit_file` 描述重复读取前置要求。
- [x] E4：`write_file` 描述限制覆盖已有文件。
- [x] E5：`bash` 描述要求存在专用工具时不用 shell 代替。
- [x] E6：工具 schema 和执行结果未改变。

## F. 缓存协议

- [x] F1：Anthropic 固定 system 存在 cache breakpoint。
- [x] F2：Anthropic 最后一个工具存在 cache breakpoint。
- [x] F3：Anthropic cache creation/read token 被解析。
- [x] F4：OpenAI-compatible 请求 streaming usage。
- [x] F5：OpenAI cached/cache-write token 被解析。
- [x] F6：DeepSeek prompt cache hit/miss 字段被兼容解析。
- [x] F7：缺失缓存字段时保持零值且不报错。

## G. Agent 与 TUI

- [x] G1：每个有效 Usage 产生 `cache_usage` 事件。
- [x] G2：TurnResult 聚合整次 Run Usage。
- [x] G3：TUI 只展示真实非零缓存指标。
- [x] G4：纯文本、工具调用、plan-only、取消和审批行为无回归。

## H. 自动化验证

- [x] H1：`gofmt -l .` 无输出。
- [x] H2：`go test ./internal/prompt ./internal/llm ./internal/agent ./internal/tool ./internal/tui -race -count=1` 通过。
- [x] H3：`go test ./... -race -count=1` 通过。
- [x] H4：`go vet ./...` 无告警。
- [x] H5：`go build ./...` 成功。
- [x] H6：`go.mod` 与 `go.sum` 未改变。

## I. tmux 真实端到端

- [x] I1：tmux 中启动最新 MewCode。
- [x] I2：真实请求能够读取当前工作区并正确回答。
- [x] I3：模型优先使用专用文件工具而不是 bash。
- [x] I4：plan-only 仍读取、输出计划并等待批准。
- [x] I5：真实响应返回缓存字段时能够观察到非零指标。
- [-] I6：供应商已返回缓存字段，本次无需验证缺失字段的真实降级；零值路径由自动化测试覆盖。
- [x] I7：`/exit` 正常退出并清理 tmux 会话。
- [x] I8：OpenAI-compatible 后端能够从运行时 instruction 准确回答 cwd、OS/架构和 Git 分支，且不把环境提醒当作用户问题。

## 验收记录

- 日期：2026-07-29
- Go 版本：`go1.26.5 darwin/arm64`
- Provider：DeepSeek，`protocol: openai`，`deepseek-v4-flash`
- 自动化结果：`gofmt`、全量 `go test ./... -race -count=1`、`go vet ./...`、`go build ./...` 均通过；未新增依赖，`go.mod` 与 `go.sum` 未修改。
- 真实行为结果：最终构建先调用 `search_tools` 激活 `read_file`，随后并发读取 `hello.txt` 与 `note.txt` 并正确报告内容，全程未用 bash。plan-only 请求先发现并读取 `docs/ch05/spec.md`，随后输出计划和审批提示；拒绝后未修改工作区。兼容修复后，模型无需调用工具即可准确回答 cwd `/Users/yida/项目/MewCode`、OS/架构 `darwin/arm64` 和 Git 分支 `fix/ch05-environment-instruction`。
- 缓存结果：DeepSeek 真实流多轮返回非零缓存字段，TUI 显示过 `read 384, write 596`、`read 384, write 1486` 等指标，证明字段解析和展示链路生效。命中量由供应商决定，不作为行为正确性的判据。
- 未通过项：无。
- 外部阻塞项：I6 的真实缺失字段场景未发生；自动化已覆盖字段缺失零值降级。
- 已知限制：
  - Git 不可用或当前目录不是工作树时，环境消息中的 Git 状态降级为 `unavailable`；临时非 Git 目录测试已覆盖该路径。
  - Anthropic Messages API 没有独立 instruction 对话角色，因此动态 instruction 映射为带 `<system-reminder>` 标签的 user text block。
  - prompt cache 命中取决于供应商的最小 token、TTL 和淘汰策略；MewCode 只能稳定前缀、设置协议断点并报告真实字段。
