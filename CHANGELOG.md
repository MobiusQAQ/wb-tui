# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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
