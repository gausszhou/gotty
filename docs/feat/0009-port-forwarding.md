# 优化 9:端口映射 —— 通过 gotty 暴露本机端口

> 状态:**已实施(2026-12-08;2026-12-10 按管理台原型重排、精简为静态映射,
> 同日从居中弹窗改为右侧抽屉并合并端口列为 4 列表格)** —— `internal/forward`
> + `GET/PUT/POST /api/forwards*` + 端口映射抽屉 + 单测/e2e 均已落地,见 §7。
>
> 背景:用户希望通过 SSH 客户端访问运行 gotty 的机器(sshd 在 22),但机器上
> 只开放了 gotty 的监听端口。曾考虑两条路:在 gotty 内实现 SSH 协议,或在同一
> 端口上嗅探 HTTP/SSH 并复用——两者都要把认证、主机密钥、会话、PTY 搬进 gotty,
> 与"sshd 已经把这些做对了"的事实冲突。最终方案是**端口映射**:gotty 在
> `--address` 上额外监听用户指定的端口,把原始 TCP 字节流转发到同一监听地址上的目标端口。
> SSH 的一切语义仍属于 sshd。
>
> 决策要点见 [ADR 0002](../adr/0002-local-port-forwarding.md):纯 L4、目标地址跟随
> 监听地址、独立抽屉维护 + 文件持久化、绑定失败尽力而为。
> 本文件展开实现细节与验收。

## 1. 目标与范围

- 通过顶部栏的独立入口打开**端口映射**抽屉(右侧),维护一张映射表:每行一个可选的
  规则名称 + 两个数字——前端口(监听)与后端口(目标),保存后立即生效,并
  持久化到 `--forwards-file`。名称只用于展示,不参与路由。
- 映射只做 TCP 字节转发,不解析、不终结、不感知 SSH;sshd 负责认证与主机密钥。
- 监听与目标使用**同一个地址**:监听地址取 `--address`,目标地址也是它;
  通配地址(`0.0.0.0`/`::`,包括空地址)回退到 `127.0.0.1`(dial 通配地址没有
  可移植语义)。页面不提供主机输入框。
- `--address` 支持 `localhost`(127.0.0.1)、`lan`(本机非回环主地址)与
  `all`(0.0.0.0)三个关键字;启动时解析一次,监听与目标都使用解析后的地址,
  `GET /api/forwards` 也返回具体地址而不是关键字。
- 映射不进入会话管理器,不占用 `--max-session`,不受 `--timeout` 影响。

## 2. 现状盘点

| 项 | 现状 | 缺口 |
|---|---|---|
| 监听器 | `internal/api/server.go` 只有一个 `net.Listen`(HTTP/可选 TLS) | 没有第二监听器,也没有 TCP 转发层 |
| 部署级设置 | 页面标题走 `SettingsDrawer.vue` → `PUT /api/title` → `TitleStore`(原子写 JSON) | 映射没有设置面、存储与 API |
| 认证边界 | REST 无认证;`POST /api/sessions` 不受 `--permit-write` 约束(能建会话 = 能执行命令) | 映射不新增权限等级;只需审计与文档 |
| 内嵌服务 | `browser.NewEmbeddedServer` 用 `api.Options` 起一个回环临时服务(capture 引擎) | 映射不能在这个内嵌服务里被启用,否则会读/写用户真实映射并开放端口 |
| 源地址 | 纯 L4 | sshd 只能看到 gotty 进程地址(见 §3.8) |

## 3. 设计

### 3.1 领域与术语

**端口映射(Port Forwarding)**:一条部署级设置,在 `--address` 上监听指定端口,
把 TCP 字节流转发到同一监听地址上的指定端口。由独立抽屉维护并持久化,不含 SSH
语义。术语已写入根 `CONTEXT.md`。

### 3.2 配置面

- 唯一入口是端口映射抽屉;**不提供 `--forward` 之类的映射参数**。
- 新增 `--forwards-file`(默认 `~/.gotty/forwards.json`;空字符串 = 只存内存,
  重启丢失),支持 `GOTTY_FORWARDS_FILE` 与 config.json 的 `forwards_file`。
- 文件只保存用户意图(规则名称 + 两个端口),运行状态(`active/error/connections`)
  不落盘:

  ```json
  {"forwards":[{"name":"SSH edge","listen_port":2222,"target_port":22}]}
  ```

  `name` 可省略(旧文件继续可读),上限 64 字符,不允许换行/制表符。

- 写入使用临时文件 + rename 原子替换,权限 `0600`(与 `TitleStore` 相同)。
- 启动时:
  - 文件不存在 / 为空 / `forwards: null` → 无映射,正常启动;
  - 合法 JSON 但字段非法(端口不在 1–65535、前端口重复、前端口等于 Web 端口)
    → **启动失败**,错误信息带文件路径;
  - JSON 语法错误 → **启动失败**(与上面同一类:配置错误);
  - 绑定失败 → 跳过该条,其余继续(见 §3.4)。
- Web 端口等于判定:当 `--port` 是具体数字时拒绝相同的前端口;`--port 0`
  (随机端口)无法预判,交给运行时绑定失败处理。

### 3.3 API

```
GET  /api/forwards
PUT  /api/forwards
POST /api/forwards/test
```

`GET` 返回:

```json
{
  "listen_address": "192.168.4.198",
  "target_address": "192.168.4.198",
  "forwards": [
    {"name": "SSH edge", "listen_port": 2222, "target_port": 22,
     "active": true, "error": "", "connections": 1}
  ]
}
```

- `listen_address` / `target_address` 是只读展示字段,前端用它渲染"映射到哪里"。
- `error` 是英文的人类可读原因(如 `listen tcp 127.0.0.1:2222: bind: address
  already in use`),前端原样展示。
- `connections` 是当前活动连接数(监听器管理器本来就要跟踪连接以支持删除/关闭)。

`PUT` 请求体只认 `forwards`(状态字段忽略,便于把 `GET` 的结果改完直接回传):

```json
{"forwards": [{"name": "SSH edge", "listen_port": 2222, "target_port": 22}]}
```

- **整体替换**。校验错误 → `400`,文件和运行状态都不变。
- 校验通过 → **先落盘,再应用**;落盘失败 → `500`,运行状态不变。
- 应用是逐条的:新增项尝试绑定,失败则 `active=false` 并记录原因,该条**仍然
  落盘**(下次启动重试);删除项立即关闭监听器与活动连接;未变项保留监听器与
  连接。保存成功时返回 `200` + 与 `GET` 相同的结构(可能含失败行)。
- 同一前端口换了后端口,视为"删除 + 新增"(旧连接断开,重新绑定)。
- 校验规则:端口 1–65535;前端口唯一;前端口不等于 Web 端口;允许多个前端口
  指向同一后端口;空数组 = 清空全部映射;`name` 保存前 trim,超长/含换行 → `400`。
- **改名不重绑**:`Replace` 只在两个端口变化时才重建监听器(同一前端口换后端口
  = 删除 + 新增);只改 `name` 时保留监听器与活动连接,否则改个标签就会断掉
  正在用的 SSH 会话。
- 不做后台自动重试;"端口被占用"要等再次保存或重启。

`POST /api/forwards/test` 让服务端从自身探测一条映射的**目标端口**,给表格的
"测试"按钮用:

```json
请求: {"listen_port": 2222}
响应: {"ok": true, "listen_port": 2222, "target": "127.0.0.1:22", "latency_ms": 3}
失败: {"ok": false, "listen_port": 2222, "target": "127.0.0.1:22", "latency_ms": 0,
      "error": "dial tcp 127.0.0.1:22: connect: connection refused"}
```

- 探测的是目标而不是监听口:绑定失败已经由 `active/error` 表达,用户要问的是
  "映射后面的服务还活着吗"。
- 目标不可达是**正常结果**(`200` + `ok:false`),不是 API 故障;只有映射不存在
  (`404`)、端口越界(`400`)、映射已关闭(`503`)才用错误状态码。
- 探测超时 3s;不经过转发监听器,不产生"被转发的连接"。

### 3.4 启动顺序与失败策略

- `api.New` 在 `EnableForwards=true` 时加载文件并完成校验(错误使 `gotty serve`
  启动失败);禁用时不读文件。
- `Server.Run` 在会话管理器之后、HTTP 监听之前绑定映射(尽力而为),逐条打印:

  ```
  Port forward: 192.168.4.198:2222 -> 192.168.4.198:22
  Port forward FAILED: 192.168.4.198:8080 -> 192.168.4.198:80: listen tcp ...: address already in use
  Port forwards: 1 active, 1 failed
  ```

- 任何一条失败都不阻止 HTTP 服务启动;全部失败也只打汇总警告。
- 内嵌服务(capture 引擎)通过程序化开关禁用映射:`api.Options.EnableForwards`
  (不落 JSON、无 CLI flag),`gotty serve` 置 true。禁用时两个端点返回 `503`,
  避免内嵌 API 读写用户的真实映射文件或开放端口。

### 3.5 连接语义

- 接受连接 → 以 `<--address>:<后端口>` 为目标 dial(通配回退 `127.0.0.1`),
  超时 10s;dial 失败则关闭
  客户端连接并记日志。
- 双向 `io.Copy`,任一方向 EOF 时向对端 `CloseWrite` 传播半关闭;两个方向都
  结束后才关闭整条连接(`ssh` 在远端 `exit` 后能正常退出)。
- TCP keepalive 30s;不设空闲/读写 deadline(SSH 挂机是合法状态)。
- 不设连接数上限;`Accept` 遇到临时错误时指数退避(5ms → 1s 封顶,成功后退避
  复位)并记日志,避免 `EMFILE` 下忙循环。
- 不注册进会话管理器,不受 `--timeout`、`--max-session` 影响。

### 3.6 生命周期与关闭

- 删除映射:关闭该监听器,立即关闭该端口上的活动连接(SSH 会话断开),UI 上
  明确提示这一后果。
- `gotty serve` 关闭(SIGTERM,或第一次 SIGINT):停止接受新连接 → 关闭所有
  活动转发连接 → 等待 goroutine 退出;沿用现有"第二次 Ctrl-C 强杀"逻辑。
- 转发 goroutine 不阻塞进程退出:连接关闭后拷贝应立即返回。

### 3.7 端口映射抽屉

- `PortForwardingDrawer.vue`(右侧抽屉,顶部栏 Network 图标打开;模态壳层是
  可复用的 `SideDrawer.vue`)按"端口映射管理"原型排布,但**只保留静态 TCP
  映射这条路径**,不做单值字段的死控件:
  - 抽屉占满视口高度、宽 560px(视口 ≤900px 时满宽);遮罩比居中弹窗更浅
    (`--overlay-side`),保留"终端仍然可见、可对照"的收益;
  - 头部:**只有标题 + 关闭按钮**(抽屉规范,顶部不放信息与操作);
  - 工具栏:第一行搜索(名称/IP/端口)、状态筛选(全部/正常/失败)、
    `+ 新建映射规则`;第二行是表格的注脚——只读**监听地址**(监听与目标不同时补
    `→ 目标 127.0.0.1`,说明通配地址实际 dial 的是哪个地址)与复制按钮;
  - 表格(4 列):状态圆点(绿=生效、红=失败,悬停显示连接数或失败原因)、
    规则名称(未命名时显示占位文案)、`外部入口 → 内网端口`(只显示端口号,
    主机名已在头部统一给出)、操作(测试 / 打开链接 / 编辑 / 删除);
  - 没有页签:只有静态映射,不需要在"静态 / UPnP"之间切换;也没有协议列与
    来源限制列——协议只有 TCP、来源恒为任意,不占用界面位置;
  - 行内编辑:新建或编辑时该行变成输入框(名称 + 两个端口),`确定` 写回草稿,
    `取消` 丢弃未提交的新行;校验失败停留在编辑态并提示;进入编辑态自动聚焦
    名称输入框;
  - 底部单行:左侧是保存/测试结果消息(平时为空),右侧是"未保存"标记与
    `取消` + `保存` 两个按钮;`取消` 放弃本次修改并关闭抽屉(草稿只存本地,
    不写服务端)。常驻提示文字已按用户要求去掉。
- 顶部栏 Network 图标是入口;打开时挂载抽屉并 `GET` 一次,关闭即卸载(未保存
  草稿一并丢弃),保存后用响应刷新,不做轮询。
- 模态行为集中在 `SideDrawer.vue`:遮罩点击关闭、Tab 焦点陷阱、初始焦点(标了
  `data-autofocus` 的搜索框)、关闭后焦点归还给触发按钮;Esc 只上报给使用方
  ——端口映射在编辑态先取消编辑,空闲态才关闭。
- 客户端先做基本校验(整数、1–65535、前端口不重复),Web 端口冲突等由服务端
  完整校验;服务端 `error` 原样显示在该行(状态圆点的 tooltip)。
- 删除/编辑先改本地草稿,点保存才提交(与"整体替换"的 API 语义一致);
  测试按钮只对已生效的行可用(未保存的行没有服务端映射可探测)。
- 文案与其余界面一致,中文/英文两份 i18n(`forwards.*` 命名空间)。

### 3.8 安全与可观测性

- 不新增认证或门槛:`PUT /api/forwards` 与 `POST /api/sessions` 在同一信任
  边界内(能访问 Web 端口 = 能执行命令);写请求仍受 `guardWrite` 的浏览器
  跨站保护,`curl`/脚本不受影响。
- 每次变更记录一条审计日志:客户端地址 + 变更前后的映射列表。
- 连接级只记错误(dial 失败、Accept 失败),不逐连接打访问日志;连接数通过
  `GET` 暴露。
- 纯 L4 的固有后果:sshd 看到的所有连接都来自 gotty 进程地址(通常
  `--address`;通配地址时为 `127.0.0.1`)。文档与启动日志需提示:
  - sshd 日志/fail2ban 失去真实来源;
  - 新版 OpenSSH 的 `PerSourcePenalties` 会按同一来源惩罚,需要
    `PerSourcePenaltyExemptList <--address>`(回环部署则为 `127.0.0.1`,或关闭该机制),否则一个客户端
    爆破可能连累所有人。
- `--address 0.0.0.0` 时映射端口也对外;`--address 127.0.0.1`(默认)时只在
  本机可达。安全说明写入 `README.md` 与 `apps/docs/guide/usage.md`。

## 4. 涉及文件

| 文件 | 改动 |
|---|---|
| `internal/forward/manager.go`(新) | 映射规格、校验、监听器生命周期、连接跟踪、整体替换 diff |
| `internal/forward/store.go`(新) | 文件加载/原子保存(`0600`) |
| `internal/forward/*_test.go`(新) | 校验、diff、转发、半关闭、断连、关闭 |
| `internal/api/options.go` | `ForwardsFile`(flag/env/config)+ `EnableForwards`(程序化,`json:"-"`) |
| `internal/api/forward_handler.go`(新) | `GET/PUT /api/forwards` + `POST /api/forwards/test` |
| `internal/api/server.go` | `api.New` 加载/校验;`Run` 启动并关闭映射;路由 |
| `internal/api/forward_handler_test.go`(新) | API 契约、校验、部分失败、跨站 403、持久化失败 |
| `cmd/serve.go` | 置 `EnableForwards = true` |
| `apps/web/src/utils/api.ts` | 类型 + `getForwards` / `setForwards` / `testForward` |
| `apps/web/src/components/PortForwardingDrawer.vue`(新) | 右侧抽屉:头部(监听/目标地址)、工具栏、4 列规则表格、行内编辑、测试/打开/删除、保存 |
| `apps/web/src/components/SideDrawer.vue`(新) | 可复用抽屉壳层:遮罩、`--overlay-side`、焦点陷阱/初始焦点/归还、Esc 上报、900px 断点 |
| `apps/web/src/components/TabBar.vue`、`App.vue` | 顶部栏入口 + 抽屉挂载(`v-if`,关闭即卸载) |
| `apps/web/src/utils/i18n.ts` | 中英文案(`forwards.*`) |
| `README.md`、`README.zh-CN.md`、`apps/docs/guide/usage.md` | 功能说明 + 安全说明 |
| `docs/adr/0002-local-port-forwarding.md`、`CONTEXT.md`、`docs/feat/index.md` | 决策与术语 |

不新增 Go/前端依赖。

## 5. 测试与验收

- 单测(`internal/forward`):
  - 校验:端口范围、前端口重复、前端口等于 Web 端口、空列表、多个前端口同一后端口;
  - 文件:缺失/空/`null` → 空;语法错误与字段非法 → 错误;原子写后权限 `0600`;
  - diff:新增/删除/换目标/未变;未变项连接不被踢,删除项连接被关;
  - 转发:双向字节、半关闭传播、dial 失败、关闭全部;
  - 绑定失败:该条 `active=false`、其余正常、配置仍保存。
- 单测(`internal/api`):
  - `GET` 结构含 `listen_address`/`target_address`/`connections`;
  - `PUT` 校验 400 时文件与运行状态不变;绑定失败仍 200 且已落盘;
  - `EnableForwards=false` → 503;
  - 浏览器跨站 `PUT`(带 `Origin`/`Sec-Fetch-Site`) → 403;
  - 落盘失败注入 → 500 且运行状态不变。
- e2e(`scripts/e2e/` 下新增脚本,接入 CI):
  1. 起一个本机 TCP 回声服务作为目标,`PUT` 一条映射,通过映射端口往返字节;
  2. 半关闭:客户端 `CloseWrite` 后仍能读完回声;
  3. 删除该映射后活动连接被关闭;
  4. 重启 gotty 后映射仍在(文件持久化);
  5. 损坏的 forwards 文件 → 启动失败且错误信息含路径;
  6. 浏览器跨站 `PUT` → 403,普通 `curl PUT` → 200。
- 人工验收(文档记录,不依赖 CI 的 sshd):`ssh -p 2222 <--address>` 能登录本机
  sshd;连接空闲超过 `--timeout` 不被断开。
- 验收标准:
  1. 抽屉"添加 2222 → 22 → 保存"后立即可 `ssh -p 2222` 登录,重启后仍在;
  2. 端口被占用时该行显示失败原因,配置仍保存,其余映射正常;
  3. 删除行会立即断开该端口上的连接,并提示;
  4. 任何 HTTP/会话功能不受影响;`--timeout` 不影响转发连接。

## 6. 不做的事(明确的范围外)

1. **同端口 HTTP/SSH 复用** —— 需要协议嗅探与错误恢复,且与 TLS 组合复杂;
   本功能是独立端口。
2. **在 gotty 内实现 SSH 服务器** —— 认证、主机密钥、会话、PTY 都归 sshd。
3. **任意远程目标** —— 目标地址与监听地址相同(本机接口),通配地址回退
   `127.0.0.1`;转发到内网其他机器是另一类代理能力。
4. **源 IP 透传** —— PROXY protocol(原版 OpenSSH 不支持)与透明代理(需 root)
   都不在范围内。
5. **UDP / TLS 终结 / 端口范围映射**。
6. **CLI 映射参数** —— 唯一入口是端口映射抽屉与 JSON 文件。
7. **连接数上限与自动重试** —— 依赖 OS 与 sshd 的限制;失败由用户再次保存触发。
8. **SSH 协议感知**(仅放行 SSH、审计命令、限流)。

## 7. 实施记录(2026-12-08)

| 条目 | 落地 | 位置 |
|---|---|---|
| 映射管理 | 校验、监听器生命周期、连接跟踪、整体替换 diff、半关闭转发、无空闲超时、Accept 退避 | `internal/forward/{forward,store,manager}.go` |
| API | `GET/PUT /api/forwards`;整体替换、校验 400、绑定失败逐条降级且仍落盘、删除即断连、变更审计日志 | `internal/api/forward_handler.go` |
| 启动/关闭 | `api.New` 加载并校验;`Server.Run` 在 HTTP 前绑定、关闭时先断转发连接;内嵌服务用 `EnableForwards` 隔离 | `internal/api/server.go`、`internal/api/options.go`、`cmd/serve.go` |
| 独立入口 | 顶部栏 Network 图标 → 端口映射面板:两端口输入、状态徽标(含连接数)、添加/删除、保存;中英文案(2026-12-10 起改为右侧抽屉,见下) | `apps/web/src/components/PortForwardingDrawer.vue`、`TabBar.vue`、`App.vue`、`utils/api.ts`、`utils/i18n.ts` |
| 测试 | 校验/文件/转发/半关闭/断连/绑定失败;API 契约、400、跨站 403、503;e2e 覆盖持久化、重启、清空、损坏文件 | `internal/forward/forward_test.go`、`internal/api/forward_handler_test.go`、`scripts/e2e/port-forwarding.sh`(CI) |

2026-12-10 面板改版(规则名称 + 连通性测试 + 管理台布局):

| 条目 | 落地 | 位置 |
|---|---|---|
| 规则名称 | `Spec.Name` 可选、trim 后持久化;`Replace` 只比较端口,改名不重绑、不断连 | `internal/forward/{forward,manager}.go` |
| 连通性测试 | `POST /api/forwards/test` → `Manager.Probe`,从服务端 dial 目标端口(3s 超时),不可达是 200+`ok:false` | `internal/api/{forward_handler,server}.go`、`internal/forward/manager.go` |
| 管理台布局 | 头部(监听地址+复制)、搜索与状态筛选、4 列表格 + 行内编辑 + 行操作、底部单行保存条 | `apps/web/src/components/PortForwardingDrawer.vue` |
| 头部规范(2026-12-10) | 抽屉顶部只留标题 + 关闭;监听地址/复制下移到工具栏第二行,通配地址的 `→ 目标 <addr>` 一并下移 | `PortForwardingDrawer.vue` |
| 文案 | 新增约 30 个中英文字案(`forwards.*`) | `apps/web/src/utils/i18n.ts` |
| 测试 | 名称校验/持久化、改名不断连、Probe 成功/失败/未知映射;API 名称 trim、测试端点 200/404/400/503 | `internal/forward/forward_test.go`、`internal/api/forward_handler_test.go` |

2026-12-10 改为右侧抽屉(同日,在管理台布局之后):

| 条目 | 落地 | 位置 |
|---|---|---|
| 模态壳层 | `SideDrawer.vue`:portal + 遮罩(`--overlay-side`)+ 进入动画 + 焦点陷阱/初始焦点/焦点归还 + Esc 上报 + 900px 满宽断点 | `apps/web/src/components/SideDrawer.vue` |
| 抽屉化 | 宽度 560px、占满视口高度;关闭即卸载(丢弃未保存草稿);打开时 `GET` 一次 | `apps/web/src/components/PortForwardingDrawer.vue`、`App.vue`(`v-if`) |
| 列合并 | 主机名收进工具栏的监听地址行;`外部入口 → 内网端口` 单列只显示端口号,表格 4 列;通配地址时该行补 `→ 目标 <addr>`;统计条(活跃/冲突/高危)**已按用户要求去掉**,敏感服务只在行内保留 `!` 标记 | `PortForwardingDrawer.vue`、`utils/i18n.ts` |
| 头部瘦身 | 按抽屉规范,头部只保留标题 + 关闭;监听地址、复制按钮移到工具栏第二行(`.list-meta`) | `PortForwardingDrawer.vue` |
| 底部 | 去掉常驻提示文字;左侧只留结果消息,右侧为未保存标记 + `取消`/`保存` 两个同高按钮(垂直居中) | `PortForwardingDrawer.vue` |
| 焦点细节 | 进入编辑态聚焦名称输入框(原按钮被行重渲染后焦点会掉到 body);Esc 挂在 `window` 上,编辑态先取消编辑 | `PortForwardingDrawer.vue`、`SideDrawer.vue` |

与设计的偏差:无。`@keydown.esc.window` 不是 Vue 支持的修饰符,旧实现只把
监听绑在元素上;`SideDrawer.vue` 改为显式 `window.addEventListener`。

与设计的偏差:无。真实 sshd 登录作为人工验收项;CI 里用 gotty 自身的 HTTP
端口作为转发目标,验证的是"TCP 字节双向流动 + 生命周期",不依赖 sshd。
`--forwards-file=""` 的内存模式、`--port 0` 下的端口冲突处理均按 §3 实现。
