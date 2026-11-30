# wb-tui 调试报告

- 仓库：`https://github.com/MobiusQAQ/wb-tui`（HEAD `934f94a`，v1.8.1）
- 环境：Termux / Android aarch64，`go1.27.4`，Node 26，`GOPROXY=https://goproxy.cn`
- 流程：clone → `go mod download` → `go build` → `go vet` → `go test ./...` → 用 pty 驱动真实二进制做交互回归 → 审计 3 个包（`internal/tui`、`internal/agent`+`cmd`、`internal/wb`）→ 逐条复现 → 修复 → 加回归测试。
- 结果：`go build`/`go vet` 干净，`go test ./...` 全绿（56 个 Test 函数，其中新增 17 个），本机与 `windows/amd64` 产物均可构建。

> 约定：下面括号里的「验证」都能用仓库内命令复现；未修的项在最后一节，写清了原因。

---

## 一、最严重的问题：启动空屏 5 秒（已修）

**现象**：在不回应 OSC 11 的终端里启动 TUI，前 5 秒什么也不显示。

**实测（pty，无 OSC 回应）**

```
修复前 first_frame=5.15s  has_osc11=true
修复后 first_frame=0.04s  has_osc11=false
```

**根因**：不是本项目代码直接查询的 —— `bubbletea@v1.3.10/tea_init.go` 在包 `init()` 里调用 `lipgloss.HasDarkBackground()`，termenv 于是写出 `ESC ] 11 ; ? ST` + `ESC [ 6n` 并阻塞等回包，超时值 `termenv.OSCTimeout = 5s`。Windows ConPTY、mosh、部分 SSH/Android 终端、CI 的裸 pty 都不回应，于是固定空等 5 秒。`internal/tui` 里那句「不会发送阻塞式 OSC 11 查询」的注释因此失效 —— 查询发生在 `main` 之前的依赖 `init()`。

**修复**：新增 `internal/termfix`，在 `init()` 里显式设定终端背景（`lipgloss.SetHasDarkBackground`），lipgloss 的 `explicitBackgroundColor` 一旦置位就不会再问终端。Go 按 import path 排序初始化依赖包，`github.com/MobiusQAQ/...` 排在 `github.com/charmbracelet/...` 之前，所以 termfix 一定早于 bubbletea 的 init。`-{internal/tui/theme.go, cmd/workbuddy-tui/main.go}` 各加一行空白导入锁住这个前提，支持 `WB_TERM_BACKGROUND=light|dark`、`WB_OSC_QUERY=1` 逃生口。

**测试**：`cmd/workbuddy-tui/startup_test.go::TestStartupDoesNotProbeTerminalBackground` 用 `script` 分配 pty（不回应查询），断言没有 `ESC ] 11 ; ?` 且首帧 < 3s。把 `WB_OSC_QUERY=1` 打开会让该测试失败，说明它真能捕获回归。

---

## 二、会话卡死 / 进程泄漏（已修）

### 1. `bash` 工具遇到后台子进程永不返回（会冻住整个回合）

`execBash` 把 `limitedBuf`（非 `*os.File`）接到 `cmd.Stdout`，exec 内部建管道，`Wait()` 必须等管道写端全部关闭。命令若留下持有 stdout 的后代（`sleep 3; echo hi`、`npm run dev &`、`nohup x &`），`Wait()` 就永远不返回：`EventToolFinished` 永不发出，`RunTurn` 卡死，Esc 无效。

```
复现（CmdTimeout=300ms）：execBash("sleep 3; echo hi") 阻塞 3.03s
修复后：0.30s 返回，输出含 "[command timed out after 300ms]"
```

**修复**（`internal/agent/tools.go`）：`cmd.WaitDelay = 2 * time.Second`，平台相关的 `configureCmd()` 把子进程放进独立进程组并在取消时 `kill(-pid)`（`exec_unix.go` / `exec_windows.go`）。

### 2. 超时/取消只杀直接子进程

`exec.CommandContext` 只对 `cmd.Process` 发信号，`bash -lc "sleep 20"` 的孙进程活下来占端口、写文件。现在整组回收。

**测试**：`internal/agent/exec_test.go::TestBashWithBackgroundChildDoesNotHang`（把修复拿掉会实测失败）、`TestBashTimeoutKillsGrandchildren`。

---

## 三、安全边界（已修）

### 1. 悬空符号链接把 `write_file` 写到工作区外

`PathWithinRoots` 对不存在的目标退化为「只解析父目录」，于是 `ln -s /outside/x ws/pwn` + `write_file{"path":"pwn"}` 通过校验，内核跟随链接在工作区外创建文件。

**修复**（`internal/agent/workspace.go`）：`EvalSymlinks` 失败且 `Lstat` 显示末段是符号链接时直接判定越界。

**测试**：`exec_test.go::TestDanglingSymlinkCannotEscapeWorkspace`。

### 2. plan 模式只隐藏工具，不禁止执行

`--mode plan` 只把工具清单换成 `PlanTools()` 并塞一句提示；模型（或读到的文件里的注入文本）自造 `write_file` / `bash` 调用照样执行，`full-auto` 下连审批都没有。

**修复**（`internal/agent/loop.go`）：`planModeForbids()` 在 plan 模式下直接拒绝 `write_file` / `bash` / `shell`，工具结果回「Plan 模式不允许修改文件或执行命令…」。

**测试**：`internal/agent/plan_test.go` 两个用例（plan 拒绝、default+full-auto 放行），mock 里加了 `WRITE` 触发词。

### 3. 工具参数不是合法 JSON 时静默降级

`_ = json.Unmarshal` 让 `{"commnd":"rm -rf build"` 变成空参数：`bash -lc ""` 返回 `exit 0`，模型以为命令跑成功了。

**修复**：`ToolArgs.ParseErr` + `ExecuteTool` 早退并回「工具参数不是合法 JSON」。测试：`exec_test.go::TestInvalidToolArgumentsAreRejected`。

---

## 四、流式协议与网络（已修）

| 问题 | 根因 | 修复 | 测试 |
|---|---|---|---|
| 并行工具调用被拼成一条 | SSE delta 缺 `index` 时一律落 slot 0：id 互相覆盖、name 拼成 `list_dirread_file`、arguments 非法 | `toolIndex()` 按 `index → id 映射 → 新槽位 → 当前流槽位` 解析 | `wb/sse_test.go::TestSSEToolCallsWithoutIndexStaySeparate`、`…FragmentsWithoutIndexContinueLastCall` |
| 200 + 错误信封被当成「模型什么都没说」 | `Finish()` 兜底只取 `choices[0].message`，忽略 `error` / `code+msg` | `Finish()` 改为 `(*CompletionResult, error)`，识别错误信封、非 SSE 响应（HTML/截断 JSON）并回报 | `…ErrorEnvelopeInSuccessfulBodyIsReported`、`…NonSSEBodyIsReported`、`…StreamWithoutContentIsNotAnError` |
| 单次超时被重试 3 次（默认 180s × 3 ≈ 9 分钟空等） | `IsRetryableNetworkError` 把 `context.DeadlineExceeded`（实现了 `net.Error`）判为可重试；`sendRequestOnce` 只检查外层 ctx | 超时不再重试；按阶段回「请求超时 (180s)：等待模型响应未完成」 | 现有 `retry_test.go` + 手动探针 |
| `Retry-After: <HTTP-date>` 被丢弃 | 只 `Atoi` | 增加 `http.ParseTime` 分支（10s 上限保持原设计） | `retry_test.go` |
| 长回复内存翻倍 | 每条 `data:` 行都复制进 `raw` | 只保留非 SSE 行（1MB 上限） | — |

另外两处：`Logout` 删凭据失败却报「已清理」（现在返回 error，CLI/TUI 都提示手动删除路径）；会话写入的临时文件名只带 PID，UI 与 agent 两个 goroutine 写同一会话会互相 `O_TRUNC`（现在 `writeFileAtomic` 用唯一后缀 + rename，rename 失败清理 tmp）。

---

## 五、TUI 交互（已修）

1. **面板打开时按 Enter 会「隐形授权」工具执行**：`handleKey` 先判 `pendingPerm` 再判 modal，而 `View()` 只画 modal，权限条完全看不见。现在 modal 优先，且 `EventToolPermission` 到达时自动关闭面板并提示。测试：`internal/tui/interaction_test.go::TestModalDoesNotSwallowPermissionAnswer`（拿掉修复即失败）。
2. **补全弹窗选中项跑到屏幕外，Enter 执行看不见的命令**（连按 19 次可 `Enter` 触发 `/quit`）。现在弹窗按选中项滑动窗口渲染。测试：`TestPopupWindowKeepsSelectionVisible`。
3. **未登录时按 Enter 会先清空输入再报错**，整段 prompt 与附件丢失且不进历史。现在鉴权前置，输入保留。
4. **`/sessions`、`/new` 在回合进行中直接切换**，旧流继续写进新视图、`busy` 卡住。现在要求先 Esc 取消。
5. **取消/出错后工具卡片永远转圈**：`EventTurnCancelled/TurnError/agentClosed` 现在把仍 `toolRunning` 的条目收尾。
6. **`/compact` 结束后不冲刷队列**，排队消息被推迟到下一次无关回合；`/compact` 期间活动行还会显示「第 0 轮 · 9223372036s」（`turnStartedAt` 零值）。两处都已修。
7. **同一条 `!` 命令并发执行结果错位**：`shellItems[seq]` 写了从未读，回填靠命令文本匹配。现在按 seq 精确回填。
8. **先上色再换行**：`WrapText(theme.Render(dl), w)` 把 ANSI 转义字节算成显示列，diff/模态行中文严重提前换行。现在先换行再逐行上色；`!` shell 输出也补上了换行（原来超宽行被终端裁掉）。

---

## 六、CLI 一致性（已修）

- `--approval turboo` / `--approval fullauto` 静默退化成 `ask`，状态栏却显示错拼 —— 现在两种模式都校验并报错退出。
- `-p` 忽略 `tui-config.json` 的 model/effort/approval/mode；`--effort High`（大小写）与非法值被静默吞掉 —— 现在与交互模式共用同一套校验和默认值（`--effort high` 可用，非法值报错）。
- `-p --tools -s @sys.md` 丢失自定义系统提示（`RunTurn` 用空的 `CustomSystem` 重建提示）；`-p -r` 每次多塞一条空 system 消息，旧提示无限累积。两处都修了。
- `logout` 吞掉错误，删不掉凭据也说「当前未登录」。

---

## 七、确认存在但本次未修（附原因）

| 问题 | 位置 | 为什么不改 |
|---|---|---|
| `bash` 绕过「敏感路径保护」（`cat ~/.ssh/id_rsa`） | `internal/agent/tools.go` | 需要对命令做启发式分词判定，误报会直接拦掉正常命令（`git log -- .env`、`grep pem`），属于产品决策，建议配白名单/正则策略单独设计 |
| `Session.Stats` / `Messages` 与渲染 goroutine 无锁 | `dispatch.go` / `render.go` | 修法会改变「累计 token」语义（要用逐轮快照），且本机 `-race` 在 android/arm64 不可用，无法给出验证；建议单独 PR 引入 `SessionSnapshot` |
| 损坏会话文件静默丢弃（`LoadSession` 无法区分「不存在」与「坏了」） | `sessions.go:readSessionFile` | 需要改函数签名并透传到 CLI/TUI 提示层，影响面大；本次只修了「`messages: null` 被当成损坏」这一条误杀 |
| IPC 无 `id` 的错误帧被丢弃、`HasWBIPC()` 只看 endpoint.json 是否存在 | `internal/wb/ipc.go`、`client.go` | 依赖桌面端协议形态，无法在本环境实测（无 WorkBuddy 桌面端），只做静态判断风险高 |
| `HasAuth()` 只判 token 非空，过期仍显示「已登录」 | `client.go` | 与刷新链路交互复杂（API Key 会话、enterprise scope），改动容易把「能自动刷新」的用户判成未登录 |
| `CliHome()` 退化为相对路径 `.workbuddy-cli` | `sessions.go` | 只在 `UserHomeDir()` 失败时触发；换 XDG/临时目录策略会影响现有用户凭据位置，需要迁移逻辑 |

---

## 八、复现与验证命令

```bash
# 依赖（国内网络）
export GOPROXY="https://goproxy.cn,https://proxy.golang.com.cn,direct" GOSUMDB=off
go mod download

# 构建 / 静态检查 / 测试
go build ./... && go vet ./... && go test ./...

# 只跑本次新增的回归测试
go test ./internal/agent/ -run 'TestBash|TestDangling|TestInvalidTool|TestPlanMode|TestCompactContext'
go test ./internal/wb/ -run 'TestSSE'
go test ./internal/tui/ -run 'TestPopupWindow|TestModalDoesNot'
go test ./internal/termfix/
go test ./cmd/workbuddy-tui/ -run TestStartupDoesNotProbeTerminalBackground -v

# 产物
go build -trimpath -ldflags="-s -w" -o dist/workbuddy-tui ./cmd/workbuddy-tui
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/workbuddy-tui-windows-amd64.exe ./cmd/workbuddy-tui
```

交互回归用的 pty 驱动器留在 `debug/ptydrive.py`（`python3 debug/ptydrive.py --send:'/help' --sleep:0.5 --send:'\r' --quit`），可以复现「启动耗时」「按键序列」「渲染宽度」这三类问题。注意：`/storage` 分区不可执行，二进制要先 `cp` 到 `$HOME` 再跑。

---

## 十、Windows 10 真机实测（w10@10.10.0.1）

环境：`Microsoft Windows NT 10.0.19045`（Win10 22H2）、`AMD64`、PowerShell 5.1.19041，OpenSSH Server。
已装官方构建 `workbuddy-tui 1.9.0 (934f94a)` 于 `C:\Users\86135\bin\workbuddy-tui.exe`，账号已登录（`繁华`，token 有效至 2026-12-28），`tui-config.json` 里写的是 `approval: full-auto`。
本次实测二进制：`C:\Users\86135\bin\wbt-debug.exe`（1.8.1 + 本文全部修复，交叉编译产物）。

| 测试项 | 结果 |
|---|---|
| `version` / `status` | 正常，正确读到 `browser` 登录态与域名、接口地址、过期时间 |
| `models`（实时扫描） | `source=remote-config`，17 个模型（hy4std / hy4flash-free / deepseek-v4.1-flash / glm-5.4 …） |
| `-p --json "只回复三个字：收到"` | **1.47s** 返回 `{"ok":true,"text":"收到",…,"usage":{…659 tokens}}` |
| `-p --tools --approval full-auto`（写文件） | 3.37s，`note.txt` 内容 `hello-from-wbt-debug`，工具卡片/参数解析正常 |
| `-p --tools --approval full-auto`（shell：`Start-Sleep 3; echo hi`） | 6.52s，输出 `hi`，没有卡死 |
| `--mode plan -p --tools --approval full-auto`（要求写 `pwn.txt`） | 模型明确说明「当前处于计划模式，暂不执行写入」，文件未创建 |
| `--approval turboo` / `-p --effort bogus` | 均 `exit 1` 并给出中文错误（修复前会静默退化） |
| `-p -r <id> -s @sys.md` 连续 3 次 | 会话文件里 system 消息 **恰好 1 条**，同时含工作区说明与自定义提示（修复前会 1+3 条堆积） |
| `-p --tools`（不给 `--approval`，配置是 full-auto） | **写入被拒**、文件未创建；显式 `--approval full-auto` 才放行（修复前会静默继承 full-auto 直接落盘） |
| SSH + ConPTY 启动 TUI | 首帧 **0.78s**（含 SSH 握手），渲染正常（`[windows/powershell]`、模型 `hy4flash-free (high)`、审批按配置 `full-auto`），**无 OSC 11 查询** |
| Windows 超时/孙进程回收（交叉编译的 `go test -c` 探针，`CmdTimeout=2s`，`ping -n 15`） | 修复前 **14.29s** 才返回（等到 ping 自己结束）；修复后 **2.20s** 返回并带 `[command timed out after 2s]`，无残留 `ping` 进程 |

两点与 Linux/pty 不同的实测结论：

1. **Windows 原生不查询 OSC 11**（termenv 的 windows 分支只读 `COLORFGBG`），所以启动空屏 5s 只发生在 POSIX/pty 侧（Termux、SSH 终端、CI）；真机上新旧二进制 `--help` 都是 ~58ms。`termfix` 在 Windows 上是无副作用的保险。
2. Windows 的进程树回收需要 `taskkill /T /F` + `CREATE_NEW_PROCESS_GROUP`（`internal/agent/exec_windows.go`），仅靠 `Process.Kill()` 会漏掉孙进程 —— 这一条是本次在真机上补上的。

---

## 九、改动文件一览

```
新增：internal/termfix/{termfix.go,termfix_test.go}
      internal/agent/{exec_unix.go,exec_windows.go,exec_test.go,plan_test.go}
      internal/wb/sse_test.go  internal/tui/interaction_test.go
      cmd/workbuddy-tui/startup_test.go  debug/ptydrive.py
修改：internal/agent/{tools.go,workspace.go,loop.go,compact.go,compact_test.go}
      internal/tui/{keys.go,autocomplete.go,dispatch.go,app.go,render.go,theme.go}
      internal/wb/{sse.go,client.go,retry.go,sessions.go,config.go,auth.go}
      cmd/workbuddy-tui/{main.go,print.go}
```
