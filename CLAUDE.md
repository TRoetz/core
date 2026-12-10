# CLAUDE.md

Build and verification guide for agents working in this repo (Go server +
Svelte frontend + `ws` CLI). Human-facing details live in `BUILD.md` and
`CONTRIBUTING.md`.

## Toolchain pins (enforced, not advisory)

- **Go**: the `go` directive in `go.mod` (currently `1.27.3`). Newer patches
  build fine (`GOTOOLCHAIN=auto`); only `make ci-tools-check` demands the
  exact version.
- **Node/npm**: exact versions in `frontend/package.json` → `engines`
  (mirrored by `.nvmrc`). `frontend/.npmrc` sets `engine-strict=true`,
  `min-release-age=14`, and `ignore-scripts=true` — a mismatched Node or npm
  hard-fails `npm ci` with `EBADENGINE`. Use `mise use` / `nvm use` (both
  read `.nvmrc`) or a portable Node; do not weaken `.npmrc`.
- **Windows**: no GNU Make unless installed
  (`winget install ezwinports.make` → GNU Make 4.4.1; skip `GnuWin32.Make`,
  it is 3.81 from 2006). Make recipes are POSIX shell, so `make` must run
  where `sh`, `rm`, and `awk` resolve — e.g. from Git Bash, or with
  `C:\Program Files\Git\usr\bin` on PATH.

## Build

### Linux / macOS

```sh
make all        # clean + frontend + ./windshift
make frontend   # frontend only
make build      # server only — REQUIRES frontend/dist to exist
```

### Windows

Zero-install path (auto-provisions the pinned Node if the system one does not
match, caches it under `%LOCALAPPDATA%\node-toolchain`):

```powershell
pwsh -File build.ps1                # frontend + windshift.exe + cmd\ws\ws.exe
pwsh -File build.ps1 -SkipFrontend  # Go binaries only
pwsh -File build.ps1 -Release       # -ldflags "-s -w", like `make build`
```

If execution policy blocks it: `powershell -ExecutionPolicy Bypass -File build.ps1`.

With GNU Make installed, `make all` works from Git Bash once a pinned Node is
on PATH — but `build.ps1` is the only path that needs nothing installed.

### Manual (any platform)

```sh
cd frontend && npm ci && npm run build   # MUST happen before the Go build
go build -o windshift .                  # windshift.exe on Windows
go build -o ws ./cmd/ws                  # ws.exe on Windows
```

## Gotchas

- **Build order matters**: `main.go` has `//go:embed all:frontend/dist`.
  `go build` of the root package fails with a missing-embed error until the
  frontend has been built at least once. `crew/web/web.go` likewise embeds
  `crew/web/dist` (tracked `.gitkeep` keeps it non-empty).
- **Native Windows shells** (harness/agent bash, not Git Bash) have
  `;`-delimited PATHs with Windows paths; prepending PATH with `:` silently
  corrupts it. PowerShell or explicit `;` separators.
- **`cmd/windshift-triage`** compiles on all platforms (the unix-only
  `syscall.Stat_t` logic is split into `stat_unix.go` / `stat_other.go` by
  build tags) but is a Linux runner tool: POSIX chown/permission semantics,
  never run it on Windows.
- **Frontend output** lands in `frontend/dist/` (app) and `frontend/dist/embed/`
  (embeddable forms bundle). Never delete tracked files under embed dirs.
- The server binary has no `--version` flag; unknown flags print usage and
  exit 2.

## Verify

- Everything compiles: `go build ./...`
- Frontend checks: `cd frontend && npm run check` (biome + repo-specific
  asset/i18n/error guards)
- Frontend tests: `cd frontend && npm run test:run`
- Go test suites live in the private adjacent `core-tests` repo — run them
  with `../core-tests/overlay.sh .` (see Makefile comment).

## Artifacts

| Path | What |
|------|------|
| `windshift` / `windshift.exe` | server binary, frontend embedded |
| `cmd/ws/ws` / `cmd/ws/ws.exe` | CLI client |
| `frontend/dist/` | built SPA + embed bundle (consumed by the server) |