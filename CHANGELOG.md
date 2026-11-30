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
