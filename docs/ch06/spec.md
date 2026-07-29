# ch06 纵深权限与安全策略需求规格

## 1. 背景

ch03–ch05 已具备工作区文件工具、`bash`、ReAct 调度、plan-only 和逐次写操作确认，但当前安全能力仍然分散：

- 文件工具由 `Workspace` 限制在启动目录内，`bash` 仍可访问本机任意可达路径。
- `write_file`、`edit_file` 和 `bash` 统一逐次 `y/n` 确认，不能记住授权范围。
- 没有危险命令硬拦截，也没有项目级、用户级和会话级规则。
- 配置只在项目文件和用户全局文件之间二选一，无法表达分层权限策略。
- 权限决定只显示工具参数，不解释命中了哪条规则或为什么被拒绝。

ch06 建立统一的纵深防御链路。安全边界必须由代码强制执行，不能只依赖提示词或模型自律。

## 2. 目标

- 在任何普通规则和用户授权之前，拦截不可覆盖的危险 shell 行为。
- 保留并前移文件路径检查，防止绝对路径、`..`、符号链接和写入时路径切换逃逸。
- 使用 `tool + path/command pattern + action` 表达 `allow`、`deny`、`ask` 规则。
- 支持 session、project、global 三层规则，优先级为 session > project > global。
- 支持 `strict`、`default`、`permissive` 三档权限模式。
- 规则无法自动放行时进入 HITL，支持本次、会话、项目永久和全局永久授权。
- 权限判断在 hook、审批和 Executor 之前完成；Executor 与工具内部保留最后一道硬检查。
- TUI 显示当前权限模式、决定原因和规则来源。
- 永久授权采用原子写入，不能破坏 Provider 配置、凭据或已有权限规则。

## 3. 非目标

- 不实现容器、虚拟机、macOS Sandbox、Linux namespace/seccomp 等 OS 级隔离。
- 不保证阻止所有经过混淆、运行时生成或多次独立调用拼接出的 shell 行为。
- 不实现网络域名 allowlist、出站流量代理或下载文件来源追踪。
- 不实现通用 JSONPath、Rego 或任意表达式策略语言。
- 不允许通过权限配置为文件工具开放工作区之外的目录。
- 不提供图形化规则编辑器；宽泛模式由用户手动编辑 YAML。
- 不持久化完整审批历史或工具参数日志。

## 4. 核心类型

### 4.1 动作

```go
type Action string

const (
    ActionAllow Action = "allow"
    ActionDeny  Action = "deny"
    ActionAsk   Action = "ask"
)
```

### 4.2 权限模式

```go
type Mode string

const (
    ModeStrict     Mode = "strict"
    ModeDefault    Mode = "default"
    ModePermissive Mode = "permissive"
)
```

模式默认行为：

| 模式 | `search_tools` | 其他 read 工具 | write/edit/bash |
|---|---|---|---|
| `strict` | allow | ask | ask |
| `default` | allow | allow | ask |
| `permissive` | allow | allow | allow |

`strict` 是自动放行上限：普通规则命中的 `allow` 会降级为 `ask`，`search_tools` 除外。`permissive` 只改变未命中规则时的默认动作，不能覆盖明确的 `ask`、`deny` 或硬拒绝。

### 4.3 规则

```yaml
permissions:
  mode: default
  rules:
    - tool: read_file
      path: "docs/**"
      action: allow
    - tool: write_file
      path: ".env*"
      action: deny
    - tool: bash
      command: "^git (status|diff)( |$)"
      action: allow
```

规则字段：

- `tool` 必填，必须是已注册工具名或 `*`。
- `action` 必填，只能是 `allow`、`deny`、`ask`。
- `path` 可选，使用 doublestar glob，只适用于文件类工具。
- `command` 可选，使用 Go 正则表达式，只适用于 `bash`。
- `path` 与 `command` 不能同时出现。
- 两者都省略时匹配该工具的所有调用。
- 配置中的未知字段、非法 glob、非法正则、非法 action 和不适用字段必须导致明确的启动错误，不能静默忽略。

文件规则匹配规范化后的 workspace-relative slash path。`bash` 规则匹配去除首尾空白后的原始 command；Go 正则使用 RE2 语义。

## 5. 不可覆盖的安全边界

### 5.1 文件路径沙箱

文件工具始终只能访问启动时确定的工作区：

- 拒绝绝对路径和清理后越出根目录的 `..`。
- 已存在路径通过 `EvalSymlinks` 校验真实目标。
- 新写入路径解析最近存在的父目录，拒绝经符号链接逃逸。
- 原子替换前再次解析目标，拒绝检查后发生的路径切换。
- preflight 在 HITL 前完成路径校验，工具执行时再次校验。
- 所有权限模式、普通规则和 HITL 授权都不能扩大工作区边界。

MewCode 自身的 `.mewcode/config.yaml` 对模型可调用的文件工具属于内建保护路径，不允许读取、搜索内容、编辑或覆盖。`.git/**` 不允许通过写工具修改。权限持久化使用 MewCode 内部专用写入通道，不经过文件工具。

### 5.2 Shell 硬拒绝

`bash` command 在普通规则和 HITL 前解析为 Shell AST。检查真实命令节点、管道、命令替换和进程替换，不使用简单子串匹配，避免把注释、普通字符串或 `echo` 内容误判为执行。

至少硬拒绝：

- 对 `/`、用户目录、工作区根目录或等价宽泛目标执行破坏性递归删除。
- `git reset --hard`、`git clean -fd/-fdx` 等不可恢复的仓库清理。
- `mkfs`、直接写块设备、危险 `dd` 和 fork bomb。
- `curl`/`wget` 等远程下载结果直接进入 `sh`、`bash`、`eval` 或等价执行器。
- 通过命令替换、进程替换或静态 `sh -c` 包装上述行为。

命令无法可靠解析时不进入普通放行路径，返回明确拒绝。硬拒绝必须包含稳定错误码和简短原因，不回显潜在敏感参数。

## 6. 决策顺序

每次工具调用按以下顺序处理：

```text
工具已激活检查
  → plan-only 写工具拦截
  → 路径/危险命令硬检查
  → session 首条匹配规则
  → project 首条匹配规则
  → global 首条匹配规则
  → 当前权限模式默认动作
  → allow / deny / HITL
  → BeforeTool hook
  → Executor 最后硬检查
  → 工具内部路径检查
```

规则按层级而不是合并后的文件顺序计算。高优先级层一旦命中便不继续查找低优先级层；同一层按 YAML 顺序首条命中。因此可以把具体特例放在通用规则之前。

`deny` 直接返回 ToolResult，不弹审批、不调用 hook、不进入 Executor。`ask` 进入 HITL。`allow` 仍必须通过 hook 和 Executor 的最后硬检查。

## 7. HITL 授权

需要询问时显示工具名、经过截断和脱敏的参数摘要、匹配来源及询问原因，支持：

| 按键 | 语义 |
|---|---|
| `y` | 仅允许当前调用 |
| `s` | 允许当前调用，并加入本会话精确 allow 规则 |
| `p` | 原子写入项目 `.mewcode/config.yaml`，加入精确 allow 规则 |
| `g` | 原子写入用户全局 `~/.mewcode/config.yaml`，加入精确 allow 规则 |
| `n` / `Esc` / `Enter` | 拒绝当前调用 |

自动生成的规则不得扩大授权：

- 文件调用保存规范化后的精确相对路径，不生成 `**`。
- `bash` 保存使用 `regexp.QuoteMeta` 和首尾锚点构造的完整命令正则。
- 无路径工具只保存精确工具名。
- 重复规则不重复写入。

项目或全局持久化失败时不得继续执行该工具；TUI 显示保存失败原因。session 规则仅存在于当前 MewCode 进程，Provider 切换和多次 Run 不清空，进程退出后丢弃。

## 8. 配置分层与持久化

项目配置路径为 `<workspace>/.mewcode/config.yaml`，全局配置路径为 `~/.mewcode/config.yaml`。

- Provider 选择保持兼容：项目配置存在且含 providers 时优先，否则使用全局 providers。
- permissions 分别保留 global 和 project 两层，不展平覆盖。
- 项目 `permissions.mode` 覆盖全局 mode；两者都未配置时为 `default`。
- TUI `/permissions <strict|default|permissive>` 只设置会话级模式，不自动持久化。
- permissions-only 配置文件合法，但启动时两层配置合计仍必须提供有效 providers。
- 永久规则写入使用同目录临时文件、保留原文件权限并原子 rename。
- 写入不得丢失 providers、API key、已有注释和无关配置节点。
- 全局配置或项目配置不可写时，启动不失败；只有用户选择对应永久授权时报告错误。

## 9. TUI 行为

- 状态区同时显示 Agent 模式和权限模式，例如 `ACT · DEFAULT`。
- `/permissions strict`、`/permissions default`、`/permissions permissive` 在 idle 状态切换会话权限模式。
- 无效参数只显示用法，不改变当前模式。
- 硬拒绝和规则拒绝作为明确 ToolResult 展示，模型可据此调整方案。
- 等待权限审批时 Ctrl+C 取消当前 Run，不写入规则、不执行工具。
- plan-only 的计划审批与工具权限审批保持独立。

## 10. 兼容性与验收

- 六个工具 schema 和正常成功结果保持不变。
- `Run`、`RunWithOptions`、Provider 协议和 Conversation 格式保持兼容。
- read 批次仍可并发，但每个调用独立做安全判断；需要 HITL 的 read 不在未授权时启动。
- 未知工具继续按 write 风险处理，不能因 `permissive` 绕过未激活检查。
- 自动化测试覆盖硬拒绝、误报、路径逃逸、三层优先级、三档模式、HITL 生命周期、原子持久化失败和取消。
- tmux 至少验证默认写入询问、session 复用、永久项目规则重启生效、strict 降级、permissive 默认放行、危险命令不可授权和路径逃逸不可授权。
