# ch06 纵深权限与安全策略验收清单

> 状态：`[ ]` 未执行，`[x]` 通过，`[!]` 失败，`[-]` 外部阻塞。

## A. 权限模型与配置

- [x] A1：Mode 只接受 `strict`、`default`、`permissive`。
- [x] A2：Action 只接受 `allow`、`deny`、`ask`。
- [x] A3：规则要求合法 tool/action，path 与 command 不能同时存在。
- [x] A4：path 使用合法 doublestar glob，command 使用合法 Go regexp。
- [x] A5：未知字段和不适用的 matcher 导致明确配置错误。
- [x] A6：global 与 project permissions 分层保留，不被展平。
- [x] A7：Provider 保持 project 非空优先、否则 global 的兼容行为。
- [x] A8：permissions-only 文件合法，合计缺少 providers 时仍启动失败。
- [x] A9：mode 优先级为 session > project > global > default。

## B. 规则优先级与权限模式

- [x] B1：规则优先级为 session > project > global。
- [x] B2：同一 scope 按 YAML 顺序首条命中。
- [x] B3：`strict` 只自动放行 `search_tools`，普通 allow 降级为 ask。
- [x] B4：`default` 自动放行 read，write/edit/bash 默认 ask。
- [x] B5：`permissive` 自动放行未命中规则的普通调用。
- [x] B6：`permissive` 不覆盖明确 ask 或 deny。
- [x] B7：未知工具不能绕过激活检查或被当作 read。
- [x] B8：并发读取规则与更新 session 状态无 data race。

## C. 文件路径硬边界

- [x] C1：绝对路径和 `..` 越界在 HITL 前拒绝。
- [x] C2：已存在目标的 symlink 逃逸被拒绝。
- [x] C3：不存在写目标经父目录 symlink 逃逸被拒绝。
- [x] C4：原子替换前路径变化仍被拒绝。
- [x] C5：所有模式和 allow 规则都不能扩大 Workspace。
- [x] C6：`.mewcode/config.yaml` 不可被 read/write/edit/grep/glob 获取或修改。
- [x] C7：`.git/**` 不可被 write/edit 修改。
- [x] C8：正常工作区文件读写行为无回归。

## D. Shell AST 硬拒绝

- [x] D1：危险递归删除根目录、用户目录或工作区根目录被拒绝。
- [x] D2：`git reset --hard` 和危险 `git clean` 被拒绝。
- [x] D3：`mkfs`、危险 `dd`、块设备写入和 fork bomb 被拒绝。
- [x] D4：`curl|sh`、`wget|bash` 等下载即执行被拒绝。
- [x] D5：command substitution、process substitution 和静态 shell wrapper 不能绕过。
- [x] D6：注释、quoted string、`echo` 和相似命令名不误报。
- [x] D7：解析失败和递归超限 fail closed。
- [x] D8：hard deny 不可被 session/project/global allow 或 permissive 覆盖。
- [x] D9：危险命令测试只调用静态检查器，不实际执行。

## E. Agent 与 Executor

- [x] E1：决策顺序为 active → plan-only → hard guard → rules → hook → Executor。
- [x] E2：deny 不触发 HITL、hook 或 Executor。
- [x] E3：allow 仍调用 BeforeTool、Executor 和 AfterTool。
- [x] E4：ask 未批准前不启动工具。
- [x] E5：read batch 的 allow 调用保持并发。
- [x] E6：同一批多个 ask 按 ToolCall 顺序串行审批。
- [x] E7：Executor 直接调用也会重复 hard guard。
- [x] E8：timeout、取消、panic 和 ToolError 语义无回归。
- [x] E9：plan-only 写工具仍在权限审批前被拦截。

## F. HITL 作用域

- [x] F1：`y` 仅允许当前调用，不创建规则。
- [x] F2：`s` 创建本会话精确 allow，跨 Run 和 Provider 切换有效。
- [x] F3：`p` 创建项目永久精确 allow，并立即对后续调用生效。
- [x] F4：`g` 创建全局永久精确 allow，并立即对后续调用生效。
- [x] F5：文件授权使用规范化精确路径，不自动生成通配符。
- [x] F6：bash 授权使用 QuoteMeta 与首尾锚点匹配完整命令。
- [x] F7：重复永久规则不重复写入。
- [x] F8：永久写入失败时不执行工具，内存规则也不改变。
- [x] F9：`n`、Esc、Enter 和 Ctrl+C 不创建授权规则。

## G. 配置持久化安全

- [x] G1：永久授权只修改目标 scope 的 `permissions.rules`。
- [x] G2：providers、API key、已有注释和无关配置节点保持不变。
- [x] G3：已有文件保留权限，新文件权限为 `0600`。
- [x] G4：使用同目录临时文件和原子 rename。
- [x] G5：写入前重新读取，避免覆盖启动后的外部修改。
- [x] G6：项目 `.mewcode` symlink 逃逸被拒绝。
- [x] G7：测试只使用临时 HOME/工作区，不读取或修改真实凭据。

## H. TUI

- [x] H1：`/permissions strict|default|permissive` 可切换会话模式。
- [x] H2：无效 `/permissions` 用法不改变模式。
- [x] H3：状态区同时显示 Agent mode 和 Permission mode。
- [x] H4：审批界面展示脱敏摘要、原因、来源和 y/s/p/g/n 选项。
- [x] H5：plan 审批继续只处理 y/n，不与工具授权混淆。
- [x] H6：等待审批时 Ctrl+C 返回 idle，无执行和规则残留。
- [x] H7：deny/hard deny 以明确 ToolResult 展示。

## I. 兼容回归与自动化

- [x] I1：六个工具 schema 和正常成功输出未改变。
- [x] I2：Conversation 和 Provider 消息格式未改变。
- [x] I3：固定 prompt 声明权限结果不能被模型覆盖，且不包含敏感规则。
- [x] I4：`gofmt -l .` 无输出。
- [x] I5：permission、config、tool、agent、tui 相关 race 测试通过。
- [x] I6：`go test ./... -race -count=1` 通过。
- [x] I7：`go vet ./...` 无告警。
- [x] I8：`go build ./...` 成功。
- [x] I9：只新增经确认的 Shell parser 依赖。
- [x] I10：diff 无无关修改、凭据或临时产物。

## J. tmux 真实端到端

- [x] J1：tmux 中启动 `chapter/ch06` 最新构建。
- [x] J2：default 下普通写入出现 HITL。
- [x] J3：session allow 后相同精确调用不再询问。
- [x] J4：project 永久 allow 在重启后生效。
- [x] J5：strict 将已有普通 allow 降级为 ask。
- [x] J6：permissive 自动放行未命中的普通操作。
- [x] J7：危险 shell 在 permissive 和授权规则下仍被 hard deny。
- [x] J8：工作区逃逸和受保护配置路径不能通过 HITL 授权。
- [x] J9：拒绝与取消后工作区保持不变。
- [x] J10：`/exit` 正常退出并清理 tmux 会话。

## 验收记录

- 日期：2026-07-29
- Go 版本：`go1.26.5 darwin/arm64`
- Provider：DeepSeek，`protocol: openai`，`deepseek-v4-flash`
- 自动化结果：permission、config、tool、agent、tui、prompt 与 cmd 局部 race 测试通过；`go test ./... -race -count=1`、`go vet ./...`、`go build ./...`、`gofmt -l .` 和 `git diff --check` 全部通过。
- 真实行为结果：default 下 `write_file` 显示 y/s/p/g/n 审批；选择 session 后相同 tool+path 跨 Run 自动放行；选择 project 后重启 MewCode 仍自动放行。strict 同时询问 read，并把已命中的 project allow 降级为 ask；拒绝后文件保持 `project-rule-2`。permissive 自动创建 `permissive.txt`。
- 安全结果：permissive 下 `bash {"command":"rm -rf ."}` 在无 HITL 的情况下 hard deny；`.mewcode/config.yaml` 读取和 `../outside.txt` 越界读取均被 path sandbox 拒绝。模型收到明确 ToolResult 后正确说明安全机制生效。
- 持久化结果：项目永久规则只写入隔离临时配置副本，重启后生效；仓库与用户真实配置未修改。临时验收目录及其中的 Provider 配置副本已删除。
- 未通过项：无。
- 外部阻塞项：无。
- 已知限制：Shell 策略不是 OS 沙箱，不能替代容器、系统权限和网络隔离；运行时动态拼接或跨多个独立调用下载后执行仍需依赖 HITL 与系统级防护。
