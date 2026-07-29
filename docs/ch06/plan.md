# ch06 纵深权限与安全策略技术方案

## 1. 实施边界

ch06 在现有 `Workspace`、Agent scheduler、Executor 和 TUI 审批链路上增量实现，不重写六个工具、Provider 或 Conversation。安全判断以代码为准，提示词只可说明当前模式，不能成为授权依据。

本章允许为可靠 Shell AST 分析新增一个固定版本的轻量解析依赖；不引入通用策略引擎或 OS 沙箱依赖。

## 2. 总体架构

```text
global config ─┐
project config ├── permission.Manager ── session rules / session mode
TUI command ───┘            │
                            ▼
ToolCall ── Agent guards ── hard Guard ── rule Engine ── Decision
                                                     │
                     ┌───────────────┬───────────────┤
                     ▼               ▼               ▼
                   deny             ask             allow
                     │               │               │
                 ToolResult        HITL         BeforeTool hook
                                     │               │
                       once/session/project/global   ▼
                                     └────────── Executor
                                                       │
                                              hard Guard recheck
                                                       │
                                              tool Workspace check
```

## 3. 包与职责

新增 `internal/permission`：

- `types.go`：Mode、Action、Scope、Rule、Decision、ApprovalChoice。
- `target.go`：从 ToolCall JSON 中提取并规范化 path、glob pattern 或 command。
- `guard.go`：不可覆盖的路径保护与 shell 风险入口。
- `shell.go`：Shell AST 遍历、包装命令递归解析和硬拒绝原因。
- `engine.go`：三层规则匹配、模式默认值和 strict 上限。
- `manager.go`：会话模式、session rules、并发安全和审批结果应用。
- `store.go`：读取 global/project permissions，并原子追加永久精确规则。

`internal/config` 继续负责 Provider 字段校验，同时接受顶层 `permissions`。权限规则的语义校验由 permission 包完成，避免在 config 中复制 glob/regex 逻辑。

## 4. 核心数据

```go
type Rule struct {
    Tool    string `yaml:"tool"`
    Path    string `yaml:"path,omitempty"`
    Command string `yaml:"command,omitempty"`
    Action  Action `yaml:"action"`
}

type Decision struct {
    Action Action
    Scope  Scope
    Rule   *Rule
    Reason string
    Hard   bool
}

type CallTarget struct {
    Tool       string
    Path       string
    Command    string
    Summary    string
}
```

Engine 持有 global、project 的不可变规则快照。Manager 使用 mutex 保护 session rules 和 session mode；一次 Run 中的并发 read 可以安全读取，同一时间的 TUI 更新可以原子替换会话状态。

## 5. 路径检查方案

保留 `Workspace` 现有执行时校验，并补充只读的 preflight 解析入口：

- `read_file`、`edit_file`：要求目标存在并返回规范化相对路径。
- `write_file`：允许目标尚不存在，解析最近存在父目录。
- `grep`：空 path 归一化为 `.`，校验遍历根。
- `glob`：验证 pattern 不是绝对路径且没有独立 `..` 段；规则匹配规范化 pattern。
- `search_tools`：没有 path target。

preflight 与执行阶段共用 Workspace 的规范化逻辑，避免两套包含判断产生差异。保护路径检查在规范化之后进行：

- `.mewcode/config.yaml`：read/write/edit/grep 均拒绝。
- `.git/**`：write/edit 拒绝。

`glob` 和目录 grep 在遍历时跳过保护文件，防止通过批量工具读取凭据。工具内部仍保留最终检查，未来即使出现非 Agent 调用方也不能绕过。

## 6. Shell AST 检查

采用成熟 Shell parser 解析 `bash -lc` 接收的 command。实现只依赖 AST，不执行命令进行探测。

检查器分三步：

1. 收集实际 simple command、pipeline、subshell、command substitution 和 process substitution。
2. 展开静态可知的 `env`、`command`、`nohup`、`sh -c`、`bash -c` 等包装层；静态子命令递归解析。
3. 对规范化 argv 和管道数据流应用硬拒绝规则。

远程下载即执行至少识别：

- downloader stdout 通过 pipeline 进入 shell/eval。
- shell/eval 参数包含 downloader command substitution。
- shell 从 downloader process substitution 读取。

破坏性检查基于 argv 和已知危险目标，不因注释、quoted string、文件名中包含关键字或 `echo "rm -rf /"` 误报。解析失败返回稳定的 hard deny；AST 递归设深度上限，防止恶意输入消耗资源。

Executor 接受一个最小 `ExecutionGuard` interface，并在真正调用工具前再次执行 hard guard。该 interface 定义在 tool 包，permission 实现它，避免包循环。

## 7. 规则计算

Manager 的计算流程：

1. 调用 hard Guard，失败直接返回 `deny/hard`。
2. 依次扫描 session、project、global，各层首条匹配即停止。
3. 没有规则时使用当前 Mode 的默认动作。
4. strict 下除 `search_tools` 外把普通 `allow` 降为 `ask`。
5. 返回带 scope、rule 和 reason 的 Decision。

path 使用 doublestar 匹配整个规范化相对路径。command 规则在加载时预编译为 `regexp.Regexp`。规则快照保留原始 YAML 顺序。

HITL 产生的精确规则插入 session 层最前方；写入项目或全局后同步刷新对应内存层，保证当前调用和后续调用立即使用同一语义。

## 8. Agent 与审批协议

`ApprovalRequest.Reply chan bool` 改为：

```go
type ApprovalChoice string

const (
    ApprovalDeny    ApprovalChoice = "deny"
    ApprovalOnce    ApprovalChoice = "once"
    ApprovalSession ApprovalChoice = "session"
    ApprovalProject ApprovalChoice = "project"
    ApprovalGlobal  ApprovalChoice = "global"
)
```

ApprovalRequest 增加 Decision、脱敏 Summary 和允许选项。scheduler 顺序调整为：

1. active 与 plan-only guard。
2. permission Manager 决策。
3. deny 直接产生 ToolResult。
4. ask 发出 approval_required 并等待 choice。
5. Manager 应用 session/project/global choice；保存失败返回拒绝结果。
6. 调用 BeforeTool、发出 started、进入 Executor。

read batch 中命中 allow 的调用保持并发；ask 调用等待审批后再启动。为保持 TUI 单审批模型，同一批多个 ask 按原 ToolCall 顺序串行询问，已允许的 read 不需要等待后续审批即可执行。

## 9. 配置加载与安全持久化

启动时同时定位 global 与 project 文件：

- 分别解析 YAML 文档并保留 `yaml.Node`，用于最小更新 permissions rules。
- effective providers 取 project 非空值，否则取 global。
- mode 取 project，否则 global，否则 default。
- rules 不展平，由 Engine 按 scope 查询。

`config.Load` 的兼容入口继续可用；主程序改用新的分层加载入口。KnownFields 校验覆盖两个配置文件，permissions-only 文件不要求 providers。

Store 追加永久规则时：

1. 重新读取目标文件，避免覆盖启动后外部修改。
2. 解析并校验当前 YAML。
3. 检查精确重复规则。
4. 只修改 `permissions.rules` node，保留其他节点和注释。
5. 在同目录创建权限为 `0600` 的临时文件；已有文件则继承其权限。
6. flush、close 后原子 rename。
7. 成功后更新 Engine 对应 scope；失败时内存和磁盘均不改变。

写项目配置前确保 `.mewcode` 目录位于 Workspace 根内且不是符号链接逃逸。写全局配置继续通过 `os.UserHomeDir` 定位既有 `~/.mewcode/config.yaml`。

## 10. TUI 方案

- Model 持有共享 permission Manager。
- `/permissions <mode>` 仅在 idle 处理，更新 session mode 并打印状态块。
- 状态块从 `● Mode: ACT` 扩展为 `● Mode: ACT · Permission: DEFAULT`。
- approval block 展示原因、来源、脱敏摘要和 `[y] once / [s] session / [p] project / [g] global / [N] deny`。
- `Enter`、`n`、`Esc` 为 deny；其他键不提交决定。
- Ctrl+C 沿用 Run context 取消，并确保尚未确认的 choice 不落盘。

## 11. 文件级修改

| 操作 | 文件 | 目的 |
|---|---|---|
| 新建 | `internal/permission/*.go` | 类型、规则引擎、硬检查、会话状态和持久化 |
| 新建 | `internal/permission/*_test.go` | 优先级、模式、AST、路径、存储和并发测试 |
| 修改 | `internal/config/config.go` | 接受 permissions，支持 global/project 分层加载 |
| 修改 | `internal/config/config_test.go` | 两层配置、permissions-only 和严格校验 |
| 修改 | `internal/tool/workspace.go` | 复用规范化、保护路径和遍历排除 |
| 修改 | `internal/tool/executor.go` | Executor hard guard interface 与最后检查 |
| 修改 | `internal/tool/*_test.go` | 路径逃逸和保护配置回归 |
| 修改 | `internal/agent/agent.go` | 注入 Manager 与扩展审批协议 |
| 修改 | `internal/agent/scheduler.go` | 决策顺序、read ask 调度和授权应用 |
| 修改 | `internal/agent/*_test.go` | allow/deny/ask、hook 顺序、取消和并发 |
| 修改 | `internal/tui/tui.go` | 保存权限 Manager 和当前模式 |
| 修改 | `internal/tui/stream.go` | slash command 与多选审批 |
| 修改 | `internal/tui/view.go` | 状态和审批原因展示 |
| 修改 | `cmd/mewcode/main.go` | 分层配置、Manager 和 Guard 装配 |
| 修改 | `cmd/mewcode/main_test.go` | 配置发现与装配回归 |
| 修改 | `internal/prompt/prompt.go` | 简短声明安全决定不可由模型覆盖 |

## 12. 实施顺序

1. 建立 permission 类型、规则 Engine、Shell hard Guard 和配置分层。
2. 接入 Workspace、Executor 与 Agent scheduler，完成 HITL 作用域和持久化。
3. 接入 TUI 命令与展示，完成自动化、失败路径和 tmux 端到端验收。

## 13. 风险控制

- Shell 黑名单不是 OS 沙箱，文档和错误信息不得宣称“绝对安全”。
- hard deny 规则宁可明确拒绝无法解析的高风险命令，也不能降级为 permissive allow。
- 配置写入测试必须使用临时 HOME/工作区，不能修改开发者真实配置。
- 测试危险命令只能验证静态决策，不能实际执行。
- 不在日志、ToolResult、审批摘要或测试快照中输出 API key。
- 不改变当前未跟踪文件，也不提交本地 `.mewcode/config.yaml`。
