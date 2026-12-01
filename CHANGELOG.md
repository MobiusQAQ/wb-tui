# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

- Startup no longer waits 5 seconds on terminals that ignore the OSC 11 query
  (Windows ConPTY, mosh, bare ptys, CI runners): bubbletea's package `init()`
  queried the background colour before `main` ran, and termenv blocked for
  `OSCTimeout`. `internal/termfix` now pins the assumed background first;
  `WB_TERM_BACKGROUND=light|dark` overrides it.
- `bash` tool no longer freezes the turn when a command leaves a background child
  holding the output pipe (`sleep 3; echo hi`, `npm run dev &`), and timeouts /
  cancellations now reap the whole process group instead of orphaned
  grandchildren.
- `write_file` can no longer escape the workspace through a dangling symlink.
- `plan` mode actually refuses `write_file` / `bash` instead of only hiding them
  from the tool schema.
- Streaming tool calls that omit `index` no longer merge into one mangled call.
- A 200 response carrying an error envelope (or a non-SSE body) is reported as an
  error instead of an empty completion.
- A single request timeout is no longer retried three times (~9 minutes of dead
  air), and the message names the phase that timed out.
- `Retry-After` in HTTP-date form is honoured (still capped at 10s).
- Session/auth/config writes use unique temp names, so the UI and the agent loop
  can no longer truncate each other's half-written JSON.
- `logout` reports a failed credential removal instead of claiming success.
- TUI: a permission prompt arriving while a panel is open is no longer granted
  invisibly by that panel's Enter key.
- TUI: the autocomplete popup scrolls with the selection, so Enter can no longer
  run a command that is off-screen (including `/quit`).
- TUI: an unauthenticated Enter keeps the prompt instead of clearing it.
- TUI: `/sessions` and `/new` refuse to switch sessions mid-turn.
- TUI: cancelled turns finalise tool cards instead of spinning forever.
- TUI: `/compact` flushes queued messages and shows a sane elapsed time.
- TUI: concurrent `!` shell commands fill in the right transcript entry.
- TUI: diff rows and `!` output wrap by display width (ANSI bytes are no longer
  counted as columns, wide lines are no longer clipped).
- `--approval` and `--effort` are validated in both the TUI and `-p` mode, which
  now also honours `tui-config.json` defaults for model/effort/mode — but `-p`
  deliberately keeps its documented deny-by-default tool policy instead of
  inheriting an interactive `full-auto`.
- Windows: cancelled or timed-out commands are killed as a process tree
  (`taskkill /T /F` with `CREATE_NEW_PROCESS_GROUP`), so grandchildren no longer
  survive or keep `Wait()` blocked.
- `-p --tools -s @file` keeps the custom system prompt; `-p -r` no longer piles up
  a stale system message per resume.
- Compaction no longer produces an orphan `tool` message (and skips writing when
  it would not reduce the history).

## [1.8.10] - 2026-12-02

### Added

- **探索提醒（只对模型生效，不显示在 TUI）**：一轮里没有任何写操作就记一次“空转”，
  连续 `exploreWarnRounds`（默认 8）轮后在请求里临时插入一条 system 提醒，要求先落地
  文件；到 `exploreHardRounds`（默认 16）轮时要求二选一：立刻 `write_file`/`edit`
  落地产物，或把结论与缺失信息说明给用户并收尾。提醒只注入当次请求、不写进会话，
  也不占预算（在 `windowMessages` 之后追加）。`/plan` 模式不触发。
  - 配置：`exploreRemindRounds` / `WB_EXPLORE_REMIND_ROUNDS`（0 = 关闭）。
  - 写操作判定：`write_file`/`edit` 看快照；`bash`/`shell` 只在**命令位**匹配写动词
    （cp/mv/rm/Set-Content/unzip/git commit…）或重定向，`Get-Content`、`grep`、
    `git status`、`cmd /c echo` 不会被误判为“有进展”。

## [1.8.9] - 2026-12-02

### Fixed

- **崩溃：`fallbackSummary` 切片越界**（`slice bounds out of range [:80] with capacity 320`）。
  原来用 `len(first) > 80`（字节）判断、却按 `[]rune(first)[:80]` 切片，中文一行 27 个
  字就有 81 字节，但只有 27 个 rune，于是 panic 把整个 TUI 打死（`wb_de4445c2…` 就是
  这样崩在 `maybeAutoCompact → CompactContext → fallbackSummary`）。现在按 rune 判断
  再切；`git HEAD` 的 12 字符截断同样改为按 rune，避免切坏多字节字符。
- **agent goroutine 的 panic 不再杀进程**：`RunTurn` 加了 recover，任何 panic 转成一次
  `请求出错` 事件，会话继续可用。

### Changed

- **截断保留头+尾**：工具输出超过 `maxToolOutputRunes` 时现在保留首 3/4 与尾 1/4，
  并标出中间略去的字符数。错误信息与退出码都在尾部，只留头会逼模型重跑同一条命令
  （实测 `wb_de4445c2…` 有 52/212 次结果被截断、同一条解压命令跑了 6 次）。
- **重复调用提示**：同一轮里同一条 bash/shell 命令第二次及以后出现时，输出前面会加
  “本次调用与本轮第 N 次完全相同，已重复 M 次，请换方法或基于现有结果继续”。
- **只读工具结果去重**：`read_file` / `list_dir` 在同一轮内相同参数再次调用时直接复用
  上次结果（标注 `unchanged (cached)`）；一旦有写操作或命令执行，缓存立即失效。

## [1.8.8] - 2026-12-02

### Fixed

- **启动时窗口未知导致过早压缩**：恢复会话（`-c`/`-r`）时远程模型列表往往还没拉到，
  `ModelWindowTokens` 停在 128k 默认值，压缩阈值随之变成 `0.3×128k = 38.4k`。于是
  1M 窗口的模型在“刚起步”阶段就被压缩，摘要写成“尚未读取任何具体文件”，模型随后
  从零重新探索（实测 `wb_e9aced57…`：141 轮、445 万 prompt token、62 次工具调用，
  全是探索，摘要却停在起步阶段）。新增 `wb.StaticModelWindows` 静态表，`NewModel`
  与模型加载/切换三处都会同步窗口。
- **过薄的历史不再压缩**：中段少于 `MinCompactMiddleTokens`（默认 6000，
  `WB_COMPACT_MIN_MIDDLE_TOKENS` / `compactMinMiddleTokens`）时直接跳过，避免生成
  “什么也没读过”的负收益摘要。

## [1.8.7] - 2026-12-01

### Changed

- **预算模式下条数窗口放宽到 150 条**：之前 `contextWindowMsgs` 默认 80，会先于预算
  生效，导致把 `/budget` 从 24k 调到 96k/160k 后请求内容完全不变（实测一条 154 条的
  会话在 24k/96k/160k 下都只发 81 条、62.8k token）。现在预算 > 0 时条数上限取
  `max(contextWindowMsgs, 150)`，预算成为真正的闸门；显式设更大的
  `contextWindowMsgs` 仍然优先，预算关闭时仍按 80 条走。
  新增配置 `contextWindowMsgsBudgeted` / 环境变量 `WB_CONTEXT_WINDOW_MSGS_BUDGETED`。
- `/budget` 提示现在同时显示生效的条数上限，便于核对。

## [1.8.6] - 2026-12-01

### Changed

- **压缩阈值改为按模型窗口的比例**：轮前 `0.3 × 窗口`、轮中 `0.7 × 窗口`
  （`compactPreSendRatio` / `compactMidTurnRatio`，环境变量
  `WB_COMPACT_RATIO_PRE` / `WB_COMPACT_RATIO_MID`）。固定的 40k 是照 24k 请求预算
  定的，对 960k/1M 窗口的模型来说压缩频率高了约 10 倍。单次压缩调用仍受
  `compactTokenCap`（默认 200k）与 `2 × 请求预算` 的下限约束；模型窗口未知时回退到
  `autoCompactThresholdTokens`。

### Fixed

- **摘要退化**：压缩会把上一份摘要当成普通消息再压一次，导致留下的摘要变成
  “当前任务：生成结构化上下文摘要”，任务细节全丢（实测一条 191 轮、257 万 prompt
  token 的会话只剩 4.5k 摘要且已退化）。现在上一份摘要会被原样带过来、只在其上
  增补新内容（`splitPrevSummary` + `mergeSummaries`），且中段没有新的用户/工具内容
  时直接跳过压缩。
- 页脚与 `/budget` 现在显示真实生效的压缩阈值（`ctx 18.0k/24.0k 75% · 压@200k`）。

## [1.8.5] - 2026-12-01

### Fixed

- **压缩抖动**：把自动压缩阈值压到 6000 做压力测试时，一轮里触发了 60 次模型调用、
  消耗 62.8 万 prompt token —— 每轮都重新压缩，而摘要又丢掉了"已处理到第几个文件"，
  模型于是反复重读。现在两次压缩之间至少间隔 3 轮，且要求转写区较上次压缩后增长
  25% 才允许再次压缩（`shouldRecompact`）。
- **摘要保留进度清单**：压缩提示词新增【进度清单】章节，要求逐条列出已完成与待处理
  项，并保留文件名/序号等可核对标识，避免压缩后重复执行。

## [1.8.4] - 2026-12-01

### Changed

- **转写区渲染前缀缓存**：`renderTranscript` 现在只重画最后一个条目，之前的内容按
  （宽度、思考展开、详细工具、主题）缓存，任何对旧条目的修改都会通过
  `renderEpoch` 让缓存失效。之前每帧都要重新跑一遍全文 Markdown 渲染与 CJK 换行，
  1.24 MB 的大会话单帧 18 ms；缓存命中后只剩最后一帧的成本。
- **自动压缩改为轮内复查**：以前只在一轮开始前检查一次，一轮里几十次工具调用
  攒出来的输出不再复查。现在每轮开始都检查 `shouldAutoCompact`，超阈值即压缩；
  压缩提示不再重放转写区（轮内重放会打乱正在进行的工具卡片）。

## [1.8.3] - 2026-12-01

### Changed

- **工具输出上限 8000 → 3000 runes**，超出部分不再直接丢弃：完整内容写到
  `~/.workbuddy-cli/tool-output/<tool>-<ts>.txt`，模型拿到"头部 + 路径 + 总字符数"，
  需要时用 `read_file` 分段读回。之前静默截断会让模型以为已经看到全部。
- **历史工具调用参数也会被省略**：一轮里 1.5–3.5 KB 的内联脚本在窗口内能占到
  prompt 的 27%，现在旧轮次的 `tool_calls.arguments` 超过 600 字符就替换成
  `{"_elided":"历史工具调用参数已省略"}`（调用名、id 保留）。
- **会话保存去重 + 去掉缩进**：`SaveSession` 改用 `json.Marshal`，且与上次写入
  内容完全相同时直接跳过。每轮工具往返都会保存一次，其中约一半是逐字节相同的。

### Added

- `/budget` 命令：查看/设置单次请求的上下文预算（`/budget 16000`、`/budget off`），
  持久化到 `tui-config.json` 的 `contextBudgetTokens`。
- 页脚上下文显示改为 **`ctx 已用/预算 百分比`**（此前按模型窗口算，1M 窗口下永远
  显示个位数百分比，没有参考价值）。

## [1.8.2] - 2026-11-30

### Fixed

- **上下文无上限导致长会话循环**：`windowMessages` 以前只按条数裁剪（80 条），
  单条工具结果可达 8k runes，实测一次请求能到 6 万 token；越过模型窗口后被
  服务端静默截断，模型随之"忘记"刚做过什么，开始反复调用同一个工具。现在加了
  `ContextBudgetTokens`（默认 24000）令牌预算：先按需把历史工具输出缩到 600 字符
  并标注"已省略"，不够再按最旧优先丢整段，尾部最近 6 条消息永不裁剪，工具调用
  与结果的配对保持不变。实测两条 dsh+web 会话的请求体从 60222/63013 token 降到
  24338/24523 token。
- **历史 thinking 不再回传**：`buildChatPayload` 以前把每条 assistant 的
  `reasoning` 原样发给服务端（占请求 12–32%），而它既不影响回答又有计费。
  默认关闭，`WB_SEND_HISTORY_REASONING=1` 可恢复。
- **自动压缩**：新增 `AutoCompactThresholdTokens`（默认 40000），一轮开始前
  超过阈值先跑 `CompactContext` 并把结果作为通知显示，避免会话无限膨胀。
- **流式渲染**：流式增量不再每个 token 全量重绘一次转写区，改为标记脏页由
  spinner tick 统一刷新，长回答不再把 UI 线程钉死。
- **banner 每帧读盘**：登录态与 WBIPC 探测结果缓存 2 秒，不再每次重绘都读
  `auth.json`。

### Added

- 配置项 `contextBudgetTokens` / `autoCompactThresholdTokens`，对应环境变量
  `WB_CONTEXT_BUDGET_TOKENS` / `WB_AUTO_COMPACT_TOKENS`。

## [1.8.1] - 2026-11-29

### Fixed

- `-p -s @file` did not expand the path: print mode passed the raw `@<path>`
  string to the prompt builder, so the file was never read and the model got a
  path string instead of its instructions.

## [1.8.0] - 2026-11-29

### Added

- `-p` / `--print` non-interactive mode: run one turn, write the answer to
  stdout and exit. Works with `-c` / `-r` / `-m` / `--effort` / `-s`, accepts the
  prompt from stdin, and supports `--json` for machine-readable output.
- `--tools` to enable the tool loop (read_file / list_dir / write_file / bash)
  in print mode. Deny-by-default: writes and commands are refused unless
  `--approval auto-edit` or `--approval full-auto` is passed explicitly.
- `CHANGELOG.md`, `CONTRIBUTING.md`, `SECURITY.md`, `.editorconfig`,
  `.golangci.yml`.
- `UsageInfo` now serialises with camelCase JSON tags so `--json` output is
  parseable by scripts.

## [1.7.1] - 2026-11-29

### Fixed

- Command timeouts were reported as a bare `exit -1`. `execBash` tested
  `*exec.ExitError` before the deadline, so a command killed by the timeout
  context (which surfaces as `ExitError` with code `-1`) looked like an ordinary
  failure. The model could no longer tell "timed out" from "failed".
- The timeout message printed a hardcoded `60s` even after `CmdTimeout` became
  configurable.

## [1.7.0] - 2026-11-29

### Added

- `commandTimeoutMs`, `maxToolOutputRunes`, `maxCmdOutputBytes`,
  `maxToolRounds` and `contextWindowMsgs` in `tui-config.json`, with `WB_*`
  environment overrides and hard ceilings.
- `WORKBUDDY_CLIENT_VERSION` / `WORKBUDDY_CLI_VERSION` to follow the desktop
  client release train without rebuilding; `WORKBUDDY_USER_AGENT` still replaces
  the whole header.

### Changed

- GitHub Actions upgraded to checkout v7, setup-go v7, upload-artifact v7,
  download-artifact v8, action-gh-release v3 (Node 20 deprecation).

## [1.6.0] - 2026-11-29

### Added

- Apache-2.0 license.
- Network retries with `Retry-After` support.
- Context compaction (`CompactContext`).
- `stream_options` usage passthrough.

### Fixed

- `SaveSession` errors are no longer swallowed.

## [1.5.0] - 2026-11-28

### Added

- Config persistence in `~/.workbuddy-cli/tui-config.json`.
- Session token usage and context ratio display.
- `/attach` (text/image attachments), `/undo` (roll back the last `write_file`).
- Windows resource metadata via go-winres.
- Un-truncated custom system prompt loading (`-s @file`,
  `WORKBUDDY_TUI_SYSTEM`, `~/.workbuddy-cli/{tui-system,god-mode-lite,god-mode}.md`).
- Sensitive credential path protection (`auth.json`, `.ssh`, `.env`, keys).

### Fixed

- Cancelling a turn left dangling `assistant(tool_calls)` messages without the
  matching `tool` results, corrupting the session for the next call.

## [1.4.1] - 2026-11-28

### Added

- Initial public release: Codex-style TUI over `workbuddy-cli` credentials and
  sessions, Windows 10 / SSH focus.
