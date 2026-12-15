# 只读观看(watch)设计

> 状态：**已实现**（A：顶栏分享入口 + 只读观看页；B：`mode=viewer` 全保真
> 扇出、几何随驱动者 resize 广播、销毁/自然退出终态；2026-12-03）

为什么:一个会话同时只有一个附着者(`Session.Attach` 抢占语义),把带会话 id
的普通链接发给别人等于"接管",会把人踢下线。这里给"只看不接管"一条独立通道,
做成浏览器里开箱即用的分享。

## 1. 两条只读通道

| 通道 | URL | 数据 | 用途 |
|---|---|---|---|
| 屏幕镜像 | `GET /ws?session_id=…&mode=mirror` | 脏行差分(JSON),纯文本 | agent 读屏(`gotty monitor` / `/screen`) |
| 观看通道 | `GET /ws?session_id=…&mode=viewer` | 原始 PTY 字节 + 重放尾部 | 浏览器观看页(全保真) |

观看通道是 v2 的主角:它与 attach 收到**同一份字节**(颜色、光标、图片协议都在),
但**不是 attach** —— 不写 PTY、不改变尺寸、不参与抢占、不刷新 `lastTouched`
(观看不会让空闲会话续命)。

## 2. 约束

- attach 独占且会改变 PTY 尺寸(客户端 fit 发 resize),观看绝不能走 attach。
- 屏幕镜像只有纯文本,适合 agent,不适合人看(vim/htop 掉色)。
- 会话必须能从"现在开始"和"已经画好的屏幕"两个方向恢复画面。

## 3. 交互

- 顶栏"分享"按钮(仅在有活动会话时出现)→ ShareModal。
- 弹窗只有一条**只读观看链接** `#/watch/<session-id>`(可交互链接会抢占,
  本版本不提供),附隐私提示:链接即能力,画面可能含密钥。
- 观看页是独立路由,没有 TabBar/会话清单/status 轮询:顶部一条只读状态栏
  (只读徽标、标题、连接状态、终端尺寸、复制链接(图标按钮,Copy/Check)、打开我的终端),下面是终端。
- 观看页主题跟随源页面:附着页面在附着/重连和每次切换主题时发 `'T'` Theme
  帧(当前生效的 `dark`/`light`),服务端存到会话并广播给所有 viewer;新观众
  在 init 握手(标题→几何→主题→重放)中拿到。观看页只临时覆盖本地渲染,
  不写观众 localStorage,离开观看页恢复观众自己的主题偏好。
- 浏览器不发 `ResizeTerminal`;窗口变化只缩放本地字号(整屏始终可见)。
- 状态机:`connecting → live`;断线 `reconnecting`(指数退避 0.5s→5s,重连后
  重新走 init + 重放);**会话销毁或进程自行退出 → `ended`**(服务端分别以
  1001 "session destroyed" / "session exited" 关闭);会话不存在(404)→
  `invalid`;探测失败(断网/服务重启中)只重试,不判终态(复用
  `probeSession` 三态)。

## 4. 实现

### 4.1 服务端扇出(`internal/session`)

- `pumpChunk` 在 `outMu` 内把每个 chunk 追加进 ring/镜像的同时,非阻塞地发给
  所有 `viewers`;`startSeq` 之后注册的 chunk 才会推送,保证"重放过的字节不再
  重复发"。
- 每个 viewer 一个 64 chunk 缓冲;缓冲满即丢弃该 viewer(客户端重连后拿新的
  重放快照),绝不让慢速观众阻塞唯一的 PTY pump。
- `Session.ServeViewer` 写入顺序:标题 → 几何(`'G'`)→ 主题(`'T'`,有则发)
  → 重放尾部 → replay-done → 实时字节;注册与快照在同一把锁内完成,无重复/丢失。
- 驱动页面主题变化经附着通道的 `'T'` 帧进入 `Session.SetViewerTheme`,与几何
  一样向所有 viewer 广播;只影响观看页渲染,不写 PTY。
- 驱动者 resize(`Session.Resize` 或 attach 的 `ResizeTerminal`)走
  `resizeTerminal`:PTY → 镜像网格 → **向所有 viewer 广播新的 `'G'` 帧**;
  观看页随之重排,不会停留在旧几何。
- 观看通道**不做 attach 时的 SIGWINCH 抖动**:观看者不得扰动驱动者。代价是
  若节目屏幕来自重放尾部之外的历史(比如 vim 很久之前的整屏绘制),可能显示
  不完整,等下一次重绘收敛。

### 4.2 HTTP 层(`internal/api/viewer_ws.go`)

`mode=viewer` 在进入多路复用之前分流,避免误走 `Attach`;沿用 keepalive 探测
半开连接,用只读 reader 发现客户端离开。

### 4.3 前端

| 位置 | 作用 |
|---|---|
| `apps/web/src/components/ShareModal.vue` | 分享弹窗与链接复制 |
| `apps/web/src/components/WatchView.vue` | 观看页:WS 帧分发 + 状态机 + 字号自适应 |
| `apps/web/src/components/Terminal.vue` | `mode="watch"`:复用主题/WebGL/图片 addon,但 `disableStdin`、不挂剪贴板 addon(避免被观看程序写观众剪贴板)、不自动 fit;`fitToGeometry()` 只改本地字号与几何 |
| `apps/web/src/utils/theme.ts` | `applyThemeOverride` / `clearThemeOverride`:观看页临时覆盖主题但不改 localStorage;覆盖期间忽略系统主题变化 |
| `apps/web/src/main.ts` | `#/watch/:sid` 路由;RouterView 按 fullPath 设 key(同组件换参重建) |
| `apps/web/src/utils/clipboard.ts` | `copyToClipboard` 返回成功与否,供"已复制"反馈 |

`ViewerGeometry` 帧让观看页把本地终端调到会话几何;窗口大小变化只重算字号。

## 5. 安全边界

- 链接里只有 16 位会话 id,没有额外鉴权——与产品既有模型一致(id = 能力)。
- 页面已发 `Referrer-Policy: no-referrer`,分享链接不会经 referer 外泄。
- 观众不能输入、不能改尺寸、不能结束会话;但能读到屏幕上的全部内容。
- 观看页不加载 OSC 52 剪贴板 addon:被观看的程序不能写观众的剪贴板。

## 6. 测试

- `internal/session/viewer_test.go`:重放+实时、不抢占/不改尺寸/不写 PTY、
  慢观众被丢弃。
- `internal/api/viewer_ws_test.go`:`--mirror=false` 下仍可用、原始 SGR 字节、
  与 attach 共存不抢占。
- `scripts/e2e/watch-share.mjs`:分享链接、双观众、ANSI 颜色渲染、观众改视口
  不改会话几何、销毁后结束态。
- 主题同步:session 级 `TestViewerReceivesThemeInitAndUpdate` 与 API 级
  `TestViewerThemeSyncsFromDriver`(广播 + 后加入观众 init 带主题)。
