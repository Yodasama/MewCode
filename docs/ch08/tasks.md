# ch08 上下文压缩与工具结果存盘开发任务

## T1：消息元数据、配置与 Conversation 替换

- Provider 增加可选 `context_window`。
- `llm.Message` 增加内部合成标记与逐字用户消息元数据。
- `ToolResult` 增加存盘路径和原始字节数元数据。
- `Conversation` 增加深拷贝 `Replace`。

## T2：工具结果存盘预防层

- 新建 `internal/compact`。
- 实现 32 KiB 单结果和 64 KiB 消息合计限制。
- 使用 0700 session 目录、0600 文件和 4 KiB UTF-8 预览。
- 更新 `.gitignore`。

## T3：请求 token 估算与触发判断

- 估算 System Prompt、消息、调用参数、工具结果与工具定义。
- `context_window` 缺失时关闭自动摘要。
- 达到 80% 时只选择旧 history 摘要。

## T4：结构化摘要与原话保真

- 增加首尾禁止工具的专用 Prompt。
- 摘要请求使用空工具列表和覆盖 System Prompt。
- 解析并丢弃 analysis draft，校验九部分 summary。
- 程序逐字替换“用户原话”，支持重复压缩。
- 附加 compaction boundary。

## T5：失败熔断

- 跟踪连续摘要失败。
- 三次后停止自动摘要。
- 手动摘要绕过熔断，成功后复位。

## T6：Agent 请求前集成

- 每次主 Provider 调用前先存盘、后判断摘要。
- 保持当前 trace，不摘要正在执行的用户轮次。
- 终态携带 history replacement。
- 摘要 Usage 计入总 Usage，自动失败不阻断主请求。

## T7：TUI `/compact`

- 增加 compacting 状态、spinner、取消和结果消息。
- 成功替换 Conversation，失败保留历史。
- 展示自动存盘与摘要状态。

## T8：自动化与 tmux 验收

```bash
gofmt -l .
GOCACHE=/tmp/mewcode-go-cache go test ./... -race -count=1
GOCACHE=/tmp/mewcode-go-cache go build ./...
```

在 tmux 中验证真实 `/compact`、大工具结果存盘、重新读取、失败恢复和退出清理，
逐项填写 `docs/ch08/checklist.md`。
