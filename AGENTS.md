# AGENTS.md

Guidance for AI agents working in this repository (and for agents driving a
running GoTTY server through the CLI).

## What this repo is

GoTTY shares a terminal over HTTP/WebSocket. A `gotty serve` process owns
sessions; each session is a PTY plus an in-process VT emulator ("screen
mirror") that renders the screen without a browser. The mirror is what makes
the agent API possible: read the screen, wait for it to change, write input.

## Driving a running server

```
gotty serve --permit-write          # start it (default :9049)
gotty usage                         # <1000-token cheat sheet — read this first
```

Quick loop:

```sh
ID=$(gotty run --width 120 --height 40 -- top)  # create, remember the id
gotty list                                      # this device's CLI sessions (no --session)
gotty screen --session "$ID"                    # read
gotty press Escape : w q Enter --session "$ID"  # named keys
gotty wait --regex 'Total: [0-9]+' --session "$ID"
gotty mouse click --on-text OK --session "$ID"  # click by label, not coords
gotty paste "$(cat patch.diff)" --session "$ID" # ONE paste
gotty monitor --fps 10 --session "$ID"          # read-only live diff stream
```

Rules of thumb:

- **Multi-line text: `paste`, never `type`.** A newline in typed text makes a
  shell execute each line.
- **Target the mouse by label** (`--on-text` / `--on-regex`) instead of
  coordinates — it survives layout changes.
- **`--session` is required** for every command except `gotty list`. The
  server keeps no all-sessions list (the client's localStorage manifest is the
  source of truth), so there is no way to discover other sessions; `gotty list`
  only shows the alive sessions this device created through the CLI
  (`~/.gotty/client-id`, `GOTTY_CLIENT_ID` overrides it; ADR 0003). Create a
  session with `gotty run`, which prints the id and nothing else.
- **Machine-readable output**: stdout that is not a TTY (or `--json`) emits
  one line of JSON per result. Pipe into `jq`.
- `wait` times out (5s by default) rather than hanging; the exit code is still
  0, so gate on `--format json | jq -e '.matched'` (or `.quiet`).
- **Testing a TUI**: the `gotty-tui-test` skill (`skills/gotty-tui-test/SKILL.md`,
  install with `gotty skill --install <dir>`) carries the harness; its template
  is executed by `scripts/e2e/skill-smoke.sh` in CI.

## Working on the code

```sh
go build ./...        # must pass
go test ./...         # must pass
gofmt -l -w internal cmd
make                  # build the frontend + the binary
```

Layout:

| Path | Role |
|---|---|
| `cmd/` | CLI (`serve`, `run`, `capture`, agent subcommands, `usage`, `skill`) |
| `skills/` | embedded agent skill(s) — `gotty-tui-test` |
| `internal/terminal/` | PTY process + wire protocol frames |
| `internal/session/` | sessions, attach/preempt, ring replay, mirror plumbing |
| `internal/capture/` | VT emulator wrapper, rendering (text/HTML/PNG), mouse, locate |
| `internal/keys/` | key name → bytes |
| `internal/forward/` | deployment-level TCP port mappings (`--address` port → same-host port; dedicated top-bar drawer, plain L4) |
| `internal/api/` | HTTP + WebSocket server, REST handlers |
| `docs/feat/` | feature specs (0001–0017) with implementation status |
| `docs/design/` | design notes |

Conventions worth knowing:

- **`internal/session` must not import `internal/capture`.** The capture
  browser engine depends on session, so a session → capture edge would be an
  import cycle. Mirror capabilities are declared as optional interfaces in
  `internal/session/agent.go` and adapted in `internal/api/mirror.go`.
- Extra mirror capabilities (mouse, scrollback) are discovered by **interface
  probing**, not by concrete types — a mirror without them simply answers 503.
- Feature work lands with its spec: update the status block in the
  `docs/feat/*.md` file you are implementing.
- Comments explain *why*; they are written in English, and Chinese comments
  exist in older files — match the surrounding file.

## Commit conventions

Commits follow [Conventional Commits](https://www.conventionalcommits.org/):
`type(scope): description`, with the **description written in Chinese by
default** (no trailing period; keep identifiers/flag names as-is).

- **Types**: `feat`, `fix`, `docs`, `refactor`, `test`, `chore`, `perf`, `ci`,
  `build`.
- **Scope**: lowercase module name(s) from the layout above or area of the
  change, comma-separated when a commit spans several
  (`feat(web,api): ...`); omit for repo-wide docs/chores.
- **Examples**:
  - `feat(session): 会话锁定与新建页签继承当前目录`
  - `fix(web,api): 分享观看页主题跟随源页面`
  - `docs(skill): skill 钉住的 release 版本随 v1.1.0 更新`
- **Body / footer**: optional; explain *why* and reference issues/PRs
  (`Closes #12`). Mark breaking changes with `!` after the type/scope and a
  `BREAKING CHANGE:` footer.
