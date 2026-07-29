# ch05 模块化提示词与缓存需求规格

## 1. 背景

ch04 已完成 ReAct 状态机、动态工具发现和 plan-only 模式，但 Provider 仍接收一整段固定 System Prompt，并把运行模式直接拼到该提示词末尾。这样会混合稳定规则与动态上下文，环境或模式变化也会改变缓存前缀；同时，当前协议层没有暴露 API 返回的缓存 token 指标。

ch05 在不改变 Agent 工具协议和执行安全边界的前提下，建立可扩展的提示词组装与动态指令通道，并用真实的缓存字段验证策略。

## 2. 目标

- 将固定全局指令按身份、行为、工具、代码、安全、任务和输出职责拆分。
- 模块使用稳定 ID 和显式优先级排序，后续章节可以插入模块而不改调用方。
- 固定指令与工具描述位于动态环境、历史和运行提示之前，形成稳定缓存前缀。
- 工作目录、操作系统、当前时间和 Git 状态通过首条动态补充消息注入。
- 引入带 `<system-reminder>` 标签的协议无关 instruction 消息，不进入用户可见回复。
- plan-only 采用第 1、5、9 轮完整提示，其余轮次精简提示；切换 act 后停止注入。
- 新工具激活后，在下一次 Provider 请求中注入一次工具上线提醒。
- 在全局工具规则和工具自身描述中同时强调“优先专用工具”和“编辑前先读”。
- 统一解析 Anthropic、OpenAI 和 OpenAI-compatible 返回的缓存命中字段。

## 3. 非目标

- 不实现用户可配置 prompt 模板、插件系统或远程 prompt 下载。
- 不改变六个工具的参数、返回值、审批、超时和 Workspace 边界。
- 不保证供应商一定命中缓存；本章只提供稳定前缀、协议标记和可观测指标。
- 不把缓存命中率作为任务正确性的判断依据。
- 不持久化环境消息、模式提醒和工具上线提醒到 Conversation。

## 4. 固定提示词模块

每个模块包含：

```go
type Module struct {
    ID       string
    Priority int
    Content  string
}
```

固定模块 ID 与顺序：

| 优先级 | ID | 职责 |
|---:|---|---|
| 100 | `identity` | MewCode 身份和工作区定位 |
| 200 | `behavior` | 任务执行与事实来源 |
| 300 | `tools` | 动态发现和工具选择规则 |
| 400 | `code` | 最小修改和验证原则 |
| 500 | `safety` | 不可信工具输出和用户确认 |
| 600 | `task` | 直接回答与持续执行边界 |
| 700 | `output` | 中文、简洁和结果优先 |

组装器复制并排序输入，不修改调用方切片。模块 ID 不能为空、不可重复，优先级相同时按 ID 排序，保证输出确定。

## 5. 动态 instruction 消息

`llm.Message.Role == "instruction"` 表示系统级动态补充。内容统一编码为：

```xml
<system-reminder type="environment">
...
</system-reminder>
```

标签内容进行 XML 文本转义。Provider 映射：

- OpenAI-compatible：映射为带标签的 `user` 消息，位于固定 System Prompt 之后。固定 System Prompt 明确声明该标签是运行时补充而不是用户问题，避免部分兼容后端忽略第二条 `system` 消息。
- Anthropic：由于 Messages API 的对话角色限制，映射为带标签的 `user` text block。

instruction 只参与当前请求，不加入 Trace 和 Conversation；模型不得把它当作用户问题复述或回答。

## 6. 环境上下文

每个 Run 开始时采集一次，并在所有 Iteration 中保持不变：

- `cwd`
- `os` / `arch`
- RFC3339 时间与时区
- Git 分支和简短状态

Git 不可用或当前目录不是工作树时记录 `unavailable`，不能导致 Run 失败。环境 instruction 必须位于历史与本轮用户消息之前。

## 7. 会话模式与运行提示

plan-only 注入节奏：

- Iteration 1、5、9：完整模式说明。
- 其他 Iteration：精简提醒。
- 批准计划并切换 act 后：不再注入 plan-only 指令。

`search_tools` 激活新工具后，下一轮注入一次 `tools-available` reminder，列出新增工具名称；同一批工具不重复提醒。

每个 Run 的首轮还注入一次温和 `hint`，明确当前只有请求中实际提供的工具可调用，历史里出现过的工具不会自动继承激活状态。这用于降低多轮会话中模型跳过 `search_tools` 的概率，不替代 Agent 的激活校验。

## 8. 缓存策略与指标

- Anthropic 固定 system block 和当前最后一个 tool definition 设置 ephemeral cache breakpoint。
- OpenAI-compatible 保持固定 system → dynamic instructions → history 的稳定顺序，并请求 streaming usage。
- Anthropic 解析 `cache_creation_input_tokens` 与 `cache_read_input_tokens`。
- OpenAI 解析 `prompt_tokens_details.cached_tokens` 与 `cache_write_tokens`。
- DeepSeek-compatible 兼容解析 `prompt_cache_hit_tokens` 与 `prompt_cache_miss_tokens`。
- 统一 Completion Usage 至少包含 input、output、cache read、cache creation 四类 token。
- Agent 按 Iteration 发出 `cache_usage` 事件，并在 TurnResult 聚合整次 Run 的 Usage。

字段缺失时保持零值，不伪造缓存命中。

## 9. 兼容性

- `Run` 和 `RunWithOptions` 调用方式保持不变。
- Anthropic、OpenAI 和 `protocol: openai` 的 DeepSeek-compatible 后端继续支持。
- Conversation 仍只保存可重放的 user、assistant 和 tool trace。
- ch04 的 plan-only 审批、工具确认、取消和并发调度语义不变。
