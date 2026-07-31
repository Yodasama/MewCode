<div align="center">

# MewCode

**一个安静、可靠的终端 AI 编程助手。**

在你的工作目录中理解代码、调用工具、执行修改，并把控制权留在你手里。

</div>

---

## 特性

- **多模型接入**：支持 Anthropic、OpenAI 及 OpenAI-compatible API。
- **真正的流式 TUI**：全屏 transcript viewport、Markdown 定型、代码语法高亮与明暗主题自适应。
- **按需工具发现**：模型先通过 `search_tools` 查找能力，再加载所需工具，减少上下文开销。
- **完整开发工具链**：读取、搜索、创建、精确编辑文件，以及受控执行 shell 命令。
- **纵深权限控制**：提供 `strict`、`default`、`permissive` 模式和项目级规则，高风险操作可逐次确认。
- **MCP 集成**：支持 `stdio` 与 `streamable_http`，外部工具沿用相同的权限和执行链路。
- **上下文管理**：自动存盘大型工具结果，在接近模型窗口时压缩历史，也可使用 `/compact` 手动触发。

## 快速开始

### 1. 构建

需要 Go 1.26 或更高版本。

```bash
git clone https://github.com/Yodasama/MewCode.git
cd MewCode
go build -o mewcode ./cmd/mewcode
```

### 2. 配置

创建全局配置 `~/.mewcode/config.yaml`，或在项目中创建
`.mewcode/config.yaml`：

```yaml
providers:
  - name: my-provider
    protocol: openai
    model: your-model
    base_url: https://your-provider.example/v1
    api_key: YOUR_API_KEY
    thinking: false
    context_window: 128000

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

`protocol` 可选 `openai` 或 `anthropic`。项目配置会覆盖全局 Provider，
权限规则和 MCP Server 则按层合并。配置文件已被 `.gitignore` 忽略，请勿提交
真实 API key。

### 3. 运行

在希望 MewCode 操作的项目目录中启动：

```bash
/path/to/MewCode/mewcode
```

启动目录就是本次会话的工作区边界，文件工具无法越出该目录。

## 常用命令

| 命令 | 作用 |
|---|---|
| `/plan` | 进入只规划、不执行写操作的 PLAN 模式 |
| `/act` | 返回可执行工具的 ACT 模式 |
| `/permissions strict` | 切换为严格权限模式 |
| `/permissions default` | 切换为默认权限模式 |
| `/permissions permissive` | 切换为宽松权限模式 |
| `/compact` | 手动压缩当前对话上下文 |
| `/exit` | 退出 MewCode |

界面支持 `Alt+Enter` 换行，使用鼠标滚轮或
`PgUp` / `PgDn` / `Home` / `End` 浏览对话。运行中按 `Ctrl+C`
取消当前任务，空闲时按 `Ctrl+C` 退出。

## MCP

MCP Server 可以配置在全局或项目配置中：

```yaml
mcp_servers:
  local-tools:
    transport: stdio
    command: node
    args: ["./server.js"]
    timeout: 30s

  remote-tools:
    transport: streamable_http
    url: https://example.com/mcp
    headers:
      Authorization: "Bearer ${MCP_TOKEN}"
    timeout: 30s
```

单个 Server 连接失败不会阻止 MewCode 启动；可用工具会注册为
`mcp__<server>__<tool>`，并继续接受权限检查。

## 安全设计

- 文件读写限制在启动工作区内，并校验符号链接与路径逃逸。
- `.git/**`、`.mewcode/config.yaml` 等敏感路径受到额外保护。
- shell 命令在执行前经过结构化检查，敏感参数在摘要中脱敏。
- `deny` 规则与硬安全边界不能被会话授权或宽松模式覆盖。
- 大型工具结果写入 `.mewcode/tool-results/`，文件权限默认为 `0600`。

## 开发

```bash
go test ./...
go test ./... -race
go vet ./...
```

项目按章节保留规格、计划、任务和验收记录，位于 [`docs/`](docs/)。
当前版本为 `v0.1.0`，仍在积极开发中。
