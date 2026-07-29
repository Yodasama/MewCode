# ch05 模块化提示词与缓存开发任务

## T1：固定提示词模块

- 定义七类稳定模块和确定性组装器。
- 覆盖优先级、同优先级排序、重复 ID 和空内容。
- 保留 `SystemPrompt` 兼容入口。

## T2：动态 instruction 与环境

- 增加协议无关 `instruction` role。
- 实现 `<system-reminder>` 编码与 XML 转义。
- 采集 cwd、OS、arch、时间和 Git 状态；Git 失败时降级。
- 保证环境是每个请求的首条动态消息且不进入 Trace。

## T3：模式与工具提醒

- plan-only 第 1、5、9 轮注入完整提示，其余轮次注入精简提示。
- 切换 act 后停止注入。
- 新工具激活后在下一 Iteration 注入一次上线提醒。

## T4：Anthropic 缓存通道

- 固定 system block 设置 cache breakpoint。
- 最后一个当前工具定义设置 cache breakpoint。
- 映射 instruction 消息。
- 解析 cache creation/read 和 input/output token。

## T5：OpenAI-compatible 缓存通道

- 请求 streaming usage。
- 映射 instruction 为 system 消息。
- 解析标准 cached/cache-write token。
- 兼容 DeepSeek prompt cache hit/miss 字段。

## T6：Agent 缓存可观测性

- 每个有 Usage 的 Iteration 发出 `cache_usage`。
- TurnResult 聚合整次 Run 的 Usage。
- TUI 只展示真实非零缓存指标。

## T7：工具规则双重强化

- 全局 tools 模块强调优先专用工具和编辑前先读。
- `edit_file`、`write_file`、`bash`、`search_tools` 描述重复关键约束。
- 不改变工具 schema 和执行行为。

## T8：自动化与真实验收

- 运行 prompt、llm、agent、tool、tui 相关 race 测试。
- 运行全量 race、vet、build 和 gofmt。
- 在 tmux 中完成工作区读取、plan-only 和缓存字段观察场景。
- 对照 `docs/ch05/checklist.md` 记录实际结果。
