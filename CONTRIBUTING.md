# Contributing

## Requirements

- Go 1.26+ (the version is pinned in `go.mod`; CI reads it from there)
- A `workbuddy-cli` login is **not** required for development — set
  `WORKBUDDY_ACP_MOCK=1` to run against the built-in mock completion.

## Build

```bash
go build -o dist/workbuddy-tui ./cmd/workbuddy-tui

# Windows single binary (cross-compile from macOS/Linux/Termux)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -trimpath -ldflags="-s -w" -o dist/workbuddy-tui-windows-amd64.exe ./cmd/workbuddy-tui
```

Windows resource metadata is generated separately:

```bash
cd cmd/workbuddy-tui && go run github.com/tc-hib/go-winres@v0.3.3 make
```

## Test

```bash
go vet ./...
go test ./...
```

Tests must not depend on the network, on a logged-in account, or on a real TTY.
Use `WORKBUDDY_ACP_MOCK=1` for anything that would otherwise hit the API.

## Code style

- `gofmt` is mandatory; `golangci-lint run` (config in `.golangci.yml`) should be
  clean for new code.
- Keep `internal/tui/app.go` a coordinator. Rendering goes in `render.go`, key
  handling in `keys.go`, message dispatch in `dispatch.go`.
- New user-visible behaviour needs a README entry; new config knobs need a row
  in the "运行上限配置" table and a default in `internal/agent/limits.go`.

## Pull requests

1. One logical change per PR.
2. Include tests for behaviour changes; bug fixes should come with a test that
   fails before the fix.
3. Describe the user-visible impact and any risk in the PR body.
4. Do not bump `Version` in code — releases are tagged and the version is
   injected via `-ldflags`.

## Commit messages

Conventional commits (`feat:`, `fix:`, `docs:`, `refactor:`, `chore:`), imperative
mood, short subject line, details in the body.
