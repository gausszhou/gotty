# GoTTY - Web terminals, driven end to end

**English** | [简体中文](README.zh-CN.md)

GoTTY is a command line tool that runs your CLI tools in browser-hosted
terminals: sessions are created over a REST API, attached over WebSocket
and managed as tabs in the page. `gotty capture` turns the same PTY
pipeline into an end-to-end testing command — run anything headlessly and
take the rendered result away as text, styled JSON cells, HTML, PNG
snapshots or GIF animations, Playwright-style.

![Screenshot](screenshot.gif)

# Features

- **Multiple sessions** — create, attach, detach and destroy terminal sessions via a REST API.
- **Port forwarding** — expose a local service (e.g. sshd on 22) on another port of the same listen address, from its own top-bar drawer; a plain L4 forward, not an SSH implementation.
- **Terminal capture** — `gotty capture` runs any command and returns its rendered result as text, styled JSON cells or HTML; no browser, no running server.
- **Reconnection** — the process keeps running while the client is disconnected; a refresh (same id) resumes the same session.
- **Image paste** — screenshots from the browser clipboard are uploaded as server-side temp files and their absolute paths are pasted into the session; path-aware TUIs such as opencode attach them directly.
- **Modern frontend** — Vite + Vue 3 + xterm.js with WebGL rendering and an i18n UI (中文/English).

# Installation

One-line install (Linux/macOS and Git Bash on Windows, amd64/arm64, no sudo —
installs to `~/.local/bin` and idempotently adds it to `~/.bashrc` if
missing):

```sh
curl -fsSL https://raw.githubusercontent.com/gausszhou/gotty/master/scripts/install.sh | sh
```

Options: `--version v0.0.2`, `--prefix ~/.local`, `--repo owner/gotty`; when
piping to `sh`, pass them after `sh -s --` (or run `sh install.sh` directly):
`... | sh -s -- --version v0.0.2 --prefix ~/.local --repo owner/gotty`.

The script resolves the latest release, downloads the platform archive
(`.tar.gz`, or `.zip` on Windows/Git Bash), verifies it against
`sha256sums.txt` and extracts the binary into `~/.local/bin`. It then appends
the PATH export to `~/.bashrc` only when that exact line is not there yet
(re-running the installer is a no-op). Finish with `source ~/.bashrc` or open
a new terminal.

Native Windows (cmd/PowerShell) — run the PowerShell installer (PowerShell
5.1+ / 7, no admin required):

```powershell
powershell -ExecutionPolicy Bypass -File scripts/install.ps1
```

Options: `-Version v0.0.2`, `-Prefix $HOME\.local`, `-Repo owner/gotty`.

or fetch it directly:

```powershell
powershell -ExecutionPolicy Bypass -Command "irm https://raw.githubusercontent.com/gausszhou/gotty/master/scripts/install.ps1 | iex"
```

It follows the same flow — resolves the release, downloads
`gotty-windows-{arch}.zip` (falling back to the raw `.exe`), verifies the
sha256, installs into `%USERPROFILE%\.local\bin` — and idempotently adds that
directory to your **User PATH** (the native-Windows equivalent of the
`~/.bashrc` edit; cmd, PowerShell and Git Bash all inherit it). Open a new
terminal afterwards.

Upgrade to the latest release (downloads, verifies `sha256sums.txt` and
atomically swaps the binary in place — restart the service afterwards):

```sh
gotty self update
```

Options: `--yes`, `--dry-run`, `--check`.

Build from source (Go 1.26+, Node.js 18+, pnpm) when you need a custom
build or run pre-release code:

```sh
make install   # frontend dependencies
make build     # frontend + embedded static + ./build/gotty
make release   # 5-platform matrix (binary + tar.gz/zip archive) + sha256sums.txt into ./build/
```

On Windows one command covers the whole local loop — it locates the Go
toolchain (PATH, standard install directories, any drive), rebuilds the
frontend only when its sources are newer than the embedded bundle, builds,
installs into `%USERPROFILE%\.local\bin` (the same place `install.ps1` and
`gotty self update` use) and self-checks the result. No `make`, Git Bash or
`go` on PATH required, and it also works while a server is running (the locked
binary is renamed aside first):

```powershell
powershell -ExecutionPolicy Bypass -File scripts/build-install.ps1
```

Options: `-Serve` (start + open browser), `-RebuildFrontend`,
`-SkipFrontend`, `-Prefix <dir>`, `-GoExe <path>`, `-NoPathConfig`.

Release assets are named `gotty-{os}-{arch}[.exe]` for
`linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64`, each with
a compressed archive (`gotty-{os}-{arch}.tar.gz`, Windows: `.zip`) for slow
networks — `install.sh` downloads the archive and extracts it locally, and
falls back to the raw binary when an older release has no archive. Every
asset is covered by `sha256sums.txt`; `gotty version --json` reports
name/version/commit/go_version/os/arch for support triage. The version
string is derived from the git tag via `git describe --tags`.

# Usage

## `gotty serve` — web terminals

```sh
gotty serve top
```

Open `http://localhost:9049` and click the create card (or **＋** in the tab
bar) to create a session running the command and attach to it. Without a
command, the default session command is the login shell (`$SHELL`).

`--address` also accepts three keywords: `localhost` (IPv4 loopback),
`lan` (this host's primary non-loopback address, resolved at startup) and
`all` (every interface). Port forwarding uses the same resolved address, so
`--address lan` exposes both the page and its mappings on the LAN IP.

Session ids are generated **by the client** (16 base36 chars) and kept in a
per-device list in `localStorage`; the server stores records by id only and
never exposes a global list. Reloading the page never creates a session —
it reopens the most recent alive one, or shows the create card. Creating
with a known id is idempotent / **resurrects** the recorded command
(`run_count+1`); re-attaching the same id preempts the old client
(WS 1013). Tabs in the top bar can be **dragged to reorder** (order is
persisted per device in `localStorage`); new sessions append at the end.

**Port forwarding** (the top-bar icon) maps an extra port on the server's
listen address to the same address's port — for example `2222 → 22`, so
`ssh user@host -p 2222` reaches the machine's own sshd. It is plain TCP
forwarding: SSH authentication and host keys stay in sshd. Saving applies
immediately and persists to `~/.gotty/forwards.json`; deleting a row drops
the connections on that port.

## `gotty capture` — end-to-end terminal testing

The Playwright-of-terminals command: run a command, wait for the render to
settle, take the rendered result away. Three engines:

### Browser engine (recommended for pixels) — `--engine browser`

Drives a headless Chrome/Chromium against the real gotty render page and
screenshots the terminal — **what the user sees is exactly what you get**:
real fonts, CJK, emoji, and graphics-protocol images (sixel, iTerm2
inline). Needs a Chrome/Chromium (searched on PATH; `--browser-path`
points at an existing binary). `--format png` captures a still frame;
`--format gif` records an animation (htop refresh, progress bars,
spinners, build output).

```sh
gotty capture --engine browser --format png --out shot.png -- htop
gotty capture --engine browser --format png -- sh -c 'ls -la | head -20'
gotty capture --engine browser --format gif --out anim.gif -- \
    sh -c 'for i in 1 2 3 4 5; do printf "\rprogress %d/5" $i; sleep 0.2; done'
```

GIF tuning: `--gif-fps` (default 10; capped by screenshot speed, ~2–5 in
practice), `--gif-duration` (recording cap in time, 0 = until the stop
condition), `--gif-max-frames` (default 200, protects output size) and
`--gif-optimize` (default on, drops frames identical to the previous one).
A static result is an error that tells you to use `--format png`.

### Attached engine (a browser is already watching) — `--engine attached`

Asks the browser that is **already attached** to a running session to
composite its terminal view (WebGL canvas + image overlay) and send the PNG
back. No Chromium, no extra client, and the session's attachment is left
alone — so it captures exactly what a human currently sees, including state
you cannot reproduce from a command. Needs someone attached; otherwise the
endpoint answers `409`.

```sh
ID=$(gotty run -- top)   # or open the session in the web UI
gotty capture --engine attached --session-id "$ID" --out shot.png
# press keys first, then capture (reproducible "open the menu, then shoot")
gotty capture --engine attached --session-id "$ID" --keys Escape,Enter
```

### Native engine (fallback, no browser) — default

Runs the PTY and a built-in VT emulator in-process: no browser, no
Chromium, works on bare servers and in CI. Renders text / styled JSON
cells / HTML / a PNG bitmap. The **kitty graphics protocol is supported
here only**; in PNG output CJK/emoji glyphs render as placeholder boxes
(pixel-perfect text needs the browser engine). It does **not** render
`--format gif` — record animations with the browser engine.

```sh
gotty capture --format text -- ls -la
gotty capture --format json -- chafa --format symbols logo.png
gotty capture --format png -- sh -c 'printf "\033[41mRED\033[0m"'
```

### Common options

Both engines snapshot the screen in a fixed-size terminal
(`--cols`/`--rows`, default 120×30) when the process exits, after output
has been silent for `--wait-ms` (default 500 ms), when `--marker` appears
in the stream, or on `--timeout` (default 30 s; the screen is returned
with `timed_out` set). Use `--` before the command and `sh -c "..."` for
shell syntax. Full design: [docs/design/capture-design.md](docs/design/capture-design.md).

## `gotty run` — create a session for agents and tests

```sh
ID=$(gotty run --width 120 --height 40 -- ./my-tui)
gotty list                              # the sessions this device created (no --session)
gotty screen --session "$ID"
gotty press q --session "$ID"
```

Prints the session id and nothing else, so command substitution works;
`--json` prints the full session record instead. It mirrors
`POST /api/sessions` (per-session `--env/--cwd/--term/--scrollback`,
idempotent `--id`) and is the starting point for every other agent command.
`gotty list` is the exception: it needs no id and shows the sessions this
device created through the CLI (device-scoped by `~/.gotty/client-id`,
`GOTTY_CLIENT_ID` overrides it; sessions created in the web UI or by another
device are not listed).

Testing a TUI? Install the `gotty-tui-test` skill — a runnable shell/jq
harness (isolated server on `--port 0`, `wait` + assertions, failure
evidence, cleanup) that an agent follows end to end:

```sh
gotty skill --install ~/.agents/skills/gotty-tui-test   # or ~/.claude/skills/…
```

# Options

```
-a, --address string        Listen address: IP/hostname, or localhost / lan / all (default: "127.0.0.1") [$GOTTY_ADDRESS]
-p, --port string           Port number to listen (default: "9049") [$GOTTY_PORT]
-w, --permit-write          Permit clients to write to the TTY (default: true — BE CAREFUL) [$GOTTY_PERMIT_WRITE]
    --title-format string   Title format of browser window (default: "GoTTY - {{ .command }}@{{ .hostname }}") [$GOTTY_TITLE_FORMAT]
    --reconnect             Enable reconnection [$GOTTY_RECONNECT]
    --reconnect-time int    Time to reconnect (default: 10) [$GOTTY_RECONNECT_TIME]
    --background            Run detached in the background; logs go to --log-file
    --max-session int       Maximum number of concurrent sessions (default: 0 = unlimited) [$GOTTY_MAX_SESSION]
    --mirror                Keep a screen mirror per session for the agent API (screen/wait; default: true) [$GOTTY_MIRROR]
    --answer-queries        Answer terminal queries when no browser client is attached (default: true) [$GOTTY_ANSWER_QUERIES]
    --scrollback int        Scrollback lines kept per session mirror (default: 1000, 0 disables) [$GOTTY_SCROLLBACK]
    --env stringArray       Extra environment variable K=V for sessions (repeatable; session-level env overrides it) [$GOTTY_ENV]
    --font string           TTF/OTF font file for native PNG rasterization (single font; .ttc collections unsupported; empty = embedded Go Mono) [$GOTTY_FONT]
    --font-size int         Font size in points for native PNG rasterization (0 = derive from cell height) [$GOTTY_FONT_SIZE]
    --timeout int           Idle timeout seconds for destroying unattached sessions (default: 900, 0 = disabled) [$GOTTY_TIMEOUT]
    --session-file string   File path to persist session records (default: "~/.gotty/sessions.json", empty = disabled) [$GOTTY_SESSION_FILE]
    --title-file string     File path to persist the page title (default: "~/.gotty/title.json", empty = memory only) [$GOTTY_TITLE_FILE]
    --forwards-file string  File path to persist port forwards (default: "~/.gotty/forwards.json", empty = memory only) [$GOTTY_FORWARDS_FILE]
    --width int             Static width of the screen, 0(default) means dynamically resize [$GOTTY_WIDTH]
    --height int            Static height of the screen, 0(default) means dynamically resize [$GOTTY_HEIGHT]
    --ws-compress           Enable WebSocket permessage-deflate compression for terminal traffic (default: true) [$GOTTY_WS_COMPRESS]
    --ws-origin string      A regular expression that matches origin URLs to be accepted by WebSocket [$GOTTY_WS_ORIGIN]
    --term string           TERM value used inside session PTYs (default: "xterm-256color") [$GOTTY_TERM]
-t, --tls                   Enable TLS/SSL [$GOTTY_TLS]
    --tls-crt string        TLS/SSL certificate file path (default: "~/.gotty.crt") [$GOTTY_TLS_CRT]
    --tls-key string        TLS/SSL key file path (default: "~/.gotty.key") [$GOTTY_TLS_KEY]
    --log-file string       Server log file path (default: "~/.gotty/logs/gotty.log", empty = console only) [$GOTTY_LOG_FILE]
    --log-max-size int      Rotate the server log after this many MiB (default: 10, 0 disables rotation) [$GOTTY_LOG_MAX_SIZE]
    --log-max-backups int   Number of rotated log files to keep (default: 3, oldest is dropped on rotation) [$GOTTY_LOG_MAX_BACKUPS]
    --close-signal int      Signal sent to the command process when the session is closed (default: 1 = SIGHUP) [$GOTTY_CLOSE_SIGNAL]
    --close-timeout int     Time in seconds to force kill process after the session is closed (default: 3, -1 = wait forever) [$GOTTY_CLOSE_TIMEOUT]
    --config string         Config file path (default: "~/.gotty/config.json") [$GOTTY_CONFIG]
-v, --version               print the version
```

# Configuration & Security

GoTTY loads a JSON profile from `~/.gotty/config.json` when present
(override with `--config`; flags > config file > `GOTTY_*` env vars).
Unknown keys are ignored.

> `--permit-write` defaults to **true**: by default anyone who can reach the
> page can type into your sessions. Make sessions read-only with
> `--permit-write=false`, and protect the port with TLS (`-t`) and/or a
> reverse proxy. Traffic is unencrypted unless TLS is enabled.
>
> Port forwarding opens extra ports on the listen address: a mapping is
> reachable exactly where the web page is reachable, and the forwarder has no
> authentication of its own. The target host is the same as the listen address
> (wildcards fall back to loopback). sshd sees mapped connections as coming
> from the gotty process (the listen address; `127.0.0.1` for a loopback
> bind), so source-IP logs and fail2ban lose the real client; newer OpenSSH
> `PerSourcePenalties` needs that address exempted (or disabled), otherwise one
> client's failed logins can penalize everyone.

# Deployment

`build/gotty` is a self-contained single binary: the web frontend is embedded
via `go:embed`, so the only thing you ship is the executable (plus nothing —
no Node, no assets directory).

## Run as a systemd (user) service

Restart-on-crash and boot startup without root. Save this unit as
`~/.config/systemd/user/gotty.service`:

```ini
[Unit]
Description=GoTTY web terminal server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/path/to/build/gotty serve --address 127.0.0.1 --port 9049 --log-file ~/.gotty/logs/gotty.log --session-file ~/.gotty/sessions.json
WorkingDirectory=/path/to
Restart=on-failure
RestartSec=5
Environment=HOME=/home/you   # GoTTY expands "~" in the paths above itself

[Install]
WantedBy=default.target
```

```sh
systemctl --user daemon-reload
systemctl --user enable --now gotty.service   # start now + on boot
loginctl enable-linger $USER                  # keep running after logout
```

Then: `systemctl --user start gotty` to start, `systemctl --user status
gotty` to inspect, `journalctl --user -u gotty.service -f` to follow logs,
`systemctl --user restart gotty` after upgrading the binary.

> Session state lives in process memory. After a restart the web UI drops
> stale manifest entries and shows the create card; recorded sessions (id,
> command) can still be resurrected by creating the same id again
> (`run_count+1`).

Binding GoTTY to `127.0.0.1` means only local processes can reach it — put a
reverse proxy in front for remote access. The built-in quick alternative (no
supervision) is `gotty serve --background`: it detaches from the terminal,
writes stdout/stderr to `--log-file`, and prints the pid to stop later. The
older `nohup ./build/gotty serve ... >/dev/null 2>&1 &` recipe still works.

## Reverse proxy with TLS (nginx)

GoTTY upgrades to WebSockets (`WS /ws?session_id=...`), so the proxy must
forward the `Upgrade`/`Connection` headers. Example site config:

```nginx
server {
    listen 443 ssl;
    server_name tty.example.com;

    ssl_certificate     /etc/letsencrypt/live/tty.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/tty.example.com/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:9049;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_read_timeout 86400;            # long-lived WebSocket
    }
}
```

```sh
sudo certbot --nginx -d tty.example.com     # obtain + auto-renew TLS
```

Instead of a proxy you can terminate TLS in GoTTY itself: `gotty serve -t`
(default certificates `~/.gotty.crt` / `~/.gotty.key`, override with
`--tls-crt` / `--tls-key`).

## Hardening checklist

- `--permit-write=false` for read-only exposure (the default is **true** —
  anyone who can open the page can type into your sessions).
- Keep GoTTY on `127.0.0.1` (the default) unless TLS terminates at GoTTY
  itself; binding `0.0.0.0` is an explicit opt-in and must never expose an
  unencrypted, write-enabled instance.
- `--ws-origin '^https://tty\.example\.com$'` rejects cross-site WebSocket
  connections from other origins. The same regex doubles as the allowlist for
  REST origins (see next bullet).
- REST writes are origin-bound: a browser request must be same-origin
  (`Origin` / `Sec-Fetch-Site`) and declare `Content-Type: application/json`,
  otherwise it answers 403/415. The page sends `X-Frame-Options: SAMEORIGIN`
  and `frame-ancestors 'self'`, and `/api/` responses are `no-store`. To embed
  the page from another origin, allow that origin in `--ws-origin`.
- Restrict which commands sessions may run by giving `serve` a fixed command
  (e.g. `gotty serve tmux new -A -s gotty`), see
  [Multiple Clients](#multiple-clients-one-terminal).
- TLS every deployment: either via the proxy (above) or `-t`. See also the
  [guide](apps/docs/guide/usage.md) for the full option reference.

# Multiple Clients, One Terminal

One session = one attached client; a second attach to the **same id**
preempts the first, different ids never preempt each other. For several
*simultaneous* viewers of one terminal use a multiplexer:

```sh
gotty tmux new -A -s gotty top     # viewers see the same screen (they can type by default)
```

## Read-only sharing

Every session also has a watch link: the share button in the toolbar copies
`#/watch/<session-id>`. The watch page subscribes to the read-only viewer
channel (`/ws?…&mode=viewer`), which streams the same raw PTY bytes the driver
sees — colours, cursor and images included — so viewers cannot type or change
the PTY size (even when their window is resized); they see exactly what the
terminal renders, including the normal echo of your input. Several people can
watch at once, and leaving does not end the session. This works regardless of
`--mirror` (the mirror is the separate, text-only agent view).

The link is a capability: anyone who has it can read the live screen, which may
contain secrets.

# REST API

```
POST   /api/sessions               create a session (empty command uses the default command)
GET    /api/sessions               this device's sessions (requires X-Gotty-Client: <id>)
POST   /api/sessions/status        query liveness of client manifest ids {"ids": [...]}
GET    /api/sessions/:id           session detail
PUT    /api/sessions/:id/title     rename a session (persisted in the record)
PUT    /api/sessions/:id/lock      pin a session against idle eviction {"locked": true|false} (persisted)
DELETE /api/sessions/:id           destroy a session
POST   /api/sessions/:id/resize    resize the terminal {width, height}
POST   /api/sessions/:id/signal    send a signal {signal: "SIGINT" | "SIGHUP" | "SIGTERM" | "SIGKILL" | "SIGQUIT"}
GET    /api/sessions/:id/screen    read the rendered screen: ?format=text (default) | json | png
POST   /api/sessions/:id/wait      block until the screen matches: {"regex": "...", "timeout_ms": 30000, "quiet_ms": 0}
POST   /api/sessions/:id/keys      inject input bytes into the PTY: {"input": "ls -la\r", "encoding": "text" | "base64"}
POST   /api/sessions/:id/paste-image upload images and paste their server paths (1–32 images, 20 MiB total)
GET    /api/title                  deployment page title (browser tab; "" = unset)
PUT    /api/title                  set the page title {"title": "..."}
GET    /api/forwards               port mappings with status (active/error/connections)
PUT    /api/forwards               replace the mapping list {"forwards": [{"listen_port": 2222, "target_port": 22}]}
```

`POST /api/sessions` accepts an optional client-chosen `id` (16 base36):
an alive id returns the existing session (`200`), a recorded id
**resurrects** it (recorded command/args, `run_count+1`), an unknown/new id
(or none) creates a fresh session. It also accepts `inherit_cwd_from`
(another alive session id) to start the new session in that session's live
working directory; an explicit `cwd` wins and an unresolvable source falls
back to the default directory (see `docs/feat/0017-session-cwd-inherit.md`).
There is no all-sessions list — the list lives client-side;
`GET /api/sessions` is device-scoped: it requires
`X-Gotty-Client: <16 base36>` and returns only the alive sessions created
with that device id (`gotty list` sends the CLI's id).

### Agent driving

`screen` / `wait` / `keys` let an AI agent (or any script) drive a running
session headlessly, like `tu`: read what is on screen, wait for a regex or
for the output to settle, and type input — no browser needed. They are
backed by a per-session screen mirror (a VT emulator tee'd from the PTY
output, default on; disable with `--mirror=false`, which makes `screen`/
`wait` answer `503`). The mirror also answers terminal queries (DA/DSR/
DECRQM, OSC colors) when no browser client is attached (`--answer-queries=
false` disables it), so full-screen programs like `vim` start without
hanging — semantically the same engine as `gotty capture` (an x/vt-based
emulator):

```sh
curl -X POST localhost:9049/api/sessions -d '{"command": "vim", "args": ["-u", "NONE"]}'
curl -X POST localhost:9049/api/sessions/<id>/keys -d '{"input": ":q!\r"}'
curl -X POST localhost:9049/api/sessions/<id>/wait -d '{"regex": "VIM", "timeout_ms": 5000}'
curl "localhost:9049/api/sessions/<id>/screen?format=text"
```

`keys` honors `--permit-write`: a read-only deployment rejects input with
`403`.

# Development

```sh
make install   # pnpm install for the pnpm workspace
make build     # frontend (Vite) -> static (go:embed) -> ./build/gotty
make all       # frontend + static + release matrix (linux/darwin amd64+arm64, windows/amd64)
make docs      # VitePress documentation site (apps/docs)
make test      # go vet + gofmt + go test
```

Sources are layered `internal/api` (HTTP/WebSocket) → `internal/session`
(lifecycle) → `internal/terminal` (PTY + binary protocol); the capture
engine lives in `internal/capture`. See
[docs/design/feat-architecture.md](docs/design/feat-architecture.md) and the
[guide](apps/docs/guide/usage.md).

# License

The MIT License (MIT)