# ch03 工具运行时验收清单

> 状态约定：`[ ]` 未执行，`[x]` 通过，`[!]` 失败，`[-]` 因外部条件阻塞。
>
> 只有实际执行并观察结果后才能修改状态。失败或阻塞项必须在“验收记录”中说明原因。

## 验收前置条件

- [x] P1：`go version` 与项目 `go.mod` 要求一致。
- [x] P2：当前工作目录为 MewCode 项目目录。
- [x] P3：测试不依赖真实 LLM API、API key 或网络。
- [x] P4：系统存在可执行的 `bash`。
- [x] P5：测试环境支持符号链接和 Unix 进程组。
- [x] P6：未读取、修改或记录用户真实 `.mewcode/config.yaml` 中的密钥。

## A. 范围与统一接口

- [x] A1：存在统一 `Tool` interface，包含名称、说明、输入 Schema 和执行方法。
- [x] A2：所有工具使用统一 JSON 输入和统一 Result。
- [x] A3：JSON 输入包含未知字段时返回 `invalid_input`，不静默忽略。
- [x] A4：工具注册名严格为 `read_file`、`glob`、`grep`、`write_file`、`edit_file`、`bash`。
- [x] A5：六个工具都提供与实际输入校验一致的 JSON Schema。
- [x] A6：工具结果适合直接作为后续 LLM tool result 文本使用。
- [x] A7：只对 `cmd/mewcode`、`internal/llm`、`internal/tui`、`internal/conversation`、`internal/prompt` 做工具调用链路所需的最小修改。
- [x] A8：Provider tool-use、agent loop 和 TUI 工具审批按修订后的 spec 完整接入。
- [x] A9：新增工具不需要修改 Registry 或 Executor 的分发核心。

## B. Registry、Executor 与错误处理

### B1. Registry

- [x] B1.1：六个工具能注册到同一个 Registry。
- [x] B1.2：注册 nil 工具、空名称或重复名称时返回明确错误。
- [x] B1.3：查找未知名称返回 `not_found`。
- [x] B1.4：List 返回新切片并按工具名称稳定排序。
- [x] B1.5：并发注册、查找和列出测试在 race detector 下通过。

### B2. Executor

- [x] B2.1：未指定单次超时时使用默认 `30s`。
- [x] B2.2：合法的单次超时能覆盖默认值。
- [x] B2.3：零值或负数单次超时返回 `invalid_input`。
- [x] B2.4：父 context 已取消时不会启动工具。
- [x] B2.5：执行 deadline 到期后返回 `timeout`。
- [x] B2.6：主动取消能及时结束执行并保留取消原因。
- [x] B2.7：工具 panic 被恢复为 `execution_failed`，测试进程不崩溃。
- [x] B2.8：普通错误被补充工具名和稳定错误类别。
- [x] B2.9：已有 `ToolError` 不被重复包装。
- [x] B2.10：执行失败时已产生的有限 Result 不会被丢弃。

### B3. 错误安全

- [x] B3.1：参数错误、路径拒绝、超时、未知工具和执行失败可区分。
- [x] B3.2：错误信息包含工具名和可读失败原因。
- [x] B3.3：错误信息不泄露工作目录之外的绝对路径。
- [x] B3.4：错误路径不输出 panic 堆栈给调用方。

## C. Workspace 安全与原子性

### C1. 路径边界

- [x] C1.1：Workspace 启动时保存绝对化并解析符号链接后的根目录。
- [x] C1.2：正常的工作目录内相对路径可以访问。
- [x] C1.3：空路径被拒绝。
- [x] C1.4：绝对路径被拒绝。
- [x] C1.5：通过 `..` 指向工作目录外的路径被拒绝。
- [x] C1.6：名称具有相同字符串前缀但实际位于根目录外的路径被拒绝。
- [x] C1.7：指向外部文件的符号链接被拒绝。
- [x] C1.8：指向外部目录的符号链接被拒绝且不会被遍历。
- [x] C1.9：待创建文件的父目录通过符号链接越界时被拒绝。
- [x] C1.10：工具结果中的路径全部为 `/` 分隔的工作目录相对路径。

### C2. 原子写入

- [x] C2.1：临时文件创建在目标文件同一目录。
- [x] C2.2：成功时目标内容一次性替换。
- [x] C2.3：写入失败时原目标内容保持不变。
- [x] C2.4：rename 前再次执行路径边界校验。
- [x] C2.5：成功或失败后都不遗留临时文件。
- [x] C2.6：覆盖已有文件时保留原权限。

### C3. 已知安全边界

- [x] C3.1：文档和错误提示没有把 `Bash` 描述成完整 OS 沙箱。
- [x] C3.2：验收记录明确说明路径检查不抵御恶意并发符号链接替换。
- [x] C3.3：文件工具遍历默认不跟随符号链接。

## D. 文件工具

### D1. ReadFile

- [x] D1.1：读取普通 UTF-8 文件并输出从 1 开始的行号。
- [x] D1.2：`offset` 默认 1，`limit` 默认 2000。
- [x] D1.3：合法 `offset` 和 `limit` 返回正确行段。
- [x] D1.4：空文件、末尾无换行和中文内容处理正确。
- [x] D1.5：目录、缺失文件和越界路径返回明确错误。
- [x] D1.6：含 NUL 字节或非法 UTF-8 的文件被拒绝。
- [x] D1.7：输出达到 `1 MiB` 时停止并附带截断标记。
- [x] D1.8：读取过程中能响应 context 取消。

### D2. Glob

- [x] D2.1：支持 `*`、`?`、字符类和 `**`。
- [x] D2.2：`internal/**/*.go` 能匹配零层或多层子目录中的 Go 文件。
- [x] D2.3：非法或空 pattern 返回 `invalid_input`。
- [x] D2.4：只返回普通文件，不返回目录或符号链接。
- [x] D2.5：结果为相对路径并按字典序稳定排列。
- [x] D2.6：目录符号链接不会被进入，外部文件不会出现在结果中。
- [x] D2.7：limit 必须为正数且不能超过 `1000`。
- [x] D2.8：达到结果上限时附带截断标记。
- [x] D2.9：遍历过程中能响应 context 取消。

### D3. Grep

- [x] D3.1：使用 Go 正则表达式搜索文本文件。
- [x] D3.2：结果格式为 `相对路径:行号:内容`。
- [x] D3.3：未指定 path 时从工作目录开始搜索。
- [x] D3.4：指定子目录 path 后只搜索该范围。
- [x] D3.5：可选 glob 正确过滤文件。
- [x] D3.6：`ignore_case:true` 能执行大小写不敏感匹配。
- [x] D3.7：无匹配返回成功的空结果。
- [x] D3.8：结果按路径和行号保持稳定顺序。
- [x] D3.9：目录、符号链接、NUL 文件和非法 UTF-8 文件被跳过。
- [x] D3.10：非法正则、非法 glob、非法 limit 和越界 path 返回明确错误。
- [x] D3.11：单行最大处理 `1 MiB`，不会因 Scanner 默认上限意外失败。
- [x] D3.12：达到 `1000` 条结果时停止并附带截断标记。
- [x] D3.13：搜索过程中能响应 context 取消。

### D4. WriteFile

- [x] D4.1：目标不存在时创建新文件。
- [x] D4.2：目标存在时完整覆盖。
- [x] D4.3：允许写入空内容。
- [x] D4.4：父目录不存在时按 `0755` 自动创建。
- [x] D4.5：新文件权限为 `0644`。
- [x] D4.6：覆盖已有文件时保留权限。
- [x] D4.7：目录目标、绝对路径、`..` 和符号链接越界被拒绝。
- [x] D4.8：内容超过 `10 MiB` 时返回 `invalid_input`。
- [x] D4.9：模拟写回失败时原文件不变且无临时文件。

### D5. EditFile

- [x] D5.1：单段唯一文本替换成功。
- [x] D5.2：一次调用可以执行多段顺序替换。
- [x] D5.3：后一段在前一段编辑后的当前内容上匹配。
- [x] D5.4：edits 为空或 `old_text` 为空时返回 `invalid_input`。
- [x] D5.5：`old_text` 无匹配时整次编辑失败。
- [x] D5.6：`old_text` 匹配多次时整次编辑失败。
- [x] D5.7：任意中间编辑失败时原文件完全不变。
- [x] D5.8：支持中文、多行文本和替换为空。
- [x] D5.9：目录、二进制文件、非法 UTF-8 和越界路径被拒绝。
- [x] D5.10：目标超过 `10 MiB` 时被拒绝。
- [x] D5.11：成功写回后保留原文件权限。
- [x] D5.12：写回失败时原文件不变且无临时文件。

## E. Bash

- [x] E1：使用 `bash -lc <command>` 执行非空命令。
- [x] E2：初始 cwd 为 Workspace 根目录。
- [x] E3：成功命令分别返回 stdout、stderr 和退出码 0。
- [x] E4：非零退出码返回 `execution_failed`。
- [x] E5：非零退出时仍保留 stdout、stderr 和实际退出码。
- [x] E6：stdout 超过 `1 MiB` 时独立截断并标记。
- [x] E7：stderr 超过 `1 MiB` 时独立截断并标记。
- [x] E8：双路大量输出不会因管道互相等待而死锁。
- [x] E9：单次超时到期后 shell 被及时终止。
- [x] E10：父 context 取消后 shell 被及时终止。
- [x] E11：超时或取消会终止 shell 启动的子进程组。
- [x] E12：命令结束后进程被等待回收，没有可观察的僵尸或残留测试进程。
- [x] E13：空命令和未知 JSON 字段返回 `invalid_input`。
- [x] E14：测试与文档明确说明 Bash 命令仍可主动访问工作目录外资源。

## F. 自动化与独立集成

### F1. 格式、构建和静态检查

- [x] F1.1：`gofmt -l .` 不输出 Go 文件。
- [x] F1.2：`go build ./...` 成功。
- [x] F1.3：`go vet ./...` 无告警。
- [x] F1.4：`go mod tidy` 后 `go.mod`、`go.sum` 稳定。
- [x] F1.5：`github.com/bmatcuk/doublestar/v4` 是本章唯一新增的直接依赖。

### F2. 自动化测试

- [x] F2.1：`go test ./internal/tool ./internal/agent ./internal/llm ./internal/tui -count=1` 全部通过。
- [x] F2.2：上述包的 race 测试全部通过。
- [x] F2.3：`go test ./... -race -count=1` 全部通过。
- [x] F2.4：测试无 panic、race 或明显 goroutine/子进程泄漏。
- [x] F2.5：测试不访问网络，也不依赖真实 API key。

### F3. 独立集成

- [x] F3.1：临时目录中能构造 Workspace、Registry、Builtins 和 Executor。
- [x] F3.2：Registry 中恰好存在六个批准的工具名称。
- [x] F3.3：通过 Executor 调用 `write_file` 创建测试文件。
- [x] F3.4：通过 Executor 调用 `read_file` 读取测试文件。
- [x] F3.5：通过 Executor 调用 `edit_file` 完成多段编辑。
- [x] F3.6：通过 Executor 调用 `glob` 找到测试文件。
- [x] F3.7：通过 Executor 调用 `grep` 找到编辑后的文本。
- [x] F3.8：通过 Executor 调用 `bash` 在工作目录中检查测试文件。
- [x] F3.9：某次工具失败后 Registry 和 Executor 仍能继续执行后续调用。
- [x] F3.10：完整集成场景无需启动 TUI 或调用 LLM。

## G. tmux 纯对话回归

> 本节只验证 ch02 纯对话能力未回归，不用于证明 ch03 工具可被模型调用。

- [x] G1：在 tmux 新会话中启动 `mewcode`。
- [x] G2：MewCode 正常加载现有配置并进入对话界面。
- [x] G3：输入一条真实对话请求后，模型回复仍以流式方式显示。
- [x] G4：对话完成后输入框恢复可用。
- [x] G5：输入 `/exit` 后正常退出并恢复终端。
- [x] G6：TUI 中没有提前出现工具调用或审批界面。
- [x] G7：tmux 测试会话在验收后正常清理。
- [x] G8：若缺少可用 API key，G2–G4 标记 `[-]` 并记录外部阻塞原因，不伪造通过。

## H. 文档一致性

- [x] H1：实现与修订后的 `docs/ch03/spec.md` 一致。
- [x] H2：实现与修订后的 `docs/ch03/plan.md` 一致。
- [x] H3：`docs/ch03/tasks.md` 的 T1–T21 均完成或有明确阻塞记录。
- [x] H4：未实现 spec 中列出的非目标。
- [x] H5：所有失败项和已知限制均写入验收记录。

## I. 动态工具发现

- [x] I1：每轮初始 Provider 请求只包含 `search_tools`。
- [x] I2：`search_tools` 说明包含轻量目录但不包含完整 Schema。
- [x] I3：准确名称、说明和关键词能够发现对应工具。
- [x] I4：搜索结果稳定排序、去重且不包含自身。
- [x] I5：搜索成功后，下一次请求才加载匹配工具完整 Schema。
- [x] I6：已加载工具在当前 agent loop 中保持可用。
- [x] I7：下一用户轮重新清空工具集合。
- [x] I8：无匹配返回成功空结果，不终止 agent loop。

## J. Provider Tool-use

### J1. Anthropic

- [x] J1.1：ToolDefinition 正确映射为 Anthropic tools。
- [x] J1.2：流式 tool_use ID、name 和 JSON 参数完整聚合。
- [x] J1.3：thinking、signature 和 redacted data 原样保留。
- [x] J1.4：tool_result 紧随 assistant tool_use，并正确映射 is_error。
- [x] J1.5：纯文本与 extended thinking 流式回归通过。

### J2. OpenAI 与 DeepSeek

- [x] J2.1：ToolDefinition 正确映射为 Chat Completions function tools。
- [x] J2.2：分段 tool_calls ID、name 和 arguments 完整聚合。
- [x] J2.3：assistant tool_calls 与 role tool 结果顺序正确。
- [x] J2.4：DeepSeek reasoning_content 被聚合并在后续请求中回传。
- [x] J2.5：空 choices、未知扩展字段和纯文本流式不 panic。
- [x] J2.6：DeepSeek 继续使用 `protocol:openai`，配置格式未改变。

## K. Agent Loop 与权限

- [x] K1：完成 `search_tools → read_file → 最终回答` 的完整自动化场景。
- [x] K2：未加载工具不能执行，并将错误回传模型。
- [x] K3：工具参数非法和执行失败回传模型，程序不退出。
- [x] K4：多个工具调用严格按返回顺序串行执行。
- [x] K5：第 13 次模型调用前停止并报告上限。
- [x] K6：第 25 次工具调用前停止并报告上限。
- [x] K7：search_tools、read_file、glob、grep 自动执行。
- [x] K8：write_file、edit_file、bash 每次请求审批。
- [x] K9：允许后执行修改类工具。
- [x] K10：拒绝后不执行，并把拒绝作为错误 ToolResult 回传模型。
- [x] K11：等待审批和执行期间 context 取消不会阻塞。
- [x] K12：Trace 不包含悬空 tool call。

## L. TUI、历史与真实端到端

- [x] L1：idle、agent running、confirming 状态转换正确。
- [x] L2：y/Y 允许，n/N/Esc/Enter 拒绝。
- [x] L3：agent 运行期间不能提交第二条请求。
- [x] L4：工具搜索、调用、成功、失败和拒绝显示精简 scrollback block。
- [x] L5：参数摘要限制为 2 KiB，结果摘要限制为 500 字符。
- [x] L6：最终正文继续流式显示并在完成后 Markdown 定型。
- [x] L7：完整结构化工具轨迹进入 Conversation，Messages 返回深拷贝。
- [x] L8：Ctrl+C 能取消 agent/审批并恢复终端。
- [x] L9：tmux 中真实 DeepSeek 自动发现并读取 `go.mod`，回答 module 为 `mewcode`。
- [x] L10：tmux 中拒绝 write/edit 后文件不变。
- [x] L11：tmux 中允许 write/edit 后临时测试文件按请求改变。
- [x] L12：验收临时文件和 tmux 会话均已清理。

## 验收记录

- 日期：2026-07-28
- Go 版本：`go1.26.5 darwin/arm64`
- `doublestar/v4` 版本：`v4.10.0`
- 工作目录：`/Users/yida/项目/MewCode`
- 自动化结果：`gofmt -l .` 无输出；`go mod tidy` 前后校验和一致；包级测试、全量 race、`go vet ./...` 和 `go build ./...` 全部通过。
- tmux 工具调用结果：真实 DeepSeek 完成动态搜索并读取 `go.mod`，回答 module 为 `mewcode`；拒绝 `write_file` 后文件未生成；允许 `write_file` 后内容为 `allowed-test`；允许 `bash` 执行 `pwd` 成功。
- 未通过项：无。
- 外部阻塞项：无。
- 已知限制：
  - `Bash` 只固定初始 cwd，不是 OS 沙箱，命令仍可主动访问工作目录外资源。
  - 路径校验不提供基于 `openat` 的抗恶意并发符号链接替换保证。
  - Windows shell 和进程组行为不在 ch03 支持范围内。
- 备注：
  - 沙箱内首次基线测试因不允许 `httptest` 监听本地端口而失败；获准后全量测试通过。
  - DeepSeek 在部分真实轮次中会先尝试目录中出现但尚未激活的工具；Agent 会拒绝执行并提示先调用 `search_tools`，模型随后能够自行恢复。
  - 自然问法“帮我看看项目入口文件有什么”和“你知道你在哪个目录下吗”已回归通过：DeepSeek 分别自动读取 `cmd/mewcode/main.go`，以及搜索 `bash`、经审批执行 `pwd`。
  - tmux 验收文件 `.mewcode-e2e-allowed.txt` 已删除，拒绝场景文件从未创建，会话已通过 `/exit` 退出。
