# 只读观看(watch)设计

为什么:一个会话同时只有一个附着者(`Session.Attach` 抢占语义),把带会话 id
的普通链接发给别人等于"接管",会把人踢下线。这里给"只看不接管"一条独立通道,
做成浏览器里开箱即用的分享。

## 1. 约束

- attach 独占,且会改变 PTY 尺寸(客户端 fit 会发 resize)—— 观看绝不能走 attach。
- 屏幕镜像是 Read-only 的旁路:`GET /ws?session_id=<id>&mode=mirror`,不写 PTY、
  不占用 attach、不保持会话存活,可多客户端同时订阅。
- 镜像帧(`MirrorDiff`)只携带**纯文本行** + 光标 + 尺寸,没有 SGR 颜色、图形和
  滚动历史。

## 2. 交互

- 顶栏"分享"按钮(仅在有活动会话时出现)→ ShareModal。
- 弹窗只有一条**只读观看链接** `#/watch/<session-id>`(可交互链接会抢占,
  本版本不提供),附隐私提示:链接即能力,画面可能含密钥。
- 观看页是独立路由,没有 TabBar/会话清单/status 轮询:顶部一条只读状态栏
  (只读徽标、标题、连接状态、终端尺寸、复制链接、打开我的终端),下面是终端。
- 浏览器不发 `ResizeTerminal`;窗口变化只缩放本地字号(整屏始终可见)。
- 状态机:`connecting → live`;断线 `reconnecting`(指数退避 0.5s→5s,重连后
  服务端必发 full 帧);会话销毁/不存在 → `ended`/`invalid`;`--mirror=false`
  → `no-mirror`(用 `GET /screen` 的 503 判定,因为浏览器对 upgrade 后立即
  关闭的连接常只上报 1006,拿不到 1003)。

## 3. 实现要点

| 位置 | 作用 |
|---|---|
| `apps/web/src/components/ShareModal.vue` | 分享弹窗与链接复制 |
| `apps/web/src/components/WatchView.vue` | 观看页:WS + mirror 帧 + 只读 xterm + 状态机 |
| `apps/web/src/main.ts` | `#/watch/:sid` 路由;RouterView 按 fullPath 设 key(同组件换参重建) |
| `apps/web/src/utils/clipboard.ts` | `copyToClipboard` 返回成功与否,供"已复制"反馈 |
| `scripts/e2e/watch-share.mjs` | 分享链接/多观众/几何不变/结束态 |

渲染用绝对定位(`ESC[row;1H` + 清行),full 帧先清屏;字号按"容器 / 会话几何"
反推,只改本地 xterm 字号。

## 4. 安全边界

- 链接里只有 16 位会话 id,没有额外鉴权——与产品既有模型一致(id = 能力)。
- 页面已发 `Referrer-Policy: no-referrer`,分享链接不会经 referer 外泄。
- 观众不能输入、不能改尺寸、不能结束会话;但能读到屏幕上的全部内容。

## 5. 限制与下一步(v2)

v1 复用镜像,因此**没有颜色/图形/滚动历史**,适合日志、构建、命令输出;看
vim/htop 会掉色。v2 计划在会话层加 viewer 扇出(重放尾部 + 实时 PTY 字节,
不接输入、不占 attach),观众所见与驱动者一致;届时 WatchView 只替换数据源,
交互不变。
