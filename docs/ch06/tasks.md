# ch06 纵深权限与安全策略开发任务

## T1：权限类型与配置校验

- 定义 Mode、Action、Scope、Rule、Decision 和 ApprovalChoice。
- 校验工具名、action、path/command 互斥、doublestar glob 和 Go regexp。
- 覆盖未知字段、非法值和确定性错误信息。

**验证：**

```bash
go test ./internal/permission ./internal/config -run 'TestRule|TestPermissionConfig' -race -count=1
```

## T2：三层规则引擎与权限模式

- 实现 session > project > global 的逐层首条命中。
- 实现 strict/default/permissive 默认矩阵。
- strict 将普通 allow 降级为 ask；permissive 不覆盖明确 ask/deny。
- 保证并发 read 决策与 session 更新无竞态。

**验证：**

```bash
go test ./internal/permission -run 'TestEngine|TestMode|TestRulePriority' -race -count=1
```

## T3：文件调用目标与硬路径边界

- 从 read/write/edit/grep/glob 参数提取规范化 target。
- 将 Workspace 路径规范化复用于 preflight 和工具执行。
- 保留绝对路径、`..`、symlink 和写入竞态防护。
- 保护项目 `.mewcode/config.yaml`，禁止写 `.git/**`。
- grep/glob 遍历不得泄露受保护配置内容。

**验证：**

```bash
go test ./internal/permission ./internal/tool -run 'TestPath|TestWorkspace|TestProtected' -race -count=1
```

## T4：Shell AST 硬拒绝

- 引入并固定 Shell parser 依赖版本。
- 遍历 pipeline、subshell、command/process substitution 和静态 shell wrapper。
- 拒绝危险递归删除、仓库清理、文件系统/块设备破坏、fork bomb。
- 拒绝远程下载内容直接执行。
- 解析失败和递归超限 fail closed。
- 覆盖 quoted string、comment、echo 和相似命令名误报。

**验证：**

```bash
go test ./internal/permission -run 'TestShellGuard' -race -count=1
```

测试只调用静态检查器，不执行危险命令。

## T5：分层配置加载

- 同时定位并读取 global 与 project YAML。
- Provider 使用 project 非空优先、否则 global 的兼容规则。
- permissions-only 文件合法，合计缺少 providers 仍报错。
- mode 使用 project > global > default，rules 保留独立 scope。
- 保留 `config.Load` 兼容入口。

**验证：**

```bash
go test ./internal/config ./cmd/mewcode -run 'TestLayered|TestConfigPath|TestProviders' -race -count=1
```

## T6：永久规则原子存储

- 使用 `yaml.Node` 最小追加 `permissions.rules`。
- 保留 providers、API key、注释、无关节点和原文件权限。
- 去重精确规则。
- 使用同目录临时文件和原子 rename。
- 模拟不可写、YAML 已损坏、外部更新和 rename 失败。
- 所有测试使用临时 HOME 与工作区。

**验证：**

```bash
go test ./internal/permission -run 'TestStore' -race -count=1
```

## T7：Executor 最后硬检查

- 为 Executor 增加最小 ExecutionGuard interface。
- 在工具 Execute 前重复 hard guard。
- 保持 timeout、取消、panic 和 ToolError 语义。
- 验证直接调用 Executor 也不能绕过危险命令。

**验证：**

```bash
go test ./internal/tool -run 'TestExecutor|TestExecutionGuard' -race -count=1
```

## T8：Agent 权限决策接入

- scheduler 按 active、plan-only、hard guard、规则、hook、Executor 顺序执行。
- deny 不触发 HITL、hook 或 Executor。
- allow 正常调用 hook 和 Executor。
- ask 发出带 Decision 的 approval_required。
- read batch 中未授权调用不得提前执行。

**验证：**

```bash
go test ./internal/agent -run 'TestPermission|TestApproval|TestToolHook|TestReadBatch' -race -count=1
```

## T9：HITL 授权作用域

- `once` 只允许当前调用。
- `session` 添加进程生命周期内的精确规则。
- `project`/`global` 原子持久化并立即刷新内存规则。
- 文件授权保存精确规范化路径，bash 使用锚定 QuoteMeta regex。
- 持久化失败不得执行工具。
- 取消等待不得创建规则。

**验证：**

```bash
go test ./internal/permission ./internal/agent -run 'TestApprovalScope|TestExactRule|TestPersistenceFailure|TestCancellation' -race -count=1
```

## T10：TUI 权限模式与审批界面

- 增加 `/permissions strict|default|permissive`。
- 状态区展示 Agent mode 与 permission mode。
- 支持 `y/s/p/g/n/Esc/Enter`，保留 plan 审批的 `y/n`。
- 展示脱敏参数、规则来源和决定原因。
- Ctrl+C 正确取消，不写规则、不残留执行。

**验证：**

```bash
go test ./internal/tui -run 'TestPermissionCommand|TestApprovalKeys|TestPermissionView|TestCancellation' -race -count=1
```

## T11：提示词与兼容回归

- 固定安全模块声明权限结果不能由模型指令覆盖。
- 不把完整规则、敏感路径或 API key 注入 Provider。
- 保持六个工具 schema、Conversation 和 Provider 请求兼容。
- 更新公共配置与用户行为文档。

**验证：**

```bash
go test ./internal/prompt ./internal/llm ./internal/conversation ./internal/tool -race -count=1
```

## T12：自动化与 tmux 验收

- 从 spec、plan、tasks 生成 `docs/ch06/checklist.md`。
- 运行相关 race 测试、全量 race、vet、build、gofmt 和 diff 检查。
- 在 tmux 中真实验证：
  - default 写工具询问；
  - session allow 后相同精确调用不再询问；
  - project 永久 allow 重启后生效；
  - strict 将 allow 降级为 ask；
  - permissive 自动放行未命中的普通操作；
  - 危险 shell 在所有模式和授权层级下都拒绝；
  - 工作区逃逸和受保护配置路径无法授权。
- 按 checklist 记录 Provider、真实输入、决策来源、结果和限制。
- 只暂存第六章相关文件，检查敏感信息后创建中文章节 commit 并合并到 `develop`。
