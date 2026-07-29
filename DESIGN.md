# Design

## Source of truth
- Status: Active
- Last refreshed: 2026-07-27
- Primary product surfaces: 终端 provider 选择界面、终端对话界面
- Evidence reviewed: `docs/ch02/spec.md`、`docs/ch02/plan.md`、`docs/ch02/checklist.md`

## Brand
- Personality: 安静、可靠、带轻微猫系辨识度的编程伙伴
- Trust signals: 明确显示当前 provider、model、工作目录、请求状态和错误
- Avoid: 过度动画、装饰性面板堆叠、模拟 GUI 的复杂终端布局

## Product goals
- Goals: 让用户在终端内完成稳定的多协议流式多轮对话
- Non-goals: tool use、文件操作、代码编辑、会话持久化
- Success signals: 输入路径清晰、首个增量前有反馈、流式过程不卡顿、退出后终端正常

## Personas and jobs
- Primary personas: 熟悉命令行的开发者
- User jobs: 选择 LLM 配置、输入问题、阅读流式回复、继续追问、安全退出
- Key contexts of use: 本地 shell 与 tmux，会调整终端宽度并使用原生 scrollback

## Information architecture
- Primary navigation: 启动时仅在多 provider 情况下进入一次选择列表
- Core routes/screens: provider 选择态、空闲对话态、等待/流式态
- Content hierarchy: 历史消息 > 当前流式回复 > 输入框 > provider/model 状态栏

## Design principles
- Principle 1: 已完成内容属于终端 scrollback，动态区只保留当前状态
- Principle 2: 任何网络等待都必须有持续、可读的状态反馈
- Tradeoffs: 优先采用 inline renderer 保留退出后的内容，不使用全屏 viewport

## Visual language
- Color: 使用终端默认前景/背景；颜色只用于状态和错误区分
- Typography: 使用终端等宽字体，不依赖特殊字体
- Spacing/layout rhythm: 消息块之间一个空行，动态区保持紧凑
- Shape/radius/elevation: 仅输入框使用简单边框，不模拟阴影
- Motion: spinner 仅在请求进行中显示
- Imagery/iconography: 启动时使用 ASCII 猫；消息使用简洁的 `●` 前缀

## Components
- Existing components to reuse: 无现有实现；采用 Bubbles v2 的 textarea、spinner、list
- New/changed components: banner、消息块、错误块、状态栏、provider 列表
- Variants and states: selecting、idle、streaming、error 后恢复 idle
- Token/component ownership: 样式集中在 `internal/tui/view.go`，不建立额外设计系统

## Accessibility
- Target standard: 终端可读性与完整键盘操作
- Keyboard/focus behavior: 启动聚焦输入框；方向键选择；Enter 提交；Alt+Enter 换行；Ctrl+C 退出
- Contrast/readability: 不能只依靠颜色表达错误，错误块同时包含明确文本
- Screen-reader semantics: 保持纯文本内容顺序，不用复杂二维表格承载对话
- Reduced motion and sensory considerations: 仅使用低频 spinner，不闪烁

## Responsive behavior
- Supported breakpoints/devices: 常见桌面终端和 tmux；不面向触屏
- Layout adaptations: WindowSizeMsg 后重设输入框、列表和 markdown 渲染宽度
- Touch/hover differences: 不适用

## Interaction states
- Loading: spinner + `Imagining… (Ns)`
- Empty: banner、就绪提示、空输入框和 provider/model 状态栏
- Error: 带错误前缀与可区分样式的文本块，随后恢复输入
- Success: markdown 定型回复 + 总耗时，输入框重新可用
- Disabled: streaming 期间不接受新提交
- Offline/slow network, if applicable: 持续更新时间；错误后不退出程序

## Content voice
- Tone: 简洁、直接、不过度拟人
- Terminology: 配置字段与协议名保留英文，如 `provider`、`model`、`base_url`
- Microcopy rules: 状态信息短句化；错误说明原因，不输出 `api_key`

## Implementation constraints
- Framework/styling system: Go、Bubble Tea v2、Bubbles v2、Lip Gloss v2、Glamour v2
- Design-token constraints: 不新增 token 层，使用少量集中样式
- Performance constraints: SSE 增量不得阻塞 Update；退出必须取消当前请求
- Compatibility constraints: inline renderer、Unicode 终端；窄屏自动换行
- Test/screenshot expectations: 在 tmux 中执行 `docs/ch02/checklist.md` 的端到端场景

## Open questions
- [ ] 暂无阻塞问题；如真实终端不可靠地区分 Alt+Enter，则在实现验收时记录兼容性范围
