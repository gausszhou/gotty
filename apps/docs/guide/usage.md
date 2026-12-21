# 安装与使用

## 获取二进制

从 [Releases 页面](https://github.com/gausszhou/gotty/releases) 下载适用于你平台的
预编译二进制（如 `gotty-linux-amd64`），赋予执行权限即可，无需安装任何运行时：

```bash
# Linux (x86_64) 示例
chmod +x gotty-linux-amd64
./gotty-linux-amd64 --version
```

或者从源码构建（需要 Go 1.26+、Node.js 18+ 与 pnpm）：

```bash
make install   # 安装前端依赖
make all       # 构建前端 + 拷贝静态资源 + 编译 gotty 二进制
```

## 启动终端

最简单的方式是直接运行一个 shell：

```bash
gotty serve /bin/bash
```

然后在浏览器中打开 `http://localhost:9049` 即可看到终端。

运行其他命令同样简单，例如 `htop`、`top`、`vim` 等：

```bash
gotty serve htop
```

不跟命令启动则回退到登录 shell（`$SHELL`，未设置时用 `/bin/sh`）
作为默认命令，页面打开即可用：

```bash
gotty serve            # 默认会话命令 = $SHELL
curl -X POST localhost:9049/api/sessions -d '{"command": "top"}'   # 显式命令优先
```

页面打开后点击「创建终端会话」卡片(或页签栏 ＋ 按钮)即创建一个
运行该命令的会话并附着到它。**刷新页面不会自动创建会话**:只重连
清单中最新的存活会话;若没有存活会话则停在空态卡片,由你手动创建。

## 常用选项

| 参数 | 说明 |
| --- | --- |
| `-p, --port` | 监听端口（默认 `9049`） |
| `-a, --address` | 监听地址（默认 `127.0.0.1`；也可用关键字 `localhost` / `lan` / `all`，见下） |
| `-w, --permit-write` | 允许浏览器向终端写输入（**默认 true**，谨慎） |
| `--background` | 后台运行（脱离终端）；日志写入 `--log-file`，父进程打印 pid 后立即返回 |
| `--reconnect` | 启用客户端断线重连（`--reconnect-time` 控制间隔, 默认 10） |
| `--max-session` | 最大并发会话数（默认 0 = 不限） |
| `--mirror` | 为每个会话保留屏幕镜像（agent 读屏；默认 true，关闭后 `screen`/`wait` 返回 503） |
| `--answer-queries` | 无浏览器客户端时由镜像应答终端查询（默认 true） |
| `--scrollback` | 每个会话镜像保留的历史行数（默认 1000，0 = 关闭；会话级可覆盖，上限 10000） |
| `--env` | 给所有会话注入环境变量 `K=V`，可重复（`GOTTY_ENV` 用逗号分隔；会话级 `env` 覆盖同名项） |
| `--font` / `--font-size` | native PNG 栅格化使用的 TTF/OTF 与字号（空 = 内嵌 Go Mono；不支持 `.ttc` 字体集合） |
| `--timeout` | 空闲会话销毁超时秒数（0 = 禁用） |
| `--session-file` | 会话记录持久化文件（默认 `~/.gotty/sessions.json`，空 = 关闭） |
| `--title-file` | 页面标题持久化文件（默认 `~/.gotty/title.json`，空 = 仅内存） |
| `--forwards-file` | 端口映射持久化文件（默认 `~/.gotty/forwards.json`，空 = 仅内存） |
| `--width, --height` | 固定终端尺寸（0 = 跟随浏览器窗口） |
| `--ws-compress` | WebSocket permessage-deflate 压缩终端流量（默认 true；Safari 不支持时自动不压缩；可用 `--ws-compress=false` 关闭以省服务端 CPU） |
| `--ws-origin` | WebSocket 来源校验正则 |
| `--title-format` | 页面标题格式，支持模板变量（见下） |
| `--term` | 会话 PTY 的 TERM 值（默认 `xterm-256color`） |
| `--close-signal` | 关闭会话时发送给进程的信号（默认 SIGHUP） |
| `--log-file` | 服务端日志落盘路径（默认 `~/.gotty/logs/gotty.log`，追加；空值仅控制台） |
| `--log-max-size` / `--log-max-backups` | 日志轮转阈值（MiB）与保留份数 |
| `--close-timeout` | 发信号后强制 kill 的等待秒数（-1 = 禁用） |

`--address` 也接受关键字：`localhost`（127.0.0.1）、`lan`（本机非回环主
地址，启动时解析）、`all`（0.0.0.0）。解析结果同时用于 HTTP 监听与端口
映射的监听/目标地址。

默认即可写（`--permit-write` 默认为 true）；只想让浏览器只看不写，
显式关闭：

```bash
gotty serve --permit-write=false /bin/bash
```

标题格式支持命令名与主机名模板变量，默认如下：

```text
GoTTY - {{ .command }}@{{ .hostname }}
```

## 配置文件

默认读取 `~/.gotty/config.json`，可用 `--config` 指定（也支持 `gotty --config <path> serve`
这种根命令写法，或 `GOTTY_CONFIG` 环境变量）。JSON 格式，等价于命令行
参数；命令行参数优先于配置文件，配置文件优先于 `GOTTY_*` 环境变量。
未知的键会被忽略，旧版本写的配置文件可以继续使用：

```json
{
    "port": "9049",
    "permit_write": false,
    "timeout": 0,
    "max_session": 0
}
```

## REST API 与 WebSocket

多会话能力通过 REST API 暴露：

```text
POST   /api/sessions               创建会话（可携带客户端 id → 幂等/复活；可选 X-Gotty-Client 标记归属）
GET    /api/sessions               本设备的会话列表（需 X-Gotty-Client: <16 位 base36>）
POST   /api/sessions/status        批量查询清单 id 的存活状态 {"ids":[...]}
GET    /api/sessions/:id           查看会话详情
PUT    /api/sessions/:id/title     设置显示名（持久化到记录）
PUT    /api/sessions/:id/lock      锁定/解锁会话豁免空闲淘汰 {"locked": true|false}（持久化）
DELETE /api/sessions/:id           销毁会话（`gotty kill`）
POST   /api/sessions/:id/resize    调整终端尺寸
POST   /api/sessions/:id/signal    发送信号（SIGINT/SIGTERM/SIGKILL/SIGHUP/SIGQUIT）
GET    /api/sessions/:id/screen    读取当前屏幕（?format=text|json|png；?part=scrollback&lines=N 读历史）
POST   /api/sessions/:id/wait      等待屏幕状态（{"regex": "...", "timeout_ms": 30000, "quiet_ms": 0}）
POST   /api/sessions/:id/keys      注入输入（{"input": "..."} | {"keys": [...]} | {"paste": "..."}）
POST   /api/sessions/:id/paste-image 上传图片并注入服务端绝对路径（一次 1–32 张、总计 20 MiB）
POST   /api/sessions/:id/mouse     鼠标事件（click/drag/scroll，支持 on_text 语义定位）
GET    /api/sessions/:id/mouse     鼠标与括号粘贴模式状态
GET    /api/title                  部署级页面标题（浏览器标签页；空 = 未设置）
PUT    /api/title                  设置页面标题 {"title": "..."}（持久化）
GET    /api/forwards               端口映射列表与状态（active/error/connections）
PUT    /api/forwards               整体替换映射 {"forwards":[{"name":"SSH","listen_port":2222,"target_port":22}]}
POST   /api/forwards/test          探测一条映射的目标端口 {"listen_port":2222}（不可达返回 ok=false，不是错误码）
```

服务端**不提供「全部会话」列表**：清单在客户端 localStorage，服务端只按
id 记录（存活幂等、有记录则复活——用记录的 command/args 重建,`run_count+1`）。
`POST /api/sessions` 另支持可选的 `inherit_cwd_from`（源会话 id）：新会话
启动在该存活会话的实时工作目录；显式 `cwd` 优先，源会话不可解析时回退默认
目录。
`GET /api/sessions` 是按**设备作用域**的列表（ADR 0003）：必须带
`X-Gotty-Client`，只返回该设备创建且存活的会话；Web UI / curl 创建的会话
没有归属，不会出现在任何人的列表里。

```bash
curl -X POST localhost:9049/api/sessions -d '{"command": "top", "width": 120, "height": 40}'
```

浏览器通过单条多路复用连接 `WS /ws`（子协议 `webtty`）附着到会话，
二进制路由帧里携带会话 id；只读观察用 `WS /ws?session_id=<id>&mode=mirror`。
在浏览器里直接打开 `#/watch/<id>` 即可只读观看（顶栏分享按钮复制的就是这条链接）：
观看页走只读通道 `mode=viewer`，收到与驱动者相同的原始 PTY 字节（颜色/光标/图形），
不会抢占当前附着者，也不会改变终端尺寸。`mode=mirror` 仍是给 agent 的纯文本脏行视图。

### Agent 驱动（CLI 与 REST）

`gotty` 自带一组薄封装命令，全部可以用 `--server` / `--session` 指向远端；
服务端不保存全量清单，所以先建会话并记住 id（`gotty list` 可以找回本设备
经 CLI 创建、仍在运行的会话，不需要 id）：

```bash
ID=$(gotty run --width 120 --height 40 -- vim -u NONE)
gotty list --json                          # 本设备的 CLI 会话（设备 id 见 ADR 0003）
gotty screen --session "$ID"
gotty press Escape : q ! Enter --session "$ID"
gotty kill --session "$ID"
```

读屏 / 等待 / 输入 / 鼠标 / 历史 / 只读观察：

```bash
gotty wait --regex 'VIM' --timeout-ms 5000 --session "$ID"
gotty mouse click --on-text OK --session "$ID"
gotty paste "$(cat patch.diff)" --session "$ID"
gotty scrollback --lines 200 --session "$ID"
gotty monitor --fps 10 --session "$ID"
```

`gotty usage` 是给 LLM 的精简速查表；`--permit-write=false` 会让输入类命令
返回 403，`--mirror=false` 会让读屏类命令返回 503。写 TUI 验收测试时安装 skill：

```bash
gotty skill --install ~/.agents/skills/gotty-tui-test
```

REST 等价入口：`POST /api/sessions`、`/keys`、`/wait`、`/mouse`、`/screen`。

## Gotty capture — 端到端终端测试

> 完整方案见 `docs/design/capture-design.md`。

`gotty capture` 像 Playwright 驱动浏览器一样驱动一个终端：在固定尺寸的
PTY 里执行指定命令，等渲染稳定后取走结果——纯文本、带样式的 JSON
单元格或 HTML：

```bash
gotty capture --format text -- ls -la
gotty capture --format json -- chafa --format symbols logo.png   # cells[] 带样式
gotty capture --format html --out screen.html -- sh -c 'printf "\033[31mRED\033[0m"'
```

停止条件（先到先得）：

| 条件 | 触发 |
| --- | --- |
| 进程退出 | 命令结束后立即快照（`exit_code`） |
| `--wait-ms`（默认 500） | 输出静默超过该时长（适合 htop 等不退出程序） |
| `--marker` | 输出流出现指定字符串 |
| `--timeout`（默认 30s） | 兜底，返回当前画面并标 `timed_out: true` |

- 尺寸：`--cols/--rows`，默认 120×30；命令前加 `--`，shell 语法用 `sh -c "..."`；
- 渲染引擎为内置 VT 仿真器：SGR（16/256/24-bit）、光标/滚动/擦除、
  备用屏、CJK 宽字符；
- 图形协议图片：kitty 由 native 引擎提取（JSON `images[]`）；sixel/iTerm2
  与像素级渲染（真实字体/CJK/emoji）用浏览器引擎 `--engine browser
  --format png`，需本机有 Chrome/Chromium。

## 网络信息

顶部栏右侧的延迟徽标默认只显示当前 RTT（按连接往返时间分级上色），
**点击它**会弹出网络信息弹窗，展示：

| 指标 | 口径 |
|---|---|
| 延迟 | 连接级 Ping/Pong 的往返时间；弹窗打开时采样加快到 1 秒 |
| 抖动 | 最近 20 个 RTT 样本中相邻样本差值绝对值的平均 |
| 上行 / 下行速度 | 最近约 2 秒滑动窗口的平均值（只统计应用层帧） |
| 上行 / 下行流量 | 自页面打开起的累计应用层字节（不含 TCP/IP 头） |

统计的是本页与服务端之间那条 WebSocket 连接，不按会话拆分；断线时状态点
变红，延迟/抖动显示 `—`。

## 复制与粘贴

- 选择文本：鼠标双击选词、三击选行；
- 复制：`Ctrl+Shift+C`（Linux/Windows）或 `Cmd+C`（macOS）；有选区时
  纯 `Ctrl+C` 也是复制，无选区则照常发送 SIGINT；
- 粘贴：`Ctrl+Shift+V` / `Ctrl+V` / `Cmd+V` / 终端内右键（键盘粘贴走
  浏览器原生 paste 事件，局域网 http 同样可用）；
- 粘贴图片：剪贴板里是图片（如截图）时，`Ctrl+V` / `Cmd+V` 会把它上传为
  服务端临时文件，并把绝对路径作为一次 paste 注入当前会话。opencode 等
  支持“粘贴图片路径”的程序会直接读取文件成为图片附件；一次最多 32 张、
  总计 20 MiB。该能力需要 `--permit-write`（默认开启），且不会接管纯文本
  粘贴；
- OSC 52：终端内程序（vim `+clipboard`、tmux `set-clipboard on`、SSH
  会话）经 OSC 52 读写浏览器系统剪贴板；
- 复制走 Clipboard API（HTTPS/localhost），不可用时回退 `execCommand`。

## 主题与终端颜色

设置里可选 **跟随系统 / 深色 / 浅色**，默认跟随系统（`prefers-color-scheme`，
系统切换时页面与终端配色实时跟随）；选深色或浅色后即为固定值，不再跟随系统。
界面语言同构：**跟随系统 / 中文 / English**，默认跟随系统（按浏览器上报的
`navigator.language` 解析，`zh*` 为中文，其余为英文），手选后固定。
两项偏好持久化的都是**偏好本身**而非解析结果，所以"跟随系统"能跨刷新存活。
纯前端切换（CSS 变量 + xterm 配色，选择会被记住）。会话注入
`COLORTERM=truecolor`（neovim/lazygit/fzf 等开启 24-bit 真彩），vim 等
启动时的 `OSC 10/11 ; ?` 颜色查询由 xterm.js 按当前主题应答。主题不会
在运行时推送给已启动的进程。

## 端口映射

顶部栏的端口映射图标（右侧抽屉，不在设置里）在服务的 `--address` 上多开
端口，把 TCP 字节流转发到**同一地址**上的目标端口。抽屉里是一张规则表，
每行一个**可选的规则名称**和"前端口（监听） → 后端口（目标）"两个数字，
主机名统一显示在抽屉头部（监听地址）：

```text
规则名称    外部入口 → 内网端口（同一主机）
SSH edge    2222  →  22
```

监听与目标地址不同时（通配地址），标题下会补一行"目标 127.0.0.1"，说明
实际 dial 的地址。

- 名称只用于表格展示，不参与路由；改名不会重绑监听、不会断开正在使用的连接。
- 行内 `!` 标记提示高危暴露（监听 <1024 的端口，或映射到 SSH 22 / RDP 3389
  这类敏感服务）；不占用额外一行做统计。
- 工具栏可按名称/IP/端口搜索、按状态筛选；每行可"测试"目标端口是否可达
  （服务端从自身 dial 目标端口，3 秒超时），已生效的行还能直接打开
  `http://监听地址:前端口/`。
- 界面只保留静态 TCP 映射：没有页签，也没有协议列和来源限制列——协议只有
  TCP、来源恒为任意，本版本没有 UDP 转发、来源白名单或 UPnP 自动映射。

新建/编辑在行内完成，点底部"保存"才提交（整体替换语义）；删除也是先改
草稿、保存后生效，并会立即断开该端口上的连接。保存后立即生效并持久化到
`--forwards-file`（默认 `~/.gotty/forwards.json`）。监听与目标
使用同一个地址：`--address 192.168.4.198` 时映射监听并转发到
`192.168.4.198`；通配地址（`0.0.0.0`/`::`）回退到 `127.0.0.1`。映射端口
与 Web 端口同一边界：Web 能到达的地方，映射也能到达。

这是纯 L4 转发，不感知 SSH：认证、主机密钥、会话全部由被映射的服务
（通常是 sshd）负责。对应地，sshd 看到的所有连接都来自 gotty 进程（即
监听地址；回环部署才是 `127.0.0.1`），按真实源 IP 的日志/封禁会失真，
新版 OpenSSH 的 `PerSourcePenalties` 需要把该地址加入豁免。同一个
`/api/forwards` 也接受整体替换（`PUT`），校验错误整体 400，端口被占用
的行仍会保存并在响应里标记失败；`POST /api/forwards/test` 则回答"这条
映射后面的服务还活着吗"。

## 安全

- `--permit-write` **默认 true**：能打开页面的客户端即可向会话键入；
  只读部署请 `--permit-write=false`，并用 TLS/反向代理保护端口。
- 默认流量不加密，机密环境务必 `-t` 开启 TLS（证书 `~/.gotty.crt` /
  `~/.gotty.key`，可用 `--tls-crt`/`--tls-key` 覆盖）。
- 端口映射与 Web 端口同一边界：页面能到达的地方映射也能到达。转发层没有
  认证，目标地址与监听地址相同（通配回退本机回环）；sshd 侧看到的是 gotty
  的地址，源 IP 审计/fail2ban 与 `PerSourcePenalties` 需要相应配置。

## 后台运行

让 gotty 自己脱离终端并落盘日志：

```bash
gotty serve --background --log-file ~/.gotty/logs/gotty.log
# GoTTY server started in background (pid 12345)
# Logs: /home/you/.gotty/logs/gotty.log
# Stop: kill 12345
```

`--background` 重新 exec 自身并以新 session 运行（Windows 为 detached
process）：stdin 指向 `/dev/null`，stdout/stderr 与日志一起写进
`--log-file`（默认 `~/.gotty/logs/gotty.log`，按大小轮转）。父进程立即返回，
启动失败（如端口占用）会在 300ms 内被识别并报错；停止用打印出的
`kill <pid>`。也可以继续用 `nohup ... &`。

崩溃自愈 + 开机自启用 systemd（用户级，免 root）。放入
`~/.config/systemd/user/gotty.service`：

```ini
[Unit]
Description=GoTTY web terminal server
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/path/to/build/gotty serve
WorkingDirectory=/path/to
Restart=always
RestartSec=3

[Install]
WantedBy=default.target
```

```bash
systemctl --user daemon-reload
systemctl --user enable --now gotty.service   # 开机自启并立即启动
loginctl enable-linger $USER                  # 注销后继续运行
```

> 服务重启后内存中的会话丢失（状态在进程内）；页面在下次状态轮询时把
> 失效会话移出清单并停在创建卡片，已知 id 仍可通过 `POST /api/sessions`
> 复活（记录命令，`run_count+1`）。

## 多客户端共用一个终端

一个会话同一时刻只允许一个客户端附着：同 id 再附着会抢占旧连接
（WS 1013），不同 id 互不抢占——多设备各用各的 id 即互不干扰；刷新
页面（同 id）即恢复同一会话。想要多人**同时**观看，用终端复用器：

```bash
gotty tmux new -A -s gotty top
```

所有观看者看到同一画面；默认 `--permit-write` 下任何人都可以键入，
如果只希望观看，服务端加 `--permit-write=false`，操作改在本地终端
进行：`tmux new -A -s gotty`。