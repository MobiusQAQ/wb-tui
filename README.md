# WorkBuddy TUI

参考 [Codex CLI](https://github.com/openai/codex) 设计的 **WorkBuddy 交互式终端界面（TUI）**，基于 Go + Bubble Tea 构建，**100% 兼容 npm `workbuddy-cli` 的凭据与会话格式**，专门针对 **Windows 10 (AMD64) 本机运行 + SSH 远程控制** 做了深度优化。

## 核心特性

- **零依赖单文件可执行程序**：交叉编译为单个 `workbuddy-tui-windows-amd64.exe`，无需在 Windows 10 上配置环境即可直接运行。
- **与 `workbuddy-cli` 完全互通**：
  - 共用 `~/.workbuddy-cli/auth.json` 登录态（支持浏览器授权、API Key 以及未登录时回退桌面端 WBIPC Named Pipe / Unix Socket）。
  - 共用 `~/.workbuddy-cli/sessions/wb_*.json` 会话记录，可用 `-c` / `-r` 或 `/sessions` 无缝衔接。
- **Codex CLI 风格交互体验**：
  - 流式 Markdown + 代码块渲染 + 精确 CJK 中文显示宽度换行。
  - 可折叠的模型思考过程（`Ctrl+T` / `/thinking`）。
  - 实时工具调用卡片（`read_file`、`list_dir`、`write_file` 附带 Diff 预览、`bash`）。
  - 交互式权限审批栏（`[y]` 允许本次 / `[a]` 本会话始终允许 / `[n]` 拒绝），支持 `ask`、`auto-edit`、`full-auto`、`turbo`、`strict` 五种策略及 `plan` 只读模式。
  - `/` 斜杠命令自动补全弹窗与 `@` 工作区文件模糊引用弹窗（自动内联文本/图片附件）。
  - 交互式 `/model`、`/effort`、`/sessions`、`/approval`、`/mode`、`/login` 面板，以及 `/undo`（文件回滚）、`/diff`（Git 变更摘要）、`/attach`（文本/多模态图片附件）。
  - 配置持久化（`~/.workbuddy-cli/tui-config.json`）、会话 Token 用量与上下文占比显示、完整支持无截断自定义系统提示词（`-s @file`、`WORKBUDDY_TUI_SYSTEM`、`~/.workbuddy-cli/{tui-system,god-mode-lite,god-mode}.md`）及敏感凭据路径保护（拦截 `auth.json`、`.ssh`、`.env` 等）。
- **专为 Windows 10 + SSH 优化**：
  - **Windows PE 资源与 UTF-8 清单**：内嵌 `<activeCodePage>UTF-8</activeCodePage>` 清单与版本信息。
  - **SSH 友好登录**：`/login` 支持直接在 TUI 内打印登录链接，复制到本机浏览器完成授权，无需在远程 Windows 桌面弹出浏览器；也支持输入 API Key。
  - **Windows PowerShell 原生工具执行**：修复了 `workbuddy-cli` ACP 在 Windows 上硬编码 `bash -lc` 的问题，自动使用 `powershell.exe` 并强制 UTF-8 输出 + GB18030 自动回退解码，中文输出不乱码。
  - **ConPTY / SSH 安全渲染**：禁用会阻塞 Windows ConPTY 的 OSC 11 终端背景探测；支持 `Ctrl+J` / `Alt+Enter` 换行；支持 `Ctrl+M`（`/mouse`）随时开关鼠标捕获以便在 SSH 客户端直接划词复制。

## 快速开始

### 1. 构建二进制文件

```bash
# Windows 10 (AMD64) 单文件可执行程序
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/workbuddy-tui-windows-amd64.exe ./cmd/workbuddy-tui

# 当前平台本地构建
go build -trimpath -ldflags="-s -w" -o dist/workbuddy-tui ./cmd/workbuddy-tui
```

### 2. 部署到 Windows 10 并通过 SSH 使用

将 `dist/workbuddy-tui-windows-amd64.exe` 复制到 Windows 10（例如 `C:\Users\<你>\bin\workbuddy-tui.exe` 并加入 `PATH`）。

从本机通过 SSH 连接 Windows 10 后运行：

```powershell
# 查看或完成登录（如果之前已运行过 npm 的 workbuddy login，可直接跳过）
workbuddy-tui login --no-browser

# 在项目目录启动 TUI
cd D:\projects\my-app
workbuddy-tui
```

常用启动参数：

```powershell
workbuddy-tui -c                    # 继续当前目录最近一条会话
workbuddy-tui -r wb_abc123          # 恢复指定 ID/前缀 的会话
workbuddy-tui -m hy4 --effort high  # 指定模型与思考深度
workbuddy-tui --approval auto-edit  # 自动放行文件读写，执行命令前确认
workbuddy-tui --approval turbo      # 同意所有命令，越过工作区边界读写任意路径（最激进）
workbuddy-tui --mode plan           # 只读规划模式
workbuddy-tui --no-mouse            # 启动时关闭鼠标捕获，方便直接 SSH 划词复制
```

## 非交互模式（脚本 / CI）

`-p` 单次问答后退出，答案写 stdout，可直接管道或重定向：

```bash
workbuddy-tui -p "总结这个仓库的架构" > answer.md
git diff | workbuddy-tui -p "写一条符合规范的 commit message"
cat error.log | workbuddy-tui -p --json "定位根因" | jq -r .text
```

需要读写文件或跑命令时加 `--tools`：

```bash
workbuddy-tui --tools --approval full-auto -p "把 internal/tui 里的 println 换成 log"
```

`--tools` **默认拒绝**写文件与执行命令（只读放行），必须显式选择策略：
`--approval auto-edit`（写放行、命令仍需确认已无意义，等同于放行写入）、
`--approval full-auto`（全部放行，等同于无沙箱 shell 权限）或
`--approval turbo`（同意所有命令，越过工作区边界读写任意路径，全程无确认，最激进）。

| 参数 | 说明 |
| :--- | :--- |
| `-p, --print <prompt>` | 单次执行；prompt 也可从 stdin 管道传入 |
| `--tools` | 启用工具循环（read_file / list_dir / write_file / bash），隐含 `-p` |
| `--json` | 输出 `{"ok":true,"text":...,"sessionId":...,"usage":{...}}` |
| `-c` / `-r <id>` | 续接已有会话，与 TUI 共享同一份 `sessions/*.json` |

退出码：`0` 成功；`1` 失败（错误写 stderr，`--json` 模式下写 stdout 的 `error` 字段）。
思考过程与工具日志始终走 stderr，`> out.txt` 拿到的只有答案。

## 运行上限配置

工具超时、输出上限、单轮工具轮次与上下文窗口都可调，不必重编译。优先级：**环境变量 > `~/.workbuddy-cli/tui-config.json` > 内置默认值**。

| 配置字段 | 环境变量 | 默认值 | 说明 |
| :--- | :--- | ---: | :--- |
| `commandTimeoutMs` | `WB_CMD_TIMEOUT_MS` | `60000` | 单条 bash / PowerShell 命令超时（毫秒），上限 30 分钟 |
| `maxToolOutputRunes` | `WB_MAX_TOOL_OUTPUT_RUNES` | `8000` | 单个工具结果回灌给模型的字符上限，上限 200000 |
| `maxCmdOutputBytes` | `WB_MAX_CMD_OUTPUT_BYTES` | `20000` | 命令输出缓冲上限（字节），上限 2000000 |
| `maxToolRounds` | `WB_MAX_TOOL_ROUNDS` | `500` | 单轮对话最多模型调用次数，上限 5000 |
| `contextWindowMsgs` | `WB_CONTEXT_WINDOW_MSGS` | `80` | 发送给模型的消息条数上限，上限 4000 |

例如把命令超时放宽到 10 分钟、上下文窗口放到 200 条：

```json
{
  "model": "hy4",
  "commandTimeoutMs": 600000,
  "maxToolRounds": 1200,
  "contextWindowMsgs": 200
}
```

或在单次运行时覆盖（适合脚本 / CI）：

```powershell
$env:WB_CMD_TIMEOUT_MS = "600000"
workbuddy-tui
```

非法值（`<= 0` 或超过硬上限）会被忽略并保留上一层的生效值；环境变量只在启动时读取一次。

### User-Agent 版本

客户端版本号会随请求发送给服务端（`WorkBuddy/<app> WorkBuddy/<app> CLI/<cli>`）。桌面端升级后若 CLI 版本落后，可能影响模型清单下发或风控判定，因此这两个版本段也可覆盖，无需重编译：

| 环境变量 | 作用 |
| :--- | :--- |
| `WORKBUDDY_CLIENT_VERSION` | 覆盖 `WorkBuddy/<版本>` 段（默认 `5.9.3`） |
| `WORKBUDDY_CLI_VERSION` | 覆盖 `CLI/<版本>` 段（默认 `2.165.0`） |
| `WORKBUDDY_USER_AGENT` | 整串 UA 覆盖，优先级最高 |

```powershell
$env:WORKBUDDY_CLIENT_VERSION = "5.11.4"
workbuddy-tui
```

## TUI 快捷键与斜杠命令

| 快捷键 | 功能 |
| :--- | :--- |
| `Enter` | 发送消息 / 确认选择 |
| `Ctrl+J` / `Alt+Enter` | 输入框换行（SSH 终端通用） |
| `Tab` | 补全 `/` 命令或 `@` 文件路径 |
| `↑` / `↓` | 翻阅历史输入 / 选择菜单项 |
| `PgUp` / `PgDn` (`Ctrl+U` / `Ctrl+D`) | 上下滚动对话记录 |
| `Esc` | 取消当前模型生成 / 关闭弹窗 |
| `Ctrl+T` | 展开/折叠模型思考过程 |
| `Ctrl+O` | 切换工具输出详细/精简显示 |
| `Ctrl+M` | 开关鼠标滚轮捕获（关闭后可在 SSH 直接选字复制） |
| `Ctrl+C` | 清空输入 / 中断生成 / 连按两次退出 |

常用命令：`/model`、`/effort`、`/approval`、`/mode`、`/sessions`、`/new`、`/attach`、`/diff`、`/undo`、`/compact`、`/login`、`/logout`、`/status`、`/thinking`、`/tools`、`/mouse`、`/theme`、`/clear`、`/help`、`/quit`。

## 开源协议 / License

本项目采用 [Apache-2.0 License](LICENSE) 开源。
