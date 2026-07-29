# 多协议 LLM 终端对话客户端 Tasks

> 模块路径：`mewcode`（Go 1.26）。内部包导入前缀 `mewcode/internal/...`。
> 当前环境尚未发现 `go` 命令，开发前必须先完成 T0。

## 文件清单

| 操作 | 文件 | 职责 |
|------|------|------|
| 新建 | `go.mod` / `go.sum` | Go 模块与锁定依赖 |
| 新建 | `.gitignore` | 忽略真实密钥配置 |
| 新建 | `.mewcode/config.yaml.example` | 六字段 provider 配置模板 |
| 新建 | `internal/config/config.go` | 配置类型、加载与校验 |
| 新建 | `internal/config/config_test.go` | 配置加载测试 |
| 新建 | `internal/prompt/prompt.go` | System prompt 与 banner |
| 新建 | `internal/prompt/prompt_test.go` | banner 测试 |
| 新建 | `internal/llm/provider.go` | 统一 Provider 接口与工厂 |
| 新建 | `internal/llm/anthropic.go` | Anthropic 流式适配器 |
| 新建 | `internal/llm/anthropic_test.go` | Anthropic SSE 协议测试 |
| 新建 | `internal/llm/openai.go` | OpenAI 流式适配器 |
| 新建 | `internal/llm/openai_test.go` | OpenAI SSE 协议测试 |
| 新建 | `internal/conversation/conversation.go` | 成功轮次的多轮历史 |
| 新建 | `internal/conversation/conversation_test.go` | 历史顺序与副本测试 |
| 新建 | `internal/tui/tui.go` | Model、状态机与程序生命周期 |
| 新建 | `internal/tui/select.go` | provider 选择 |
| 新建 | `internal/tui/stream.go` | 流事件、计时与历史提交 |
| 新建 | `internal/tui/view.go` | 动态区、scrollback 块与 Markdown |
| 新建 | `cmd/mewcode/main.go` | 入口装配 |

## T0：准备 Go 工具链

**文件：** 无  
**依赖：** 无

**步骤：**
1. 检查系统是否已有未进入 `PATH` 的 Go。
2. 若没有，在获得用户许可后安装当前 Go 1.26.x 最新补丁版本。
3. 确认 `go`、`gofmt` 可执行，记录 `go version`。

**验证：** `go version` 显示 Go 1.26.x；`go env GOMOD` 可正常执行。

## T1：初始化模块与锁定依赖

**文件：** `go.mod`、`go.sum`、`cmd/mewcode/main.go`  
**依赖：** T0

**步骤：**
1. 初始化 `module mewcode`，Go 版本设为 1.26。
2. 创建只包含版本输出的临时入口，确保目录结构可构建。
3. 添加 `charm.land/bubbletea/v2`、`charm.land/bubbles/v2`、
   `charm.land/lipgloss/v2`、`charm.land/glamour/v2`。
4. 添加 `github.com/anthropics/anthropic-sdk-go`、
   `github.com/openai/openai-go/v3`、`gopkg.in/yaml.v3`。
5. 执行 `go mod tidy`，以解析出的稳定版本为准，不使用预发布版本。

**验证：** `go build ./...` 成功；`go list -m all` 中存在上述七项直接依赖。

## T2：实现配置加载

**文件：** `internal/config/config.go`、`internal/config/config_test.go`  
**依赖：** T1

**步骤：**
1. 定义 `Config` 与六字段 `ProviderConfig`，`thinking` 使用 `bool`，缺省为 false。
2. 实现 `Load(path)`：读取文件、YAML 解析、逐项校验。
3. 校验 providers 非空，且 `name`、`protocol`、`model`、`api_key` 非空。
4. 限定 `protocol` 为 `anthropic` 或 `openai`；`base_url` 允许为空。
5. 为合法配置、缺文件、非法 YAML、空列表、缺字段、非法协议编写表驱动测试。

**验证：** `go test ./internal/config -run TestLoad` 通过，错误包含具体字段路径且不含密钥。

## T3：添加安全配置模板

**文件：** `.mewcode/config.yaml.example`、`.gitignore`  
**依赖：** T2

**步骤：**
1. 添加包含 Anthropic 与 OpenAI 两项示例的 `providers` 列表。
2. 每项严格展示 `name`、`protocol`、`model`、`base_url`、`api_key`、`thinking` 六个字段。
3. 使用明显的占位密钥，不放入任何真实凭据。
4. 在 `.gitignore` 中忽略 `.mewcode/config.yaml`，保留 example。

**验证：** 临时复制 example 后配置测试可加载；确认忽略规则只命中真实配置。

## T4：实现 system prompt 与 banner

**文件：** `internal/prompt/prompt.go`、`internal/prompt/prompt_test.go`  
**依赖：** T1

**步骤：**
1. 定义简洁的内置 `SystemPrompt`，仅约束纯对话助手行为。
2. 定义三行 ASCII 猫 `CatBanner`。
3. 实现 `RenderBanner(version, cwd)`，包含应用名、版本、当前目录和就绪提示。
4. 测试输出只出现一次关键字段，且不依赖终端宽度。

**验证：** `go test ./internal/prompt` 通过。

## T5：定义统一 Provider 层

**文件：** `internal/llm/provider.go`  
**依赖：** T2、T4

**步骤：**
1. 定义 `Message`、`StreamEvent` 和 `Provider` 接口。
2. 定义仅允许 user/assistant 的角色转换约定。
3. 只建立协议无关类型；工厂在两个适配器都存在后由 T9 补齐，避免临时占位实现。

**验证：** `go build ./internal/llm` 成功。

## T6：实现会话历史

**文件：** `internal/conversation/conversation.go`、`internal/conversation/conversation_test.go`  
**依赖：** T5

**步骤：**
1. 实现 `AddUser`、`AddAssistant`、`Messages`。
2. `Messages` 必须返回副本。
3. 测试多轮顺序、空历史，以及修改返回值不会改变内部历史。

**验证：** `go test ./internal/conversation` 通过。

## T7：实现 Anthropic 流式适配器

**文件：** `internal/llm/anthropic.go`  
**依赖：** T5

**步骤：**
1. 用 `option.WithAPIKey` 构造 client；非空 `base_url` 原样传给 `option.WithBaseURL`。
2. 转换完整 user/assistant 历史并注入内置 system prompt。
3. 固定 `MaxTokens=16000`；thinking=true 时设置
   `anthropic.ThinkingConfigParamOfEnabled(10000)`。
4. 迭代 `NewStreaming`：只发送 TextDelta，显式丢弃 ThinkingDelta。
5. 正常结束发送 Done；SDK 错误发送 Err。
6. 所有 channel 发送同时监听 `ctx.Done()`，函数退出时关闭 channel。

**验证：** `go build ./internal/llm` 通过；`go vet ./internal/llm` 无告警。

## T8：测试 Anthropic SSE

**文件：** `internal/llm/anthropic_test.go`  
**依赖：** T7

**步骤：**
1. 用 `httptest.Server` 返回最小合法 Anthropic SSE 事件序列。
2. 捕获请求体，断言 model、system、完整历史和 `stream:true`。
3. thinking=true 时断言预算为 10000、max_tokens 为 16000。
4. SSE 同时发送 thinking delta 与 text delta，断言输出只含正文。
5. 测试 HTTP 错误映射为 Err，以及取消 context 后 channel 能结束。

**验证：** `go test ./internal/llm -run Anthropic -race` 通过。

## T9：实现 OpenAI 流式适配器

**文件：** `internal/llm/openai.go`  
**依赖：** T5、T7

**步骤：**
1. 用 `option.WithAPIKey` 构造 client；非空 `base_url` 原样传给 `option.WithBaseURL`。
2. 使用 Chat Completions，首条为 system message，随后转换完整多轮历史。
3. 迭代 `NewStreaming`，安全检查 `Choices` 长度后发送 `Delta.Content`。
4. 正常结束发送 Done；SDK 错误发送 Err；忽略配置中的 thinking。
5. 所有 channel 发送同时监听 `ctx.Done()`，函数退出时关闭 channel。
6. 在 `provider.go` 实现 `New(cfg)` 工厂；未知协议返回可读错误。

**验证：** `go build ./internal/llm` 通过；`go vet ./internal/llm` 无告警。

## T10：测试 OpenAI SSE

**文件：** `internal/llm/openai_test.go`  
**依赖：** T9

**步骤：**
1. 用 `httptest.Server` 返回最小合法 Chat Completions SSE 与 `[DONE]`。
2. 捕获请求体，断言 model、system、完整历史和 `stream:true`。
3. 断言多个 content delta 按顺序输出并以 Done 结束。
4. 测试空 `choices` 不 panic、HTTP 错误转 Err、context 取消后 channel 结束。

**验证：** `go test ./internal/llm -run OpenAI -race` 通过。

## T11：搭建 TUI 生命周期

**文件：** `internal/tui/tui.go`  
**依赖：** T1、T2、T6、T9

**步骤：**
1. 定义 selecting、idle、streaming 三态及已批准的 Model 字段。
2. `New(providers, banner)` 初始化 textarea、spinner、list、renderer 和根 context。
3. 单 provider 直接构造并进入 idle；多 provider 进入 selecting。
4. `Init` 只用一次 `tea.Println(banner)` 提交 banner，并聚焦输入框。
5. 处理 `tea.WindowSizeMsg` 与 `tea.KeyPressMsg`；Ctrl+C 先 cancel 再 Quit。
6. `View()` 返回 `tea.View` 且保持 `AltScreen=false`；`Run()` 启动 inline program。

**验证：** `go build ./internal/tui` 与 `go vet ./internal/tui` 通过。

## T12：实现 provider 选择

**文件：** `internal/tui/select.go`、`internal/tui/tui.go`  
**依赖：** T11

**步骤：**
1. 将配置映射为 list item，展示 name 与 model，不展示 api_key。
2. selecting 状态把方向键等消息交给 list。
3. Enter 后构造所选 provider、更新状态栏并进入 idle。
4. WindowSizeMsg 时同步 list 尺寸。

**验证：** 使用无效占位 key 的两项配置启动，选择界面无需发请求即可正常切换和确认。

## T13：接入提交、流式与历史

**文件：** `internal/tui/stream.go`、`internal/tui/tui.go`  
**依赖：** T11、T12

**步骤：**
1. 实现 `waitForEvent`，channel 关闭时只生成一次 Done。
2. idle 状态拦截 Enter 提交、Alt+Enter 换行和 `/exit`。
3. 提交时用 `conv.Messages()` 副本追加当前 user，保存 `pendingUser`，但暂不写入历史。
4. 启动 provider stream、计时和 `spinner.Tick()`，同时提交 user scrollback 块。
5. Text 事件追加 `curReply` 并继续读取。
6. Done 时依次写入 pending user 和 assistant；Err 时丢弃 pending user。
7. 任一结束路径都清理本轮状态并回到 idle。

**验证：** `go build ./internal/tui` 通过；代码检查确认只有 Done 分支调用 conversation 的 Add 方法。

## T14：实现动态区与定型渲染

**文件：** `internal/tui/view.go`、`internal/tui/stream.go`  
**依赖：** T13

**步骤：**
1. selecting 渲染 list；idle 渲染输入框与状态栏。
2. streaming 在动态区渲染纯文本增量、spinner 和递增秒数。
3. 用 Lip Gloss 渲染输入边框、左右状态栏和非仅颜色区分的错误块。
4. Done 后用 Glamour 按当前宽度渲染 Markdown，并附加总耗时。
5. 用户、助手和错误完成块通过 `tea.Println` 写入 scrollback。
6. WindowSizeMsg 后更新 textarea 尺寸并重建指定宽度的 Markdown renderer。

**验证：** `go build ./internal/tui`、`go vet ./...` 通过；窄宽度下长 URL/错误文本不被截断。

## T15：装配命令入口

**文件：** `cmd/mewcode/main.go`  
**依赖：** T2、T4、T14

**步骤：**
1. 固定版本常量 `0.1.0`。
2. 获取 cwd，加载 `.mewcode/config.yaml`。
3. 将 `RenderBanner(version, cwd)` 传给 `tui.New`，入口自身不打印 banner。
4. 配置或运行错误写入 stderr 并非零退出，不打印堆栈或 api_key。

**验证：** `go build ./...`；缺配置启动时得到单条可读错误且退出码非零。

## T16：静态检查与自动化测试

**文件：** 仅修复本任务引入的问题  
**依赖：** T1–T15

**步骤：**
1. 对所有 Go 文件执行 `gofmt`。
2. 运行 `go vet ./...`。
3. 运行 `go test ./... -race`。
4. 运行 `go build ./...`。
5. 检索源码和测试输出，确认无真实密钥。

**验证：** 四项命令全部成功，无 race、panic、vet 告警或密钥泄露。

## T17：tmux 端到端验收

**文件：** 无  
**依赖：** T16、用户提供可用的测试 provider 配置

**步骤：**
1. 在 tmux 中启动 MewCode，完成 Anthropic thinking=true 的两轮对话。
2. 切换为 OpenAI 配置，完成带代码块的流式对话。
3. 使用两项配置验证 provider 选择与状态栏。
4. 使用错误 key 验证错误恢复和失败轮次不进入后续上下文。
5. 验证 Alt+Enter、窗口缩放、scrollback、`/exit` 与 Ctrl+C。
6. 对照 `docs/ch02/checklist.md` 逐项记录通过、失败或环境阻塞。

**验证：** checklist 中所有不依赖额外兼容端点的项目通过；需要用户凭据或兼容端点的项目有明确证据记录。

## 执行顺序

```text
T0 → T1
      ├─ T2 → T3
      ├─ T4
      └─ T5 ─┬─ T6
              └─ T7 ─┬─ T8
                      └─ T9 → T10
T1,T2,T6,T9 → T11 → T12 → T13 → T14
T2,T4,T14 → T15
T1..T15 → T16 → T17
```
