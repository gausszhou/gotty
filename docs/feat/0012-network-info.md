# 优化 12：网络信息 —— 延迟徽标可点击 + 网络详情弹窗

> 状态：**已实施（2026-12-14）**；实施记录见 §6。
>
> 背景：顶部栏只有一个延迟徽标（`net-status`，按 RTT 分级上色），除了
> "现在多少毫秒"没有任何可展开的信息；用户想看抖动、上下行速度与流量时
> 无处可查。本提案把徽标变成入口：默认仍只展示延迟，点击后弹出网络信息
> 弹窗，集中展示**延迟 / 抖动 / 上下行速度 / 上下行流量**。

## 1. 现状盘点

| 项 | 现状 | 缺口 |
|---|---|---|
| 延迟展示 | 顶部栏 `net-status`，连接级 RTT，5s 心跳刷新，颜色分级（<30 / 30–100 / ≥100ms） | 不可点击，无详情 |
| RTT 来源 | `utils/multiplexer.ts` 的连接级 Ping/Pong（整页一条 WebSocket） | 只有最近一次值，不留样本 |
| 吞吐 | 没有统计 | 无速度、无累计流量 |
| 抖动 | 没有 | 无定义、无展示 |

## 2. 设计

### 2.1 数据口径（全部在连接级）

整页只有**一条** WebSocket（`docs/design/ws-multiplex.md`），因此统计也按
连接级做，不按会话拆：

- **延迟**：沿用连接级 Ping/Pong 的 RTT（默认 5s 一次）。
- **抖动**：最近 20 个 RTT 样本中，**相邻样本差值的绝对值的平均**（四舍五入）；
  样本不足 2 个时为 `—`。选择"相邻差值的平均"而不是 RFC 3550 的
  transit-time 递推：我们只有 RTT、没有单向时延，相邻差值的平均是最能
  自解释且对称的估计，口径写进弹窗提示。
- **流量**：在 `send()` 与 `onmessage` 处累计**应用层帧字节**（路由头 +
  载荷）。不含 TCP/IP 头、不含 WebSocket 握手，也不含 TLS 记录层开销。
  累计值自页面打开起算，重连不清零。
- **速度**：`RateMeter` 用最近约 2s 的滑动窗口，对累计字节数取两端差值
  （250ms 采样）。窗口内不足 2 个样本时显示 `—`，与"确实 0 B/s"区分开。

### 2.2 采样周期

- 平时：沿用 5s 心跳（保活 + RTT 展示），不额外产生流量。
- **弹窗打开期间**：`multiplexer.setProbeInterval(1000)` 把 RTT 采样加快到 1s，
  否则抖动要等半分钟才有可读样本；关闭弹窗恢复 5s。
- 断线时清空 RTT 样本（旧连接的抖动没有意义），累计字节数保留。
- 半开检测逻辑（`PONG_MISS_LIMIT`）不变：仍按"发出但未回应"的心跳计数。

### 2.3 UI

- 顶部栏延迟徽标由 `<div>` 改为 `<button>`（视觉不变：等宽字体、颜色分级、
  2px 8px 内边距；新增悬停背景），`title` 提示可点击。
- 点击打开 `NetworkInfoModal.vue`（Teleport + 遮罩，与分享弹窗同一套交互：
  点遮罩 / Esc / ✕ 关闭，挂载即打开，`v-if` 控制生命周期）。
- 弹窗内容（2 列网格，6 项）：延迟、抖动、上行速度、下行速度、上行流量、
  下行流量；头部有连接状态点（已连接 / 未连接）。
- 提示文案固定写明口径：只含应用层字节、速度取最近约 2 秒、抖动为相邻
  RTT 差值的平均。
- 中英文案同步（`i18n.ts` 的 `net.*` 一组）。

### 2.4 范围外

1. **按会话拆分的吞吐**：一条连接承载所有会话，拆分会把同一段链路重复计算。
2. **服务端侧统计**（PTY 输出字节等）：那是"程序产出了多少"，不是"网络质量"。
3. **历史曲线 / 图表**：弹窗只给当前值与窗口均值。
4. **主动测速**（大流量探测）：会污染用户带宽，不做；只被动统计与心跳探测。
5. **TCP/IP 头、TLS 记录层、WebSocket 压缩后体积**：拿不到真实链路字节，
   文档明确只报应用层。

## 3. API / 组件契约

| 名称 | 位置 | 说明 |
|---|---|---|
| `NetworkSnapshot` | `utils/network.ts` | `{connected, latencyMs, jitterMs, bytesIn, bytesOut, samples}` |
| `multiplexer.networkSnapshot()` | `utils/multiplexer.ts` | 读取当前快照；断开时 latency/jitter 为 `null` |
| `multiplexer.setProbeInterval(ms \| null)` | 同上 | 弹窗打开 1000ms / 关闭恢复默认 |
| `meanAbsDelta(samples)` | `utils/network.ts` | 抖动口径（纯函数） |
| `RateMeter` | `utils/network.ts` | 2s 滑动窗口速率计 |
| `formatMs / formatBytes / formatSpeed` | `utils/network.ts` | 展示格式化（`—` 表示无样本） |

## 4. 涉及文件

| 文件 | 改动 |
|---|---|
| `apps/web/src/utils/network.ts`（新） | 快照类型、抖动口径、格式化、滑动窗口速率 |
| `apps/web/src/utils/multiplexer.ts` | 收发字节计数、RTT 样本（最近 20）、`networkSnapshot`、`setProbeInterval`、断线清样本 |
| `apps/web/src/components/NetworkInfoModal.vue`（新） | 网络信息弹窗（6 项指标 + 状态 + 口径提示） |
| `apps/web/src/components/TabBar.vue` | 延迟徽标改按钮，新增 `network` 事件与悬停样式 |
| `apps/web/src/App.vue` | `networkOpen` 状态，挂载弹窗 |
| `apps/web/src/utils/i18n.ts` | `net.*` 中英文案；`tab.latency` 提示改"点击查看详情" |
| `scripts/e2e/network-info.mjs`（新） | 浏览器级 e2e（徽标 → 弹窗 → 六项 → 格式 → 关闭） |

## 5. 测试与验收

- `vue-tsc --noEmit`、`pnpm --filter gotty-frontend build`、`go build ./...`、
  `go test ./...`。
- `scripts/e2e/network-info.mjs`（真实 Chrome + CDP）：
  - S0 延迟徽标是 `<button>`、文案 `<n>ms`、带 title 与分级 class；点击弹窗；
  - S1 六项齐全且非空；
  - S2 弹窗打开后 1s 探测使抖动在数秒内变成 `<n> ms`；
  - S3 速度/流量单位格式合法，关闭按钮收起弹窗。
- 回归：`scripts/e2e/watch-share.mjs`（顶栏按钮与分享入口）S0–S5 全过。
- CI 的 shell e2e（agent-api / skill-smoke / port-forwarding）不涉及前端。

## 6. 实施记录（2026-12-14）

- 分支：`feat/network-info`；上述设计按原样落地，未改动服务端协议。
- 实测（本机 headless Chrome）：延迟 0–16ms、抖动 2–15ms、速度约 19 B/s
  （空闲时基本只有心跳）、流量与帧数一致；断开时状态点变红、延迟/抖动显示 `—`。
- 已知取舍：本机回环下抖动能到 15ms，主要是浏览器定时器调度噪声——口径
  本身包含采样调度抖动，真机上它远小于网络抖动；如需剔除可在后续把
  采样时刻与 RTT 分开记录（当前不做）。
