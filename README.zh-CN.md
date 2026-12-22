# GoTTY - Web 终端,端到端驱动

[English](README.md) | **简体中文**

GoTTY 是一个命令行工具,把你的 CLI 工具跑在**浏览器托管的终端**里:会话
通过 REST API 创建、经 WebSocket 附着,在页面里以页签管理;`gotty capture`
则把同一条 PTY 管线变成**端到端测试命令**——无头执行任意命令,取走渲染
结果(纯文本、带样式的 JSON 单元格或 HTML),Playwright 风格。

![Screenshot](screenshot.gif)

# 特性

- **多会话** — 通过 REST API 创建/附着/分离/销毁终端会话。
- **端口映射** — 在同一监听地址的另一个端口上暴露本机服务(例如 22 端口的 sshd),由顶部栏独立抽屉维护;纯 L4 转发,不是 SSH 实现。
- **终端捕获** — `gotty capture` 执行任意命令并返回渲染结果(text / styled JSON cells / HTML);无需浏览器、无需运行中的服务。
- **断线重连** — 客户端断开后进程继续运行;刷新页面(同 id)即恢复同一会话。
- **粘贴图片** — 浏览器剪贴板里的截图会上传为服务端临时文件,并把绝对路径作为一次 paste 注入当前会话;opencode 等接受“粘贴图片路径”的 TUI 可直接附加图片。
- **现代化前端** — Vite + Vue 3 + xterm.js WebGL 渲染,界面语言跟随浏览器(中文/English)并可手动切换。

# 安装

一键安装(Linux/macOS 以及 Windows 的 Git Bash,amd64/arm64,不需要 sudo;
安装到 `~/.local/bin`,并幂等地把该目录加入 `~/.bashrc`):

```sh
curl -fsSL https://raw.githubusercontent.com/gausszhou/gotty/master/scripts/install.sh | sh
```

可选参数:`--version v0.0.2`、`--prefix ~/.local`、`--repo owner/gotty`;
通过管道交给 `sh` 时写在 `sh -s --` 之后(或直接执行 `sh install.sh`):
`... | sh -s -- --version v0.0.2 --prefix ~/.local --repo owner/gotty`。

脚本自动解析最新版本,下载对应平台的压缩包(`.tar.gz`,Windows/Git Bash
为 `.zip`),按 `sha256sums.txt` 校验后解压安装到 `~/.local/bin`;随后仅当
`~/.bashrc` 中还没有该 PATH 条目时才追加写入(重复执行安装不会产生重复
条目)。安装完成后执行 `source ~/.bashrc`(或新开一个终端)即可生效。

原生 Windows(cmd/PowerShell)——运行 PowerShell 安装脚本(PowerShell
5.1+ / 7,无需管理员):

```powershell
powershell -ExecutionPolicy Bypass -File scripts/install.ps1
```

可选参数:`-Version v0.0.2`、`-Prefix $HOME\.local`、`-Repo owner/gotty`。

或直接远程执行:

```powershell
powershell -ExecutionPolicy Bypass -Command "irm https://raw.githubusercontent.com/gausszhou/gotty/master/scripts/install.ps1 | iex"
```

流程与 install.sh 对齐:解析发布 → 下载 `gotty-windows-{arch}.zip`(没有
压缩包时回退原始 `.exe`)→ sha256 校验 → 安装到 `%USERPROFILE%\.local\bin`,
并幂等地把该目录加入 **User PATH**(原生 Windows 对 `~/.bashrc` 修改的
等价物,cmd / PowerShell / Git Bash 全部继承生效)。完成后新开一个终端
即可使用。

升级到最新版(下载 → 校验 `sha256sums.txt` → 原子替换当前二进制;替换后
需重启服务生效):

```sh
gotty self update
```

可选参数:`--yes`、`--dry-run`、`--check`。

需要自定义构建或跑未发布代码时再从源码构建(需要 Go 1.26+、Node.js 18+
与 pnpm):

```sh
make install   # 前端依赖
make build     # 前端 + 内嵌静态资源 + ./build/gotty
make release   # 5 平台矩阵(原始二进制 + tar.gz/zip 压缩包)+ sha256sums.txt 到 ./build/
```

Windows 上有一条命令跑完整条本地链路:自动定位 Go 工具链(PATH → 标准安装
目录 → 各盘符)、仅当前端源码比内嵌产物新才重建前端、构建、安装到
`%USERPROFILE%\.local\bin`(与 `install.ps1`、`gotty self update` 同一位置)
并自检。不需要 `make`、Git Bash,也不要求 `go` 在 PATH 里;服务正在运行时也能
安装(先把被锁住的旧二进制改名让位):

```powershell
powershell -ExecutionPolicy Bypass -File scripts/build-install.ps1
```

可选参数:`-Serve`(装完直接起服务并打开浏览器)、`-RebuildFrontend`、
`-SkipFrontend`、`-Prefix <dir>`、`-GoExe <path>`、`-NoPathConfig`。

发布资产命名为 `gotty-{os}-{arch}[.exe]`,覆盖
`linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64`;每个二进制
额外附一个压缩包(`gotty-{os}-{arch}.tar.gz`,Windows 为 `.zip`),针对
GitHub 慢网络缩小下载体积——`install.sh` 下载压缩包并在本地解压,老版本
发布没有压缩包时自动回退下载原始二进制。全部资产配套 `sha256sums.txt`;
`gotty version --json` 输出
name/version/commit/go_version/os/arch 便于排查。版本号由 git tag 经
`git describe --tags` 派生(单一来源)。

# 使用

## `gotty serve` — Web 终端

```sh
gotty serve top
```

打开 `http://localhost:9049`,点击「创建终端会话」卡片(或页签栏 **＋**
按钮)即可创建运行该命令的会话并附着。不带命令启动时,默认会话命令为
登录 shell(`$SHELL`)。

`--address` 还接受三个关键字:`localhost`(IPv4 回环)、`lan`(本机非回环
主地址,启动时解析)、`all`(所有网卡)。端口映射使用解析后的同一地址:
`--address lan` 时页面与映射都落在局域网 IP 上。

会话 id 由**客户端生成**(16 位 base36)并保存在设备本地的清单
(`localStorage`)里;服务端只按 id 保存记录,**不提供全局会话列表**。
刷新页面**不会自动创建会话**——只重开最近的存活会话,否则停在创建
卡片。用已知 id 创建是幂等的,有记录的 id 会**复活**(记录的命令,
`run_count+1`);同 id 重新附着会抢占旧客户端(WS 1013)。
顶部页签栏支持**拖拽排序**(顺序按设备持久化在 `localStorage`),
新会话自动追加在末尾。

**端口映射**(顶部栏图标 → 右侧抽屉)在服务的监听地址上多开一个端口,转发到同一
地址上的端口——例如 `2222 → 22`,于是 `ssh 用户名@主机 -p 2222` 直达
本机 sshd。它只是 TCP 转发:SSH 认证与主机密钥仍由 sshd 负责。保存后
立即生效并持久化到 `~/.gotty/forwards.json`;删除一行会断开该端口上的
连接。

## `gotty capture` — 端到端终端测试

```sh
gotty capture --format text -- ls -la
gotty capture --format json -- chafa --format symbols logo.png
gotty capture --format html --out screen.html -- 'printf "\033[31mRED\033[0m"'
```

在固定尺寸的 PTY(`--cols/--rows`,默认 120×30)中执行命令,并在以下时机
快照屏幕:进程退出、输出静默超过 `--wait-ms`(默认 500ms)、流中出现
`--marker`、或 `--timeout`(默认 30s;超时返回当前画面并标
`timed_out`)。文本由内置 VT 仿真器渲染:SGR 颜色(16/256/24-bit)、
光标/滚动/擦除、备用屏、CJK 宽字符。命令前加 `--`,shell 语法用
`sh -c "..."`。

三个引擎:

```sh
# browser:真实 headless Chrome 渲染,像素级保真(真实字体/CJK/emoji/sixel)
gotty capture --engine browser --format png --out shot.png -- htop
# gif:录动画(htop 刷新、进度条、spinner、构建输出)
gotty capture --engine browser --format gif --out anim.gif -- \
    sh -c 'for i in 1 2 3 4 5; do printf "\rprogress %d/5" $i; sleep 0.2; done'
# attached:让已附着的浏览器合成截图,零 Chromium(需有人正看着该会话)
gotty capture --engine attached --session-id "$ID" --out live.png
```

GIF 调参:`--gif-fps`(默认 10,受截图速度限制实际约 2–5)、
`--gif-duration`(录制时长上限,0 = 直到停止条件)、`--gif-max-frames`
(默认 200,防体积爆炸)、`--gif-optimize`(默认开,丢弃与上一帧相同的帧)。
画面完全静止时直接报错并提示改用 `--format png`。kitty 图形协议只有 native
引擎支持。详见 [docs/design/capture-design.md](docs/design/capture-design.md)。

## `gotty run` — 给 agent 与测试建会话

```sh
ID=$(gotty run --width 120 --height 40 -- ./my-tui)
gotty list                              # 本设备经 CLI 创建的会话(不需要 --session)
gotty screen --session "$ID"
gotty press q --session "$ID"
```

stdout 只有会话 id(命令替换直接可用);`--json` 改为完整会话记录。
它就是 `POST /api/sessions` 的薄封装,支持会话级
`--env/--cwd/--term/--scrollback` 与幂等 `--id`,是其余 agent 命令的起点。
`gotty list` 是唯一不需要 id 的 agent 命令:它按设备 id(`~/.gotty/client-id`,
`GOTTY_CLIENT_ID` 可覆盖)只列出本设备经 CLI 创建的会话,Web UI 或别的设备
创建的会话不会出现。

要测 TUI?安装 `gotty-tui-test` skill——一份可执行的 shell/jq 骨架
(隔离服务走 `--port 0`、`wait` + 断言、失败取证、清理),agent 可以照着做:

```sh
gotty skill --install ~/.agents/skills/gotty-tui-test   # 或 ~/.claude/skills/…
```

# 选项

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

# 配置与安全

默认读取 `~/.gotty/config.json`(存在时;用 `--config` 覆盖;优先级:
命令行 > 配置文件 > `GOTTY_*` 环境变量)。未知键将被忽略。

> `--permit-write` 默认为 **true**:默认任何能打开页面的人都可以向你的
> 会话键入内容。只读部署请 `--permit-write=false`,并用 TLS(`-t`)和/或
> 反向代理保护端口。未启用 TLS 时流量不加密。
>
> 端口映射会在监听地址上多开端口:Web 页面能到达的地方,映射就能到达;
> 转发层自身没有认证,目标地址与监听地址相同(通配回退回环)。sshd 看到的
> 连接都来自 gotty 进程(即监听地址;回环部署才是 `127.0.0.1`),因此基于
> 源 IP 的日志与 fail2ban 会失真;新版 OpenSSH 的 `PerSourcePenalties`
> 需要把该地址加入豁免(或关闭),否则一个客户端的失败登录可能连累所有人。

# 部署

`build/gotty` 是自包含的单二进制:前端通过 `go:embed` 内嵌,交付物只有
可执行文件本身(不需要 Node、不需要静态资源目录)。

## 用 systemd(用户级)服务运行

崩溃自愈 + 开机自启,免 root。把下面这个 unit 存到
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
Environment=HOME=/home/you   # 上面路径里的 ~ 由 GoTTY 自己展开

[Install]
WantedBy=default.target
```

```sh
systemctl --user daemon-reload
systemctl --user enable --now gotty.service   # 立即启动 + 开机自启
loginctl enable-linger $USER                  # 注销后继续运行
```

日常管理:`systemctl --user start gotty` 启动、`systemctl --user status
gotty` 查看状态、`journalctl --user -u gotty.service -f` 跟踪日志、
升级二进制后 `systemctl --user restart gotty`。

> 会话状态在进程内存里。服务重启后页面会把失效清单条目移出并停在创建
> 卡片;有记录的会话(id、命令)仍可通过再次创建同 id 复活
> (`run_count+1`)。

把 GoTTY 绑到 `127.0.0.1` 意味着只有本机进程能访问——对外访问请在前面
加反向代理。不想要守护的临时做法是内置的 `gotty serve --background`:它脱离
终端、把 stdout/stderr 写进 `--log-file`,并打印 pid 方便之后停止;
`nohup ./build/gotty serve ... >/dev/null 2>&1 &` 的老办法仍然可用。

## 反向代理 + TLS(nginx)

GoTTY 会升级为 WebSocket(`WS /ws?session_id=...`),代理必须转发
`Upgrade`/`Connection` 头。站点配置示例:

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
        proxy_read_timeout 86400;            # 长连接 WebSocket
    }
}
```

```sh
sudo certbot --nginx -d tty.example.com     # 签发 + 自动续期 TLS
```

不想用代理也可以让 GoTTY 自己终结 TLS:`gotty serve -t`(默认证书
`~/.gotty.crt` / `~/.gotty.key`,可用 `--tls-crt` / `--tls-key` 覆盖)。

## 加固清单

- 只读暴露用 `--permit-write=false`(默认是 **true** —— 能打开页面的人
  就能往你的会话里键入)。
- 默认绑 `127.0.0.1`（仅本机可访问）；除非 TLS 由 GoTTY 自己终结，不要改成
  `0.0.0.0`，绝不要把未加密且可写的实例暴露出去。
- `--ws-origin '^https://tty\.example\.com$'` 拒绝其他来源的跨站
  WebSocket 连接；同一个正则也是 REST 来源白名单(见下一条)。
- REST 写接口做来源绑定:浏览器请求必须同源(`Origin` / `Sec-Fetch-Site`),
  body 必须声明 `application/json`,否则 403/415。页面带
  `X-Frame-Options: SAMEORIGIN` 与 `frame-ancestors 'self'`,`/api/` 响应
  `no-store`。确需在其他来源内嵌页面时,把该来源写进 `--ws-origin`。
- 给 `serve` 一个固定命令来限制会话可运行的命令(如
  `gotty serve tmux new -A -s gotty`),见[多客户端共用一个终端](#多客户端共用一个终端)。
- 所有部署都上 TLS:走代理(上文)或 `-t`。完整选项参考见
  [指南](apps/docs/guide/usage.md)。

# 多客户端共用一个终端

一个会话 = 一个附着客户端;同 **id** 再附着会抢占旧连接,不同 id 互不
抢占。想多人**同时**观看同一终端,用终端复用器:

```sh
gotty tmux new -A -s gotty top     # 观看者看到同一画面(默认可键入)
```

## 只读分享

每个会话还有一个观看链接:顶栏的分享按钮会复制 `#/watch/<会话 id>`。观看页
订阅只读观看通道(`/ws?…&mode=viewer`),收到的是与驱动者相同的原始 PTY 字节
——颜色、光标、图形都在——所以观众不能输入,也不能改变 PTY 尺寸;看到的内容
就是终端画面本身(含正常的输入回显)。可以多人同时观看,离开也不会结束会话。
与 `--mirror` 无关(mirror 是另一条给 agent 的纯文本通道)。

链接就是能力凭证:拿到链接的人能读到实时画面(可能含密钥),请只发给信任的人。

# REST API

```
POST   /api/sessions               create a session (empty command uses the default command)
GET    /api/sessions               本设备的会话列表(需 X-Gotty-Client: <设备 id>)
POST   /api/sessions/status        query liveness of client manifest ids {"ids": [...]}
GET    /api/sessions/:id           session detail
PUT    /api/sessions/:id/title     rename a session (persisted in the record)
PUT    /api/sessions/:id/lock      锁定会话豁免空闲淘汰 {"locked": true|false}(持久化)
DELETE /api/sessions/:id           destroy a session
POST   /api/sessions/:id/resize    resize the terminal {width, height}
POST   /api/sessions/:id/signal    send a signal {signal: "SIGINT" | "SIGHUP" | "SIGTERM" | "SIGKILL" | "SIGQUIT"}
GET    /api/sessions/:id/screen    read the rendered screen: ?format=text (default) | json | png
POST   /api/sessions/:id/wait      block until the screen matches: {"regex": "...", "timeout_ms": 30000, "quiet_ms": 0}
POST   /api/sessions/:id/keys      inject input bytes into the PTY: {"input": "ls -la\r", "encoding": "text" | "base64"}
POST   /api/sessions/:id/paste-image 上传图片并粘贴服务端路径(1–32 张、总计 20 MiB)
GET    /api/title                  deployment page title (browser tab; "" = unset)
PUT    /api/title                  set the page title {"title": "..."}
GET    /api/forwards               port mappings with status (active/error/connections)
PUT    /api/forwards               replace the mapping list {"forwards": [{"listen_port": 2222, "target_port": 22}]}
```

`POST /api/sessions` 接受可选的客户端 id(16 位 base36):存活的 id 返回
现有会话(`200` 幂等),有记录的 id **复活**(记录的 command/args,
`run_count+1`),未知/新 id(或不带)则新建会话。它还接受
`inherit_cwd_from`(另一个存活会话 id),让新会话从该会话的实时工作目录
启动;显式 `cwd` 优先,源会话不可解析时回退默认目录
(见 `docs/feat/0017-session-cwd-inherit.md`)。没有「全部会话」列表——
清单在客户端;`GET /api/sessions` 是按设备作用域的列表:必须带
`X-Gotty-Client: <16 位 base36>`,只返回该设备创建且存活的会话
(`gotty list` 会带上 CLI 的设备 id)。

### Agent 驱动

`screen` / `wait` / `keys` 让 AI agent(或任意脚本)无头驱动运行中的会话,
对标 `tu`:读屏、等待正则/输出静默、注入输入,全程不需要浏览器。它们由
**会话屏幕镜像**支撑——PTY 输出 tee 进一个 VT 仿真器(默认开启;`--mirror=false`
关闭后 `screen`/`wait` 返回 `503`)。无浏览器客户端附着时镜像还会应答终端
查询(DA/DSR/DECRQM),因此 vim 等全屏程序无头启动不会挂起:

```sh
curl -X POST localhost:9049/api/sessions -d '{"command": "vim", "args": ["-u", "NONE"]}'
curl -X POST localhost:9049/api/sessions/<id>/keys -d '{"input": ":q!\r"}'
curl -X POST localhost:9049/api/sessions/<id>/wait -d '{"regex": "VIM", "timeout_ms": 5000}'
curl "localhost:9049/api/sessions/<id>/screen?format=text"
```

`keys` 遵循 `--permit-write`:只读部署下注入输入返回 `403`。

# 开发

```sh
make install   # pnpm install for the pnpm workspace
make build     # frontend (Vite) -> static (go:embed) -> ./build/gotty
make all       # frontend + static + release matrix (linux/darwin amd64+arm64, windows/amd64)
make docs      # VitePress documentation site (apps/docs)
make test      # go vet + gofmt + go test
```

代码分层:`internal/api`(HTTP/WebSocket)→ `internal/session`(生命周期)
→ `internal/terminal`(PTY + 二进制协议);capture 引擎在
`internal/capture`。详见 [docs/design/feat-architecture.md](docs/design/feat-architecture.md)
与[中文使用指南](apps/docs/guide/usage.md)。

# License

The MIT License (MIT)