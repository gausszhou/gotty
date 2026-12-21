# WebSocket 连接复用与二进制路由协议设计

> 状态：已实现（单连接多路复用已落地；前端 `utils/multiplexer.ts` + `utils/session-channel.ts`，后端 `internal/api/ws_handler.go`；2026-12-15 补 `'T'` Theme 帧：驱动页面主题同步到只读观看页；2026-12-21 弱网 P0：网络断线自动指数退避重连（无需 `--reconnect`）、online/可见立即恢复、抢占/销毁抑制不复活、WS 握手与 Attach 各 10s 超时；同日 P1：已附着进程退出发 `'E'` `0x03` 即时清理页签/视图，全视图已附着时 status 轮询自适应拉长到约 15s，浏览器 WS 默认协商 permessage-deflate（`--ws-compress`，默认开，关闭用 `--ws-compress=false`）；2026-12-02 补 §2.5：重连前的会话探测改为三态 —— 探测失败不再判 gone，改为退避重试；同日修复连接级 `'2'` 双向同字节导致的 Pong 反射环，客户端收到 Pong 不再回包，并补心跳存活判定；2026-12-02 补 §2.6：服务端控制帧 ping 检测半开连接；2026-12-03 补 §2.7：单会话只读观看通道 `mode=viewer`（原始 PTY 字节 + `'G'` ViewerGeometry 帧，不进入多路复用、不发送 ResizeTerminal）
> 关联：`docs/design/feat-architecture.md` §5.2（WebSocket 附着）、§6（二进制协议）

## 1. 背景与动机

当前前端为每个会话建立一条 WebSocket（`/ws?session_id=xxx`，每会话单
连接），存在两个问题：

1. **浏览器同域 WebSocket 连接数上限**（约 6 条）：前端升级为
   "v-show 常驻视图"后，每个打开过的会话各占一条连接，实际同时打开
   的会话上限被浏览器卡死，与 `--max-session 10` 的模型冲突。
2. **连接与视图生命周期强耦合**：切换页签（v-show）时连接需常驻，
   但 N 个会话 = N 条 TCP 连接的开销与上限都不划算。

**目标**：浏览器与 GoTTY 之间只保留 **1 条 WebSocket 连接**，连接内
通过二进制帧携带 `session_id` 进行多路路由；会话的"单连接 + 抢占"
语义从"物理连接"提升为"连接内逻辑通道"。

## 2. 协议设计

### 2.1 帧格式

```
+------------------+------+-------+-------------+
| session_id (16B) | type | len(2B BE) | payload |
+------------------+------+-------+-------------+
```

- `session_id`：会话标识，固定 **16 字节 ASCII**（服务端 `RandomString(16)`
  产生，base36 字母数字）。`session_id` 全 `0x00` 表示**连接级消息**。
- `type`：1 字节消息类型（复用既有 webtty 消息类型：`'1'`~`'5'`，
  新增 `'A'`/`'D'`/`'a'`/`'b'`/`'E'`/`'0'`）。
- `len`：payload 长度，2 字节大端（payload ≤ 65535）。
- WebSocket 帧类型仍为 BinaryMessage，子协议仍为 `webtty`。

### 2.2 消息类型

| 层级 | type | 方向 | payload | 说明 |
|---|---|---|---|---|
| 连接级 | `'2'` (0x32) | C→S / S→C | — | Ping / Pong（保活 + RTT 测量）。**同字节双向**：C→S 解释为 Ping，S→C 解释为 Pong；客户端收到后不得回 Pong（见 §2.4） |
| 会话级 | `'A'` (0x41) | C→S | —（客户端发空 payload） | **Attach**：附着到指定会话（抢占语义见 §3）。初始尺寸不由 Attach 携带，而在 `'a'` 之后补发 `'3'` Resize |
| 会话级 | `'D'` (0x44) | C→S | — | **Detach**：主动分离（关闭视图时发送） |
| 会话级 | `'a'` (0x61) | S→C | — | Attach OK（此后开始推帧） |
| 会话级 | `'b'` (0x62) | S→C | 原因短语 | Attach 失败（会话不存在/已销毁） |
| 会话级 | `'E'` (0x45) | S→C | 1 字节 status | 会话事件：`0x01`=被抢占，`0x02`=已销毁，`0x03`=进程自行退出 |
| 会话级 | `'1'` (0x31) | C→S / S→C | 原始字节 | Input / Output |
| 会话级 | `'3'` (0x33) | C→S / S→C | JSON / 字符串 | ResizeTerminal / SetWindowTitle |
| 会话级 | `'4'` (0x34) | S→C | JSON | SetPreferences |
| 会话级 | `'5'` (0x35) | S→C | JSON 秒数 | SetReconnect：历史帧，服务端未开 `--reconnect` 时不发；前端为兼容仍接收但弱网 P0 后自动重连不再由它授权 |
| 会话级 | `'6'` (0x36) | S→C | — | SetReplayDone（附着时输出尾部重放结束的握手标记，客户端据此开启输入上行） |
| 会话级 | `'7'` (0x37) | S→C | JSON `MirrorDiffFrame` | MirrorDiff：`mode=mirror` 只读监听的脏行差分（agent 读屏；纯文本，无颜色） |
| 会话级 | `'G'` (0x47) | S→C | JSON `{cols,rows}` | ViewerGeometry：`mode=viewer` 只读观看的初始几何；观看者从不发送 ResizeTerminal |
| 会话级 | `'T'` (0x54) | C→S / S→C | `"dark"` / `"light"` | Theme：附着者上报当前生效主题，服务端保存并广播给 `mode=viewer` 观看页（不写 PTY，不影响终端程序）；观看页据此与源页面保持视觉一致 |

> 旧单会话协议中"会话由 URL `?session_id=` 指定"的语义取消，改为
> Attach 帧显式声明。其余消息类型字节与旧协议完全一致，会话层编解码
> （`internal/terminal/protocol.go` 的 EncodeFrame/DecodeClientFrame
> 与 `Session.bridge`）不需要改动，只在其上加一层路由头。

### 2.3 连接生命周期（无认证）

```
客户端                         服务端
  │── WS connect (subprotocol webtty) ──→│
  │── '2' Ping(5s 周期) ────────────────→│  RTT = 收到 Pong 的时间差
  │◄── '2' Pong ────────────────────────│
  │── 'A' sid1 ─────────────────────────→│  Attach
  │◄── 'a' sid1 ────────────────────────│  随后推 title/prefs/reconnect
  │── 'A' sid2 ─────────────────────────→│  可并发附着多个会话
  │                ...
  │── WS 关闭 ──────────────────────────→│  所有 Attach 返回,全部会话 → IDLE
```

> 访问控制由部署层决定（反向代理、TLS）；协议本身不再携带任何凭据。

### 2.4 延迟测量

Ping 仍为**连接级**消息（5 秒周期，见 `multiplexer.ts` 的 `PING_INTERVAL_MS`），RTT 由浏览器
`performance.now()` 差值实测。因为所有会话共用这一条 WebSocket，**RTT 是连接级指标**：
每个 Pong 广播给全部通道，值对所有页签都相同，顶栏显示的就是这条连接的延迟——切换页签
不应清零重测（早期实现按激活页签过滤、切页签时清空，导致每次切换都要等下一个 5s 心跳
才重新出现）。

为什么不会出现心跳自激（写在这里，避免日后重复论证）：

- **只有浏览器发起 Ping**；服务端每收到一个 Ping 只回一个 Pong，从不主动 Ping
  （`ws_handler.go` 的连接级分支只有 `Ping → Pong`）。稳态就是每连接每 5s
  一来一回，无反馈回路。
- **`'2'` 两个方向共用同一字节，客户端收到后绝不回 Pong**。这是最容易踩的坑：
  服务端把任何连接级 `'2'` 都当 Ping 并回 Pong，如果客户端对收到的 Pong 也回
  一个 Pong，就成无限反射 —— 实测一个回包就能把单连接打到每秒数千帧，直到连接
  被自己的心跳打满（早期实现正是如此：`handleConnLevel` 用 `type === MSG_PING`
  判断，而 `MSG_PING` 与 `MSG_PONG` 都是 `0x32`，于是既在回 Pong，又让 RTT 的
  else 分支成了死代码）。因此客户端只按周期发 Ping，收到 `'2'` 一律按 Pong 处理。
- **断网期间积压的 Ping 是有界的**：OPEN 状态下调 `send()` 只会把帧排进浏览器
  发送缓冲（只有 CLOSING/CLOSED 才抛），所以断网 N 秒 ≈ 积压 N/5 个 Ping，恢复
  瞬间 1:1 涌出同样数量的 Pong —— 时长 10 分钟也才百余帧、几 KB。
- **`setInterval` 不补发漏掉的节拍**：后台标签页被节流时只会变慢（停 5s 变
  1min 级），不会在恢复可见时把漏掉的周期一次性补上。
- **连续 3 个心跳没有 Pong 就判定连接已死**（前台约 15s）：主动断开并走正常
  `onClose` 路径。否则半开连接（对端消失、TCP 无 FIN）会让界面永远停在
  "已连接"、重连不会发生，服务端会话也一直停在 `StateRunning`，`--timeout`
  的空闲淘汰对它不生效。判定用"未回应心跳计数"而不是墙钟时间：后台节流会把
  周期拉长到分钟级，墙钟判断会把健康连接误杀。


### 2.5 断线与重连（存活探测三态 + 弱网自动恢复）

"连接断了"与"会话没了"是两件事，处置必须分开。重连前先探测会话，按三态走：

| 探测结果 | 判定依据 | 客户端行为 |
|---|---|---|
| **alive** | `GET /api/sessions/:id` 成功且 `state != destroyed`、`exited == false` | 重置终端并重附着该会话 |
| **gone** | 该请求 404，或 `destroyed`/`exited`；凭清单重建时服务端返回错误响应 | 摘除通道（不再重连/re-attach）→ `onGone` → "会话已销毁"弹窗 |
| **unreachable** | 请求本身失败（断网、连接被拒、5xx、请求超时） | 保持"连接已断开"，退避重试：约 0.5s 起、翻倍、上限 30s、带 ±20% 抖动 |

要点：

- **探测失败 ≠ 会话消失**。早期实现把两者都收敛成 `null`：服务端重启超过
  `--reconnect-time`（默认 10s）时，自动重连会走进"重建 → 重建也失败"，
  最终判 gone —— 弹窗只剩"关闭"，而那个会话其实还在服务端跑着。现在只有
  服务端**明确否认**才判 gone；REST 请求（probe/create/status 等）都有超时
  （默认 10s，status 轮询 8s），超时不是 `APIError`，归入 unreachable。
- 重建（复活）也走同一套区分：`createSession` 抛 `APIError`（服务端拒绝，
  如命令非法）才算 gone；连不上服务端/超时仍是 unreachable。
- **网络级断线总是自动重连**：即使服务端未开 `--reconnect`（即没有历史
  `'5' SetReconnect` 帧），整条 WS 因网络/服务端不可达断开后也按上面的
 指数退避自动重试；已有退避分钟级上限，避免长时间断网攒定时器。
- **被抢占/销毁绝不自动重连**：收到 `'E'` `0x01`（被抢占）或 WS close
  1013 时置抑制标记，不排自动重试，也不在整条 WS 重开时被 `reattach`
  （防止两个客户端来回抢占死循环）；收到 `'E'` `0x02`（已销毁）/
  `0x03`（进程自行退出）/AttachErr/探测 gone 时直接从通道表摘除并
  unregister，未来 WS 重开也不会复活。前者的"重新连接"按钮仍可手动触发
  （手动路径清除抑制标记后走三态探测）。
- **事件驱动即时恢复**：`window online` 或 `visibilitychange` 变为可见时，
  断开中的通道立即补一次重试并复位退避计数；附着成功后计数清零。
- **超时防卡死**：
  - WS 首次握手/重连建连有 10s 超时：超时后摘引用、丢弃该 socket、清掉
    `connectPromise` 并走统一 teardown（通知通道排重试），不会永远停在 connecting；
  - 发出 Attach 后等待 `AttachOK`/`AttachErr` 有 10s 超时：超时结清首次
    attach 的 pending Promise（组件不再永久 connecting）、触发断开态并排重试；
    服务端晚到的 ack 仍会按 AttachOK 处理，但 pending 已清，不会重复 resolve/泄漏。

### 2.6 服务端存活检测（半开连接）

客户端心跳只证明 C→S 方向活着；服务端从不主动发，所以对端**没有 FIN** 地消失时
（合盖、Wi-Fi 切蜂窝、NAT 静默丢状态），服务端的读循环会永远阻塞，会话停在
`StateRunning` —— 而 `--timeout` 的空闲淘汰只回收 `StateIdle`
（`Manager.DestroyExpired`），于是这个会话被泄漏，直到内核 TCP keepalive（Linux
默认 2h）或服务重启。

检测用 **WebSocket 控制帧 ping**（`conn.Ping`），而不是应用层 `'2'`：

- 控制帧的 opPong 由浏览器/网络栈自动生成，**不受页面 JS 定时器节流影响**。
  反过来，"要求 N 秒内收到应用帧"会误杀后台标签页：隐藏页面的定时器被节流到
  分钟级是合法行为，那段时间本来就不会发应用帧。
- 应用层 `'2'` 也不能反向用：C→S 是 Ping、S→C 是 Pong，客户端收到 `'2'` 必须
  按 Pong 处理（§2.4），服务端拿它探活永远等不到回应。要做双向应用心跳必须
  新增字节，收益不成立。

参数与语义（`internal/api/keepalive.go`）：

| 参数 | 值 | 含义 |
|---|---|---|
| 间隔 | 10s | 两次 ping 之间 |
| 单次超时 | 10s | 一次 ping→pong 往返上限 |
| 连续失败上限 | 2 | 连续两次无 pong 判死（典型 20s、最坏 40s 发现） |

判定死亡后调用 `CloseNow()`（半开连接上的关闭握手永远等不到回应，不能等
`Close()` 的 5s 超时），读循环随之返回 → `router.closeAll()` → 每个通道 detach →
`Session.Attach` 的桥接返回、会话回 `IDLE` → 空闲淘汰恢复生效。monitor 连接
（`?mode=mirror`）同样接入：它同样会半开，并且一直占着 mirror 订阅。

已知限制：

- 反向代理若自行代答 pong，会掩盖真实客户端已死（此时只剩 `--timeout` 与应用层
  写错误兜底）。
- 客户端读得慢导致写阻塞时，ping 也可能超时被判死；超时给到 10s，且这种客户端
  本就收不到输出，断开可接受。
- 检测是**连接级**的：一条 WS 上的多个逻辑通道共享一次探测，判死则一起断
  （它们本来就在同一条 TCP 上）。

### 2.7 只读观看通道(mode=viewer)

`GET /ws?session_id=…&mode=viewer` 与 `mode=mirror` 一样是**单会话连接**：在
进入多路复用之前分流，因此观看者不会 attach、不会被抢占语义影响，也永远
不发送 `ResizeTerminal`。区别在载荷 —— mirror 推送纯文本脏行，viewer 推送
原始 PTY 字节(颜色/图形)加 `'G'` 几何帧与重放尾部，浏览器观看页据此做到
全保真。实现见 [`readonly-watch.md`](readonly-watch.md)。

## 3. 会话附着与抢占

### 3.1 虚拟连接（SessionChannel）

每条 Attach 对应一个**逻辑通道**（"虚拟连接"），实现既有
`io.ReadWriter` 接口，插入 `Session.Attach(ctx, conn, opts)` 不变：

- **读**：从单连接收帧循环按 `session_id` 分发到该通道的队列，
  通道 `Read(p)` 取出一段完整会话级帧（`[type][payload]`）。
- **写**：通道 `Write(b)` 将 `b[0]` 作为 type、`b[1:]` 作为 payload，
  包裹 `[sid]` 路由头后写回单条 WS。

### 3.2 单会话单"连接"与抢占

沿用既有规则（每会话同窗口期只有 1 个附着者，新附着抢占旧附着）：

1. `Session.Attach` 锁内检查：若会话已 `RUNNING`（被其他连接附着），
   **新 Attach 立即接管**：关闭旧通道（`io.Closer`），记录 `attachEpoch++`
   作为所有权令牌；
2. 旧通道被关闭 → 旧桥接循环退出，其 `defer` 仅在**自己仍是当前
   owner**（`attachEpoch` 未变）时才把状态退回 `IDLE` —— 杜绝抢占瞬间
   旧 Attach 误改新 Attach 状态；
3. 被抢占的旧通道在其同一 WS 连接上收到 `'E' status=0x01`
   （被抢占）事件帧；前端据此显示"会话已被其他客户端接管"弹窗，
   **且不自动重连**（防止两个客户端来回抢占死循环）；
4. 会话已销毁：Attach 返回 `'b'`（原因"会话已销毁/不存在"）。

> 已记录的限制：旧通道的 `slaveToMaster` goroutine 可能短暂阻塞在
> PTY 读上（双读窗口），抢占瞬间的输出可能被旧 goroutine 读走而丢弃。
> 后续可升级为"会话级输出泵"（读循环归属会话，连接仅是可替换的写
> 槽位）彻底消除，见 `feat-architecture.md` §12.3 关联讨论。

## 4. 服务端架构

```
internal/api/ws_handler.go
  └── handleWS: 单连接收帧循环
        ├── 连接级: 认证、Ping→Pong
        ├── Attach:  (复用会话不存在→'b';存在→go session.Attach(通道))
        ├── Detach:  关闭该通道
        └── 会话级帧: 按 sid 投递到通道队列
  每条 ws 连接一个 wsRouter: map[sid]*virtualConn + 写锁
```

- `handleWS` 从"每连接处理一个会话"改为"每连接管理 N 个会话通道"；
- 会话注册表/状态机/历史持久化（REST 侧）完全不变；
- 旧的 `/ws?session_id=xxx` 单会话协议端点**移除**（前端为本仓库唯一
  消费者，随版本同步升级；子协议名 `webtty` 保留）。

## 5. 前端架构

```
utils/multiplexer.ts(新)      单 WS 连接:帧编解码/Ping/按 sid 分发
                                attach(sid)→Promise; 连接级事件回调
utils/session-channel.ts(新)  单会话通道:读帧→xterm、输入门控、
                               重连/抢占/销毁处置
utils/api.ts                  probeSession 三态探测(见 §2.5) + 幂等/复活创建
components/TerminalPane.vue   改用全局 multiplexer.attach(sid) 建立通道,
                               断开/抢占事件 → 弹窗状态机
```

- 全局唯一 `Multiplexer`（每页一条 WS），多个常驻 `TerminalPane`
  共享；
- 连接级断线 → 所有通道 `onDisconnect` → 各视图弹"连接已断开"；通道保持
  注册（被抢占/销毁的除外）并各自按退避自动重连，整条 WS 重开后通过
  `onTransportOpen` 走三态探测再重附着；
- 被抢占（`'E' 0x01` / close 1013）→ 同一个 `onDisconnect` → "会话已被其他
  客户端接管"弹窗，**刻意不自动重连**、也不在 WS 重开时自动 reattach（避免
  两客户端互相抢占的死循环）；手动"重新连接"按钮仍可用；
- 会话销毁（`'E' 0x02`）或进程自行退出（`'E' 0x03`）/ AttachErr / probe gone →
  从通道表摘除并 unregister → `onGone` → 视图上报 `gone` → App 立即移除清单条目
  与常驻视图（不自动重连）。

## 6. 边界与异常

| 场景 | 行为 |
|---|---|
| 服务重启 / 网络断开 | 单连接断 → 所有视图弹断开弹窗；**无论是否开 `--reconnect`** 都自动按 0.5s 起翻倍、上限 30s、带抖动退避重连；`online`/回到可见时立即补试并复位退避 |
| 重连时服务端不可达 | 会话探测分三态（§2.5）：**确认**会话已消失才判 gone；探测失败/超时只退避重试（0.5s 起、上限 30s、带抖动），不判死 |
| 被抢占 / close 1013 / 会话已销毁或进程退出 | 不自动重连；被抢占/已销毁/已退出通道不会在整条 WS 重开时被 reattach 复活；被抢占仍保留手动重连按钮 |
| 会话进程自行退出（已附着） | 服务端在同一 WS 通道发 `'E' 0x03`；前端立即移除清单与视图，不等 status 轮询（全视图已附着时轮询会拉长到约 15s）；与 `Destroy()` 并发时至少收到 `0x02`/`0x03` 之一（`CloseWithReason` 幂等，先到的原因不被覆盖） |
| WebSocket 压缩（`--ws-compress`，默认开） | 协商 RFC 7692 `permessage-deflate`（ContextTakeover；>128B 的消息压缩）；不支持扩展的浏览器/被 `--ws-compress=false` 关闭时自动明文二进制；对多路复用与 viewer 通道同样生效 |
| WS 握手/重连建连超时（10s） | 丢弃该 socket、清理 connectPromise、按断线处理并排退避重试 |
| Attach 等 Ack 超时（10s） | 结清 pending Promise、回到断开态并排退避重试；晚到 ack 不会重复 resolve/泄漏 pending |
| 半开连接（对端已消失，TCP 无 FIN） | 双向都能发现：客户端连续 3 个应用层心跳无 Pong（前台约 15s）主动断开；服务端用控制帧 ping（10s/10s/连续 2 次）判定，关闭连接后会话回 IDLE、`--timeout` 恢复生效（§2.6） |
| Attach 不存在的会话 | `'b'` 错误 → 视图显示"会话已销毁或不存在" |
| 同一连接重复 Attach 同一 sid | 幂等：直接返回 `'a'`（不产生第二次桥接） |
| 视图关闭（✕/弹窗关闭） | 发送 `'D'`，服务端释放通道；会话保留在服务端 |
| 页签销毁 | REST DELETE（既有），服务端向当前通道发 `'E' 0x02`，视图移除 |
| payload > 65535 | 帧编码层拒绝（输入/输出按 32KB 分块，不会触发） |

## 7. 测试计划

- **单元**：帧编解码（路由头 round-trip、连接级/会话级、长度越界）；
  `Session.Attach` 抢占（旧通道被关、owner 校验、状态不串）。
- **集成（httptest + coder/websocket）**：
  - 单 WS 连接并发附着 2~3 个 `cat` 会话，输入输出独立回显；
  - 第二个 WS 连接 Attach 同一会话 → 第一个连接收到 `'E' preempted`
    且状态回 IDLE，新连接收到 `'a'`；
  - WS 关闭 → 所有已附着会话回 IDLE；
  - Attach 已销毁会话 → `'b'`。
- **前端**：`vue-tsc` + `vite build`；人工验证页签切换（v-show 常驻）、
  延迟显示、抢占/断线弹窗。

## 8. 分步实施

1. `internal/terminal/protocol.go`：路由帧编解码 + 新类型常量；
2. `internal/session/session.go`：抢占（`attachEpoch` owner 机制）；
3. `internal/api/ws_handler.go`：单连接路由循环 + virtualConn；
4. 服务端测试（§7）；
5. 前端：`multiplexer.ts` + `session-channel.ts`，`TerminalPane` 适配；
6. 文档与冒烟验证。