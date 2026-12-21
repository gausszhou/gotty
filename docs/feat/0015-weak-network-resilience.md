# 优化 15：弱网韧性与 WebSocket 压缩 —— 轮询退避、断线自愈、退出即时清理与传输压缩

> 状态：**已实施（2026-12-21）**；对应提交 `d0444cf`（弱网 P0）、
> `2059c2e`（弱网 P1）、`c9a715e`（WebSocket 压缩）。
> 自动化：Go 单测 + `scripts/e2e/resilience.mjs`；曾发现的两处偏差已修复，见 §6。
>
> 背景：手机与弱网环境下，页面一次短暂断网或服务端重启就会让终端永久停在
> 「连接已断开」，除非用户手动点重连；进程自行退出后，页签与内容区要等
> status 轮询才消失，而全视图已附着时轮询又被拉长。同时终端输出是 ANSI
> 文本，逐帧重绘重复度高，未压缩的多路复用流量在慢链路上开销明显。

## 1. 目标与范围

- **断线自愈**：网络/服务端不可达时自动指数退避重连，不依赖 `--reconnect`；
  网络恢复或页面回到前台时立即补试；被抢占/已销毁不复活，避免抢占死循环。
- **不误判会话消失**：重连前探测三态（alive / gone / unreachable），只有服务端
  明确否认或探测确认不存在才判 gone；超时与网络错误归入 unreachable。
- **退出即时清理**：已附着会话的进程自行退出/被销毁时，经同一 WS 通道推送
  结束事件，前端立即移除页签与视图。
- **轮询节流与退避**：status 轮询在失败时退避，在全清单都有已连接常驻视图时
  自适应拉长到约 15s，页面隐藏时暂停。
- **传输压缩**：浏览器 WebSocket 默认协商 RFC 7692 `permessage-deflate`，可用
  `--ws-compress=false` 关闭。

## 2. 规格

### 2.1 status 轮询与 REST 超时

- 正常周期 2s；**当清单非空且每个条目都有已打开的常驻视图且连接状态为已连接**
  时，放宽到 15s（进程退出由 WS `'E' EventExited` 即时通知，空闲淘汰只作用于
  未附着会话）。
- 连续失败退避档位约 2s → 4s → 8s → 15s → 30s，叠加 ±20% 抖动；成功后清零。
  `document.hidden` 时暂停轮询，`online`/`visibilitychange` 可见时立即补一次并
  复位；`focus` 仅在数据超过 10s 时刷新；单飞（同一时刻最多一轮在途请求，
  手动刷新在途时排队补跑一次）。
- REST 请求默认超时 10s；`status` 单轮 8s；删除 8s；页面标题 5s；图片粘贴
  120s（体积可达 20 MiB，不套用短超时）。
- 超时与网络错误**不是** `APIError`：探测/重建据此区分「服务端明确拒绝」（gone）
  与「没问到服务端」（unreachable）。

### 2.2 WebSocket 自动重连与退避

- 握手/重连建连 10s 超时：超时丢弃该 socket、清理 `connectPromise`、走断线路径
  并排退避重试；Attach 发出后等 `AttachOK`/`AttachErr` 10s 超时，结清 pending
  Promise、进入断开态并退避（晚到 ack 不重复 resolve/泄漏 pending）。
- 自动重连固定退避：约 0.5s 起、翻倍、上限 30s、±20% 抖动；`AttachOK` 成功后
  清零；即使服务端未开 `--reconnect`（历史 `'5' SetReconnect` 不再作为授权）
  也自动重试。
- 重连前会话探测三态（见 `docs/design/ws-multiplex.md` §2.5）：alive 重置终端后
  重附着；gone 摘除通道并 `onGone`；unreachable 保持断开态并退避。
- `online` 或 `visibilitychange` 变为可见时，断开中的通道立即补一次重试并复位
  退避（首次附着阶段的 `TerminalPane` 重试同样适用）。
- 被抢占（`'E' 0x01` / close 1013）不自动重连、不在整条 WS 重开时 reattach，
  保留手动「重新连接」按钮；已销毁/已退出/AttachErr/probe gone 从通道表摘除并
  unregister，不复活。
- 服务端仍发送历史 `'5' SetReconnect` 帧以兼容旧客户端，新前端消费但不授权。

### 2.3 进程退出即时清理

- 新增 `'E'` 载荷 `EventExited = 0x03`：会话进程自行退出时，服务端在同一 WS
  通道发送该事件；`EventDestroyed = 0x02` 仍用于 REST 销毁/空闲淘汰销毁。
- 前端收到 `0x02`/`0x03` 后从通道表摘除并 unregister，立即移除清单条目、页签与
  视图（不等待下一次 status 轮询），不再自动重连；`EventExited` 与抢占
  `EventPreempted`/销毁 `EventDestroyed` 一样是终态。
- 自然退出与并发 `Destroy()` 的竞态：`CloseWithReason` 幂等，先到达的原因不被
  覆盖；自然退出后 `Destroy()` 即使因 `Attach` 已清空 `s.conn` 来不及通知，
  `handleAttach` 结束时也会按会话状态补发 `EventDestroyed`，保证客户端至少收到
  `0x02`/`0x03` 之一。
- `Attach` 桥接因 `ErrTerminalClosed` 返回时视为自然退出（PTY `read` 得到 EIO 可能
  早于 `proc.Wait()` 关闭 `Exited` 标志），避免该窗口漏发 `EventExited`。

### 2.4 WebSocket 压缩

- 新增选项 `--ws-compress`（`GOTTY_WS_COMPRESS`，默认 `true`）：服务端在对
  `/ws` 的 `Accept` 中设置 RFC 7692 `permessage-deflate` ContextTakeover
  （>128B 消息压缩，保留 32 KiB 滑动窗口以适配 TUI 整屏重绘）；对多路复用、
  viewer 与 monitor 通道同样生效。
- 客户端未提供扩展（如 Safari）或 `--ws-compress=false` 时自动回退为未压缩
  二进制帧，客户端无需分支处理。
- 关闭压缩的用途：节省服务端 CPU。

## 3. 实施映射

| 文件 | 改动 |
|---|---|
| `internal/api/options.go` | 新增 `WSCompress`（`--ws-compress`，默认 true） |
| `internal/api/ws_handler.go` | 按选项设置 `AcceptOptions.CompressionMode`；Attach 结束按状态/错误补发终态事件；`virtualConn.CloseWithReason` 支持 `EventExited` |
| `internal/terminal/protocol.go` | 新增 `EventExited = 0x03` |
| `apps/web/src/utils/backoff.ts` | 新增。指数退避与抖动工具（`backoffDelay` / `jitterDelay`） |
| `apps/web/src/utils/api.ts` | `fetchJSON` 统一超时/外部取消；`checkSessions` 传 signal；`destroySession`/`getPageTitle`/`pasteImages` 超时覆盖 |
| `apps/web/src/utils/multiplexer.ts` | WS 握手超时、连接失败统一 teardown、`settlePendingAttach` |
| `apps/web/src/utils/session-channel.ts` | 断线自动退避重连、`online`/可见性唤醒、Attach 超时、终态摘除与重连抑制 |
| `apps/web/src/utils/ws.ts` | `EVENT_EXITED = 0x03` |
| `apps/web/src/components/TerminalPane.vue` | 首次附着退避重试与唤醒；终态 `gone` 事件上报 |
| `apps/web/src/App.vue` | 轮询失败退避、可见性暂停/恢复、单飞与手动排队、自适应 15s、`onSessionGone` 立即清理 |
| `internal/api/ws_compress_test.go` | 压缩协商与端到端输出测试（新增） |
| `internal/api/handlers_test.go` | 自然退出发 `EventExited`、竞态补发事件测试 |
| `scripts/e2e/resilience.mjs` | 弱网重连/退出清理 e2e 预期同步 |

## 4. 验收

- `go test ./...`：覆盖压缩协商开关、压缩通道回显、自然退出发 `0x03`、
  `attachEndEvent` 在 exited/destroyed 竞态下返回有效事件、存活会话不误发事件。
- `pnpm --filter gotty-frontend build` 通过；`scripts/e2e/resilience.mjs` 按新
  预期验证断线恢复与退出清理。
- 手工/浏览器验证：`--ws-compress=false` 时响应无 `Sec-WebSocket-Extensions:
  permessage-deflate`；Safari 等不支持扩展的客户端仍可建连。

## 5. 非目标

不做离线消息队列/服务端缓存待发输出、不做每会话独立压缩开关、不改
`--reconnect/--reconnect-time` 的服务端发送语义（仅保留兼容帧）、不引入新的
WebSocket 子协议或数据格式、不为压缩增加客户端可配置级别。

## 6. 已修复偏差（2026-12-21）

- `App.vue` 的 `onConn()` 现在在连接状态变化时调用 `reschedulePoll()`：视图断开
  后立即从 15s 档回到 2s 档，不再等 15s 定时器自然到期。
- `SessionChannel.wakeReconnect()` 改为只要存在待执行的退避重试定时器就立即
  唤醒（覆盖首次建连失败、尚未发出 Attach 的通道），同时不会在首次握手/附着
  进行中插队造成重复 Attach。
