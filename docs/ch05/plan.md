# ch05 模块化提示词与缓存技术方案

## 1. 实施边界

ch05 只修改 prompt 组装、Provider 请求映射、Agent 动态注入、工具描述与对应测试，不修改工具执行协议、权限规则或配置文件。

## 2. 数据流

```text
stable prompt modules ───────────────┐
stable active tool definitions ─────┤ cacheable prefix
                                     ▼
environment instruction ──────── Provider request
mode/tool reminders ────────────────┤
conversation history + trace ───────┘ dynamic suffix
                                     │
                                     ▼
                              unified cache usage
                                     │
                           Agent event + TurnResult
```

## 3. 文件级方案

| 操作 | 文件 | 目的 |
|---|---|---|
| 修改 | `internal/prompt/prompt.go` | 固定模块、排序组装和 reminder 编码 |
| 新建 | `internal/prompt/environment.go` | 每个 Run 采集动态环境 |
| 修改 | `internal/prompt/prompt_test.go` | 模块顺序、标签转义、注入节奏和环境降级测试 |
| 修改 | `internal/llm/provider.go` | instruction role 与统一 Usage |
| 修改 | `internal/llm/anthropic.go` | cache breakpoint、instruction 映射和 Usage 解析 |
| 修改 | `internal/llm/openai.go` | streaming usage、instruction 映射和兼容缓存字段 |
| 修改 | `internal/llm/*_test.go` | 请求顺序、cache 标记和指标测试 |
| 修改 | `internal/agent/agent.go` | 环境、模式、工具上线 reminder 与 Usage 聚合 |
| 修改 | `internal/agent/agent_test.go` | 动态注入节奏、不持久化和缓存事件测试 |
| 修改 | `internal/tool/*.go` | 在工具描述中强化选择和读取前置规则 |
| 修改 | `internal/tool/*_test.go` | 关键工具描述回归 |
| 修改 | `internal/tui/stream.go` | 消费 cache_usage 事件 |
| 修改 | `internal/tui/view.go` | 展示非零缓存指标 |

## 4. 实现顺序

1. 建立 prompt 模块、instruction 标签和环境采集。
2. 扩展 Provider 请求映射、cache breakpoint 与 Usage 解析。
3. 接入 Agent 注入节奏、缓存事件、工具描述并完成回归和 tmux 验收。

## 5. 关键约束

- 稳定模块不得引用 cwd、时间、Git、当前模式或当前轮次。
- 动态 instruction 不写入 Trace，避免污染用户历史和后续 Provider 重放。
- Provider 必须保持固定 system 为请求第一项。
- cache 字段缺失不报错，真实 API 的供应商差异通过统一零值吸收。
- plan-only 的执行拦截仍由 Agent mode guard 完成，prompt 只作行为强化。
