# Design

## Source of truth
- Status: Active
- Last refreshed: 2026-07-31
- Primary product surfaces: 终端 provider 选择界面、终端对话界面
- Evidence reviewed: `docs/ch02/spec.md`、`docs/ch02/plan.md`、`docs/ch02/checklist.md`、`internal/prompt/prompt.go`、`internal/tui/tui.go`、Bubble Tea v2 inline renderer 实现、2026-07-30 启动界面截图、2026-07-31 上下文压缩提示参考截图

## Brand
- Personality: 安静、可靠、带轻微猫系辨识度的编程伙伴
- Trust signals: 明确显示当前 provider、model、工作目录、请求状态和错误
- Avoid: 过度动画、装饰性面板堆叠、模拟 GUI 的复杂终端布局

## Product goals
- Goals: 让用户在终端内完成稳定的多协议流式多轮对话，并清晰感知工作区、模型和工具连接状态
- Non-goals: 模拟 GUI 的复杂布局、依赖鼠标的交互、会话持久化
- Success signals: 输入路径清晰、首个增量前有反馈、流式过程不卡顿、退出后终端正常

## Personas and jobs
- Primary personas: 熟悉命令行的开发者
- User jobs: 选择 LLM 配置、输入问题、阅读流式回复、继续追问、安全退出
- Key contexts of use: 本地 shell、Ghostty 与 tmux，会调整终端宽度并在会话 viewport 中滚动历史

## Information architecture
- Primary navigation: 启动时仅在多 provider 情况下进入一次选择列表
- Core routes/screens: provider 选择态、空闲对话态、等待/流式态
- Content hierarchy: 历史消息 > 当前状态与工具过程 > 完成后的正式回复 > 回复耗时与 token 摘要 > 输入框 > provider/model 状态栏

## Design principles
- Principle 1: transcript、流式回复、工具过程、输入框和状态栏由同一个全屏 `View()` 管理，禁止混用动态 renderer 与 `tea.Println`
- Principle 2: 任何网络等待都必须有持续、可读的状态反馈
- Tradeoffs: 优先保证 Ghostty/tmux 中的布局稳定和真正可见的流式输出；使用全屏 viewport 管理会话内滚动，不依赖终端原生 scrollback

## Visual language
- Color: 使用终端默认背景和默认前景色承载正式回复；思考/工具前说明使用可读的浅灰层级并保留 Markdown 代码语法色；强调色和语法色根据终端明暗背景自适应；Markdown 代码与输入区不使用不透明底色
- Typography: 使用终端等宽字体，不依赖特殊字体
- Spacing/layout rhythm: 用户消息保持简洁；思考/工具前说明使用弱化样式；上下文压缩完成使用单行灰色 `◊ Compacted: before → after estimated tokens` 提示；正式模型输出完成后使用上下横线形成独立消息块；启动 banner 的 ASCII 猫与三行环境摘要左右并排
- Shape/radius/elevation: 仅输入框使用简单边框，不模拟阴影
- Motion: spinner 仅在请求进行中显示；SSE 增量持续更新 viewport 中的当前模型文本
- Imagery/iconography: 启动时使用 ASCII 猫；消息使用简洁的 `●` 前缀

## Components
- Existing components to reuse: 无现有实现；采用 Bubbles v2 的 textarea、spinner、list
- New/changed components: banner（左侧 ASCII 猫、右侧版本/工作目录/就绪状态）、用户消息块、浅灰且支持 Markdown 语法色的思考过程、单行弱化上下文压缩提示、带上下分隔线的正式模型消息块、回复耗时与 token 摘要、错误块、状态栏、provider 列表
- Variants and states: selecting、idle、streaming、error 后恢复 idle
- Token/component ownership: 样式集中在 `internal/tui/view.go`，不建立额外设计系统

## Accessibility
- Target standard: 终端可读性与完整键盘操作
- Keyboard/focus behavior: 启动聚焦输入框；方向键选择；Enter 提交；Alt+Enter 换行；PgUp/PgDn/Home/End 与鼠标滚轮浏览 transcript；Ctrl+C 退出或取消当前任务
- Contrast/readability: 正文、状态、工具信息、代码、输入框和占位符在透明深色或浅色终端中保持清晰；不能只依靠颜色表达错误，错误块同时包含明确文本
- Screen-reader semantics: 保持纯文本内容顺序，不用复杂二维表格承载对话
- Reduced motion and sensory considerations: 仅使用低频 spinner，不闪烁

## Responsive behavior
- Supported breakpoints/devices: 常见桌面终端和 tmux；不面向触屏
- Layout adaptations: WindowSizeMsg 后重设 transcript viewport、输入框、列表和 Markdown 渲染宽度；viewport 高度占满输入区与状态区之外的剩余空间
- Touch/hover differences: 不适用

## Interaction states
- Loading: spinner + `Imagining… (Ns)`，当前模型文本在 transcript 底部流式增长
- Empty: banner、就绪提示、空输入框和 provider/model 状态栏
- Error: 带错误前缀与可区分样式的文本块，随后恢复输入
- Success: 将流式临时块原位替换为带上下分隔线的 Markdown 定型回复 + 总耗时 + 本轮累计 input/output/total token；usage 不可用时明确说明，输入框重新可用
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
- Compatibility constraints: Bubble Tea 全屏 alternate screen、Unicode 终端、支持背景色查询的现代终端（包括 Ghostty）；背景色查询不可用时采用深色主题默认值；窄屏自动换行；不使用 `tea.Println` 插入历史行
- Test/screenshot expectations: 在 tmux 中执行 `docs/ch02/checklist.md` 的端到端场景

## Open questions
- [ ] 暂无阻塞问题；如真实终端不可靠地区分 Alt+Enter，则在实现验收时记录兼容性范围
