# ch08 上下文压缩与工具结果存盘验收清单

> 状态：`[ ]` 未执行，`[x]` 通过，`[!]` 失败，`[-]` 外部阻塞。

## A. 配置与消息模型

- [x] A1：Provider 支持可选正整数 `context_window`。
- [x] A2：未配置窗口时关闭自动摘要，但存盘与 `/compact` 可用。
- [x] A3：Conversation Replace 和新增元数据均深拷贝。
- [x] A4：内部元数据不改变 OpenAI/Anthropic 协议消息。

## B. 工具结果存盘

- [x] B1：超过 32 KiB 的单结果写入磁盘。
- [x] B2：单条工具消息超过 64 KiB 时按大小降序依次存盘。
- [x] B3：完整文件内容与原始结果逐字一致。
- [x] B4：预览不超过 4 KiB 且不切断 UTF-8。
- [x] B5：预览包含大小和工作区相对路径。
- [x] B6：session 目录为 0700，结果文件为 0600。
- [x] B7：已存盘结果不会重复写文件。
- [x] B8：`.mewcode/tool-results/` 被 Git 忽略。
- [x] B9：写入失败不丢失原始结果并明确报错。

## C. 自动摘要

- [x] C1：每次主 API 请求前先存盘、后判断摘要。
- [x] C2：估算达到窗口 80% 时触发。
- [x] C3：当前执行轮次保持原始结构。
- [x] C4：摘要使用当前 Provider/Model。
- [x] C5：摘要请求 Tools 为空并覆盖普通 System Prompt。
- [x] C6：摘要 Prompt 首尾都禁止工具调用。
- [x] C7：先输出 analysis draft，再输出正式 summary。
- [x] C8：analysis draft 被丢弃。
- [x] C9：正式摘要包含固定九部分。
- [x] C10：缺少标签、标题、空内容或返回工具调用均失败。

## D. 用户原话与边界

- [x] D1：用户原始消息由程序逐字注入，不采用 LLM 改写内容。
- [x] D2：多次摘要后仍保留全部用户原话和顺序。
- [x] D3：内部合成用户消息不混入“用户原话”。
- [x] D4：摘要后附加独立 compaction boundary。
- [x] D5：boundary 要求文件细节重新读取并禁止脑补代码。

## E. 熔断与手动命令

- [x] E1：自动摘要失败不阻断主请求。
- [x] E2：连续失败三次后停止自动摘要。
- [x] E3：熔断后 `/compact` 仍可调用。
- [x] E4：任意摘要成功后复位失败计数并解除熔断。
- [x] E5：`/compact` 不写入用户历史。
- [x] E6：空历史、失败、成功和取消均恢复 idle 输入。

## F. Agent、TUI 与回归

- [x] F1：history replacement 先替换旧历史，再追加当前 trace。
- [x] F2：当前 trace 的存盘结果进入持久内存历史。
- [x] F3：摘要 Usage 计入本轮 Usage。
- [x] F4：TUI 展示存盘、摘要、失败与熔断状态。
- [x] F5：OpenAI 与 Anthropic 普通请求行为无回归。
- [x] F6：`go test ./... -race -count=1` 通过。
- [x] F7：`go build ./...` 通过。
- [x] F8：`gofmt -l .` 无输出。
- [x] F9：diff 不包含真实配置、凭据、存盘结果或无关改动。

## G. tmux 端到端

- [x] G1：真实 `/compact` 显示 Compacting 状态并成功替换历史。
- [x] G2：摘要后继续追问可正确衔接。
- [x] G3：大工具结果生成工作区相对存盘路径。
- [x] G4：模型按 boundary 要求通过 `read_file` 重新读取细节。
- [x] G5：退出后终端恢复且无残留 tmux 会话。

## 验收记录

- 日期：2026-07-30
- Go 版本：`go1.26.5 darwin/arm64`
- 分支：`chapter/ch08`
- 自动化：`go test ./... -race -count=1`、`go vet ./...`、
  `go build ./...`、`gofmt -l .` 全部通过。
- tmux：`mewcode-ch08-e2e`，验收后已退出并清理。
- Provider：真实 OpenAI-compatible `deepseek-v4-flash`。
- 结果：启动时 Context7 保持 `connected (2 tools)`；先记录原话
  `请记住这句原话：ch08-用户原话-不可改写。只回复“已记住”。`，执行
  `/compact` 后显示 `Context compacted: 2 → 2 messages`，后续请求能从
  “用户原话”部分逐字复制完整文本。随后 `grep` 返回 81,855 bytes，自动存入
  `.mewcode/tool-results/<session-id>/...txt`；模型收到预览后调用
  `read_file` 读取前 5 行并正确报告路径和第一行。
- 清理：结果 session 目录与 tmux 会话已移出工作区/清理；用户已有
  `docs/plan/`、`hello.txt`、`note.txt` 未修改。
