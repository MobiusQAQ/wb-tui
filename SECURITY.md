# Security Policy

## Reporting a vulnerability

Please **do not** open a public issue for security problems. Report privately via
GitHub Security Advisories ("Security" tab → "Report a vulnerability") or email
the maintainer listed on the repository profile.

Include:

- affected version (`workbuddy-tui version`)
- platform (Windows version / SSH setup)
- a minimal reproduction, and the impact you believe it has

You can expect an initial response within a few days. Please allow time for a fix
before public disclosure.

## Threat model

`workbuddy-tui` runs an LLM with tool access on the user's machine. That means:

- The model can **read, write and execute** inside the workspace roots when a
  tool is approved. Treat `--approval full-auto` as "unsandboxed shell access".
- Credential stores under `~/.workbuddy-cli/`, `~/.ssh/`, `~/.aws/` and similar
  are blocked by `agent.IsSensitivePath`. Setting `WORKBUDDY_ALLOW_SENSITIVE=1`
  disables that guard and is not recommended.
- Session files under `~/.workbuddy-cli/sessions/` contain full conversation
  history, including anything the model read or produced.

The `bash` tool executes through PowerShell on Windows and `bash -lc` elsewhere.
It is not a sandbox: `cmd.Dir` only sets the working directory.

## Out of scope

- Prompt-injection payloads that only cause the model to say something rude.
- Requests that require the attacker to already have code execution or write
  access to the user's profile.
