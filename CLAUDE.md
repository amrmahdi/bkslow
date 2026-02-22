# CLAUDE.md

## Project

bkslow is a CLI tool that renders waterfall timeline charts for Buildkite builds. It has two modes: waterfall (build-level job timings) and log analysis (per-job breakdown into tests/steps/commands).

## Layout

```
cmd/bkslow/main.go       — CLI entry point (cobra), flag definitions, token resolution
internal/buildkite/        — Buildkite API client, URL parsing, timeline model
internal/logparse/         — Log analysis (pytest, docker build, shell commands, group sections)
internal/render/           — Terminal rendering (waterfall charts, log charts, ANSI colors)
internal/tui/              — Interactive TUI (bubbletea v2): waterfall → job detail → log view
                              Supports fuzzy filtering (/), page navigation, viewport search with highlights
```

`internal/` packages are not importable externally. `render` imports `buildkite` and `logparse`; `tui` imports `buildkite`, `logparse`, and `render`. No circular dependencies.

## Build & Test

```bash
go build ./cmd/bkslow     # compile
go test ./...               # run all tests
make build                  # same as go build, outputs ./bkslow
make docker                 # docker build -t bkslow .
```

Tests live in `internal/buildkite/parse_test.go` and `internal/logparse/logparse_test.go`. No tests require network access or API tokens.

## Key Conventions

- **Flags**: Use `--long-form` with cobra. Shorthands (`-t`, `-s`, `-w`, `-j`, `-r`) for frequently used flags only. Flag help is grouped by category in a custom help function.
- **Error handling**: `RunE` returns errors; `main()` prints and exits. No `os.Exit` outside of `main()`.
- **Dependencies**: Keep minimal. Direct deps: `go-buildkite/v4` (API client), `cobra` (CLI), `x/term` (terminal width), `yaml.v3` (config parsing), `testify` (tests only), `bubbletea/v2` + `bubbles/v2` + `lipgloss/v2` (TUI), `sahilm/fuzzy` (fuzzy filtering in TUI lists).
- **Exported vs unexported**: Only export what other packages need. Render helpers (`renderAxis`, `renderBar`, etc.) stay unexported. Types and functions crossing package boundaries are exported (`StateColor`, `FormatDuration`, `GetTermWidth`).
- **Log parsing**: Strategies are tried in order — pytest → docker → shell commands → group sections. Each returns nil if it doesn't match, triggering the next fallback. Minimum 2 entries required for docker/shell parsers to activate.

## Docker

Distroless image (`gcr.io/distroless/static-debian12:nonroot`). Static binary, no CGO. Runs as nonroot user — config mount path is `/home/nonroot/.config/bk.yaml`.
