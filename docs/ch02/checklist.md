# 多协议 LLM 终端对话客户端 Checklist

> 验收状态约定：`[ ]` 未执行，`[x]` 通过，`[!]` 失败，`[-]` 因外部条件阻塞。
> 开发完成后在本文件逐项标记，并在末尾记录实际命令、tmux 会话和必要说明。

## 验收前置条件

- [x] `go version` 为 Go 1.26.x。
- [x] 真实 `.mewcode/config.yaml` 已被 `.gitignore` 忽略。
- [-] 至少有一个可用的 Anthropic 测试配置。（未提供真实 API key；本地兼容 SSE 已通过）
- [-] 至少有一个可用的 OpenAI 或 OpenAI-compatible 测试配置。（未提供真实 API key；本地兼容 SSE 已通过）
- [x] 未把任何真实 `api_key` 写入源码、测试、文档或验收记录。

## A. 构建与自动化测试

- [x] A1：`gofmt -l .` 不输出任何 Go 文件。
- [x] A2：`go build ./...` 成功。
- [x] A3：`go vet ./...` 无告警。
- [x] A4：`go test ./... -race` 全部通过，无 race、panic 或 goroutine 泄漏迹象。
- [x] A5：配置测试覆盖合法配置、文件缺失、非法 YAML、空 providers、必要字段缺失和非法 protocol。
- [x] A6：conversation 测试证明 user/assistant 顺序正确，且 `Messages()` 返回副本。
- [x] A7：Anthropic 模拟 SSE 测试证明 system、完整历史、model、stream、thinking budget 和 max_tokens 请求字段正确。
- [x] A8：Anthropic 模拟 SSE 同时包含 thinking/text delta 时，只向上层输出正文。
- [x] A9：OpenAI 模拟 SSE 测试证明 system、完整历史、model、stream 请求字段正确，正文增量顺序不变。
- [x] A10：两种适配器在 HTTP 错误与 context 取消时均以有限时间结束，不阻塞 channel 发送。

## B. 配置行为

- [x] B1：配置项严格支持六个字段：`name`、`protocol`、`model`、`base_url`、`api_key`、`thinking`。
- [x] B2：`thinking` 缺省时按 false 处理；`base_url` 为空时使用 SDK 默认端点。
- [x] B3：缺密钥、缺模型、缺名称或非法 protocol 时，启动给出包含字段位置的可读错误并非零退出。
- [x] B4：配置文件缺失或 YAML 无法解析时，不出现 panic 堆栈。
- [x] B5：错误输出、界面和测试日志均不显示 `api_key`。
- [x] B6：单 provider 配置启动后直接进入对话。
- [x] B7：多 provider 配置启动后显示方向键列表，每项只展示 name 和 model。
- [x] B8：选择第二个 provider 后，状态栏显示对应 name/model。
- [x] B9：配置自定义 `base_url` 时，请求实际发送到该端点。
- [x] B10：当前目录无项目配置时回退到 `~/.mewcode/config.yaml`；项目配置存在时优先使用项目配置。

## C. Provider 与会话行为

- [x] C1：TUI 仅依赖统一 `Provider` 接口，切换 protocol 不需要修改 TUI 或 conversation。
- [x] C2：每轮请求都包含内置 system prompt、此前成功历史和当前 user 消息。
- [x] C3：Anthropic `thinking:true` 发出 budget=10000、max_tokens=16000 的请求。
- [x] C4：Anthropic thinking 内容不出现在动态区、定型回复或 conversation 历史。
- [x] C5：OpenAI 使用 Chat Completions 流式接口，配置中的 thinking 不改变请求。
- [x] C6：请求成功后才将当前 user 与完整 assistant 回复依次写入历史。
- [x] C7：鉴权或模型错误后，该失败 user 消息不进入下一轮模型上下文。
- [-] C8：连续两轮真实对话中，第二轮能正确引用第一轮信息。（本地兼容 SSE 两轮通过；真实 API key 未提供）
- [x] C9：退出并重新启动后，上一进程的对话历史不存在。

## D. TUI 布局与交互

- [x] D1：启动只显示一次 ASCII 猫、`MewCode v0.1.0`、cwd 和就绪提示。
- [x] D2：空闲动态区包含带 `❯` 的输入框和状态栏，状态栏左侧 name、右侧 model。
- [x] D3：Enter 提交非空文本并清空输入框；空白输入不发请求。
- [x] D4：Alt+Enter 插入换行，随后 Enter 将多行文本作为一条消息提交。
- [x] D5：请求发出后立即显示 spinner 与 `Imagining… (Ns)`，首个正文增量前秒数持续增加。
- [x] D6：正文以多个可观察增量逐步出现，而不是等待完整回复后一次显示。
- [x] D7：流式期间正文保持纯文本；结束后整段重新渲染为 Markdown。
- [x] D8：代码块、列表和强调在定型回复中可辨认，并显示本轮总耗时。
- [x] D9：streaming 期间不能提交第二条请求，但 spinner、计时和流式文本继续更新。
- [x] D10：请求错误以“错误文字 + 可区分样式”显示，不能只依赖红色，程序保持运行。
- [x] D11：错误结束后输入框恢复可用，可以再次提交。
- [x] D12：完成的 user、assistant 和 error 块进入终端原生 scrollback；动态区不重复保存完成块。
- [x] D13：tmux copy mode 能回看多轮完成内容；退出后历史文本仍留在终端缓冲区。
- [x] D14：缩窄和放宽终端后，输入框、状态栏、流式文本和 Markdown 重新适配宽度。
- [x] D15：长 URL 和长错误文本换行显示，不被静默截断。
- [x] D16：输入 `/exit` 后正常退出并恢复终端。
- [x] D17：空闲和 streaming 状态按 Ctrl+C 均能取消 context、正常退出并恢复终端。
- [x] D18：界面与错误输出中不存在 tool、MCP、文件编辑或权限确认入口。

## E. tmux 端到端场景

### E1：Anthropic extended thinking 多轮

- [-] 使用单条 Anthropic、`thinking:true` 配置启动，直接进入对话。（本地 Anthropic-compatible SSE 通过；真实 key 未提供）
- [-] 第一轮输入：“记住暗号是蓝鲸，并用 Markdown 列出两个 Go 优点。”（本地兼容端点通过）
- [-] 观察 spinner、递增计时、逐步正文和最终 Markdown 列表。（本地兼容端点通过）
- [-] 第二轮输入：“我刚才的暗号是什么？”回答能引用“蓝鲸”。（本地兼容端点通过，服务日志 messages=3）
- [-] 全程未显示 thinking 内容。（本地 thinking delta 过滤通过）
- [x] `/exit` 后终端状态正常。

### E2：OpenAI 流式 Markdown

- [-] 使用 OpenAI 配置启动。（本地 OpenAI-compatible SSE 通过；真实 key 未提供）
- [-] 输入：“给出一个 Go hello world 代码块，再列出两条说明。”（本地兼容端点通过）
- [-] 观察多个流式增量；结束后代码块与列表正确定型。（本地兼容端点通过）
- [x] 状态栏显示所选 OpenAI provider 的 name/model。
- [x] Ctrl+C 后终端状态正常。

### E3：多 provider 选择

- [x] 使用至少两条配置启动，先看到 provider 选择列表。
- [x] 用上下方向键选择第二项并按 Enter。
- [x] 进入对话后状态栏与第二项配置一致。
- [x] 发起一轮对话并正常完成。

### E4：错误恢复与失败历史隔离

- [x] 使用错误 key 发起请求，出现可读错误，程序不退出。
- [x] 错误中不包含 key，不出现 panic 堆栈。
- [x] 输入框恢复可用。
- [x] 通过模拟服务或修正配置后重新验证：后续请求体不包含失败轮次。

### E5：兼容端点与窗口适配

- [x] 使用非默认 `base_url` 的兼容端点完成一轮流式对话。
- [x] 流式过程中调整 tmux pane 宽度，布局无重叠或永久残影。
- [x] 完成多轮后进入 tmux copy mode，可回看所有已完成消息。

## 验收记录

- 日期：2026-07-27
- Go 版本：go1.26.5 darwin/arm64
- 构建命令与结果：`go build ./...`，通过
- 测试命令与结果：`go test ./... -race -count=1`，6 个 package 全部通过；`go vet ./...`，通过
- tmux 会话名：`mewcode-e2e`、`mewcode-openai`、`mewcode-error3`、`mewcode-cancel`（验收后已清理）
- Anthropic 配置名/model（不记录 key）：`local-claude` / `claude-mock`（本地兼容端点）
- OpenAI 配置名/model（不记录 key）：`local-openai` / `gpt-mock`（本地兼容端点）
- 未通过或阻塞项：真实 Anthropic/OpenAI API 场景因未提供 API key 而阻塞
- 备注：tmux 验收发现并修复单 provider resize panic 与初始输入框未聚焦，均已添加回归测试；临时配置与 mock 服务已清理。
