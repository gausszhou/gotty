# 优化 14：移动端展示与交互 —— 竖屏完整可用、触控补键与键盘避让

> 状态：**已实施（2026-12-19）**；自动化 `scripts/e2e/mobile-ui.mjs` 通过
> Chrome 移动视口 + 触控模拟；**iOS Safari / Android Chrome 真机手工项未验证**
> （当前环境没有真机，见 §5.2）。
>
> 背景：网页端此前只有「PC 版缩小」——`index.html` 没有 viewport meta，页面锁死
> `100vh`，顶栏/按钮都是 26–30px 鼠标尺寸，页签排序靠 HTML5 拖拽，观看页在
> 窄屏上为整屏可见把字号缩到 6px 再被裁剪。手机竖屏因此既看不清也难以输入。
> 本项以「手机浏览器竖屏（360–430 CSS px）下完整功能可用」为目标补齐。

## 1. 目标与判定

- **主场景**：手机浏览器竖屏下的查看、输入与管理（页签、设置、分享、端口映射）；
  平板/横屏手机顺带适配；外接键盘可用；不做独立 m 站或原生 App。
- **触发规则**（§2 问题 12）：布局密度看宽度 `@media (max-width: 640px)`；触控
  尺寸看指针能力 `@media (pointer: coarse)`；不设全局 mobile 开关、不做 UA 检测；
  行为按事件判断——xterm 聚焦显示按键栏，触屏手势走 touch 事件，鼠标路径不变。
- **终端几何**：沿用「按容器 fit、PTY 跟随客户端尺寸」（`ResizeTerminal`）。
  390px 竖屏、14px 等宽约 46 列；横屏约 90+ 列。不引入缩放/平移或保持几何模式。

## 2. 决策记录（逐题确认的 15 项）

1. 手机浏览器竖屏完整功能；平板/横屏顺带兼容。
2. 终端按容器 fit，PTY 随手机尺寸变化；竖屏 TUIs 由用户自行横屏。
3. 设置抽屉新增终端字号：12 / 14 / 16px，默认 14，localStorage
   `gotty.fontSize`，写 `--term-font-size`；保存后立即作用于所有终端（`watch`
   页作为 fit 起始字号）。这是唯一的跨端可见变化。
4. 软键盘避让：`viewport-fit=cover, interactive-widget=resizes-content`；
   `--app-h` 由 `utils/viewport.ts` 监听 `visualViewport` 写入（触控设备，约
   100ms 防抖，页面缩放 `scale != 1` 时跳过）；`data-kb` 时底部安全区归零；
   键盘判定用同一宽度下的基线高度（`height < 基线 - 150px`），这样 Android
   的 `resizes-content` 让布局视口与 visualViewport 同时收缩时也能置位；
   `100dvh` 兜底；不禁用浏览器页面缩放。
5. 触控按键栏 `MobileKeyBar.vue`：`Esc / Tab / Ctrl（粘滞）/ Alt（粘滞）/
   ← ↑ ↓ → / 复制（有选区时）/ 粘贴`；单行横向滚动、仅终端聚焦或有选区时显示
   （`hasSelection` 例外是为了长按选字不聚焦时也能复制）；按下按钮不抢焦点；
   `Ctrl/Alt` 作用于下一个输入后自动复位；方向键遵循 DECCKM（应用光标模式）。
6. 触屏手势：无鼠标模式保留 xterm 自带单指滚动（不加惯性）；长按 500ms 进入
   选择、拖动选字、抬起保留选区；双击选词；点别处取消选区。鼠标模式 TUI
   保持现状（点击=左键），列为已知限制。
7. 粘贴：安全上下文且权限可用时 `navigator.clipboard.readText()` → `term.paste`；
   非安全上下文（局域网默认 http）或读取被拒时弹出兜底输入框（原生 textarea
   长按粘贴后点「插入」）；粘贴事件携带图片文件则复用图片上传路径。
8. 顶栏：窄屏或粗指针下高度 40px、图标命中区 40×40；延迟文字收为分级色点
   （仍可点击打开网络信息弹窗）；保留 `＋ / 分享 / 网络 / 设置` 图标；页签最小
   宽 100px；页签关闭按钮同样 40px；桌面 30px / 26px 不变。
9. 触屏页签排序：长按 500ms 弹出菜单 `← 左移 / 右移 → / 销毁会话`（写入
   `gotty.tabOrder`）；桌面 HTML5 拖拽保持原样。
10. 四个浮层：抽屉/粘贴弹窗高度跟随 `--app-h`，底部/左右安全区；
    触控按钮 ≥40px、命中区放大；窄屏输入框 16px 防 iOS 聚焦放大；端口映射在
    ≤640px 由 4 列表格变每规则一张网格卡片（名称+状态 / 监听→目标 / 操作），
    编辑态字段竖排、两个端口框并排铺满；工具栏纵向堆叠；分享与网络信息弹窗
    适配安全区、贴边与放大按钮。
11. 观看页：≤640px 按宽度适配、字号下限 8px；放不下的部分由 `.watch-terminal`
    双轴滚动查看，不再为塞进高度缩字或裁剪；观看条隐藏「只读」徽标与尺寸，
    保留状态点/标题/状态/复制/「打开我的终端」；触控目标 40px；不做按键栏与
    选择手势。
12. 判定规则见 §1。
13. 安全区：`--safe-top/right/bottom/left` 映射 `env(safe-area-inset-*)`，底边在
    键盘弹出时归零；不锁方向、不做横屏引导；旋转由 `resize`、`visualViewport`
    与 ResizeObserver 重算；不引入 PWA/全屏能力。
14. 验收：`scripts/e2e/mobile-ui.mjs`（CDP 移动视口 + 触控模拟）+ 桌面回归断言；
    真机手工清单见 §5.2；不新增测试框架，不接 CI。
15. 非目标：PWA/离线/原生 App、横屏引导、锁定方向、手势切页签、触控拖拽排序、
    鼠标模式 TUI 拖动转滚轮、改服务端协议/API、新增测试框架。

## 3. 实施映射

| 文件 | 改动 |
|---|---|
| `apps/web/index.html` | viewport meta：`width=device-width, initial-scale=1, viewport-fit=cover, interactive-widget=resizes-content` |
| `apps/web/src/utils/viewport.ts` | 新增。触控设备上把 `visualViewport.height` 防抖写入 `--app-h`；键盘打开写 `html[data-kb]`；派发一次 `resize` 通知 xterm 与观看页 |
| `apps/web/src/utils/fontSize.ts` | 新增。字号偏好 `gotty.fontSize`、`--term-font-size`、广播/订阅 |
| `apps/web/src/main.ts` | 启动时应用字号偏好、安装视口高度监听 |
| `apps/web/src/style/index.css` | `--tap-min / --tap-lg / --btn-h / --input-font-size / --safe-* / --z-*` token；窄屏/粗指针媒体查询放大控件与输入框 16px；`html[data-kb]` 底边安全区归零；抽屉底部安全区与换行 |
| `apps/web/src/App.vue` | `.app` 使用 `var(--app-h, 100dvh)`、安全区内边距；字号偏好状态与保存回调 |
| `apps/web/src/components/SettingsDrawer.vue` | 新增「终端字号」三段选项（12/14/16px）；触控尺寸放大 |
| `apps/web/src/components/Terminal.vue` | 输入管线改为内部订阅表 + 粘滞修饰键变换；`sendKey/pasteText/getSelectionText/clearSelection/pasteImages`；触屏长按选择/双击选词/点别处取消；ResizeObserver fit；字号变化更新并 fit；观看页窄屏 fit 算法与容器铺开；选区变化上报 |
| `apps/web/src/components/TerminalPane.vue` | 新增 `.pane-body`（保持半字符内边距只在终端区）；焦点/指针状态、按键栏挂载与动作、粘贴兜底弹窗（窗级 Esc、Tab 焦点陷阱、关闭归还焦点，按钮复用全局 `.primary-btn/.secondary-btn`）、复制反馈、ResizeObserver 配合、触控尺寸样式 |
| `apps/web/src/components/MobileKeyBar.vue` | 新增触控按键栏组件（单行横向滚动、40px 目标、粘滞键点亮态） |
| `apps/web/src/components/TabBar.vue` | 延迟文字改为色点（窄屏/粗指针）、40px 图标与关闭按钮、页签紧凑（最小 100px）；触屏长按菜单（Teleport 到 body）与排序/销毁；桌面拖拽保留 |
| `apps/web/src/components/PortForwardingDrawer.vue` | 粗指针按钮/输入 40px；≤640px 表格→网格卡片、工具栏堆叠、编辑态竖排输入、底部动作条安全区 |
| `apps/web/src/components/SideDrawer.vue` | 抽屉高度跟随 `--app-h`、左右安全区内边距 |
| `apps/web/src/components/ShareModal.vue` | 遮罩安全区 padding、窄屏贴边、按钮/输入触控尺寸 |
| `apps/web/src/components/NetworkInfoModal.vue` | 遮罩安全区 padding、关闭按钮 40px、窄屏内边距 |
| `apps/web/src/components/WatchView.vue` | 窄屏隐藏徽标/尺寸、观看条 40px 按钮、`.watch-terminal` 双向滚动；捕获阶段屏蔽 xterm 对 touch 的拦截以允许原生平移；窄屏媒体变化触发重 fit |
| `apps/web/src/utils/i18n.ts` | 新增按键栏、粘贴弹窗、字号、页签菜单的中英文案 |
| `scripts/e2e/mobile-ui.mjs` | 新增移动端 e2e（见 §5.1） |
| `scripts/e2e/side-drawer.mjs` | 设置抽屉段数断言更新为 4 段（新增终端字号） |

### 3.1 几个实现要点

- **选择坐标**：`cellFromClient` 用 `.xterm-screen` 实际尺寸换算列/行，再叠
  `term.buffer.active.viewportY` 得到 buffer 行号，交给公开 API `term.select`；
  选词用 `IBufferLine.getCell` 逐格扫描（按单元格而非字符串下标，CJK 宽字符
  选区不漂移）。
- **按键栏与通道门控**：`dispatchInput` 把修饰键变换后的字节发给会话通道注册的
  `onInput` 回调，复用现有重放门控；`Alt` 前缀 ESC，`Ctrl` 把单字符映射为控制
  码（`Ctrl+c` → 0x03 等），多字符 IME 提交不套 Ctrl。
- **按键栏焦点**：按钮上 `pointerdown.prevent` 保持 xterm 的 textarea 焦点，
  否则 iOS 会收起软键盘。
- **粘贴兜底**：`navigator.clipboard.readText` 仅在安全上下文可用；局域网 http
  下直接弹输入框，不伪装成功。弹窗的 Esc 走窗级捕获、Tab 限制在弹窗控件内、
  取消/关窗把焦点归还打开前的元素；弹窗内原生粘贴若带图片文件，直接转入
  `POST /api/sessions/{id}/paste-image` 既有链路。
- **偏好跨标签页同步**：字号写入 localStorage 后，其它标签页（例如开着的观看页）
  通过 `storage` 事件同步 `--term-font-size` 并重算 watch fit。
- **观看页铺开**：窄屏 `fitToGeometry` 只按宽度求字号（下限 8px），先把
  `.terminal-container` 按栅格实际尺寸铺开再让外层 `overflow:auto` 滚动；
  下一次 fit 量外层容器而不是被铺开的 host，避免尺寸自我参考。

## 4. 设计取舍与已知限制

- **鼠标模式 TUI**（vim `mouse=a`、tmux `mouse on`）：xterm 5.5 在鼠标上报
  开启时不处理 touch 事件，保留「点击=左键」；没有把单指拖动翻译成滚轮，
  滚动/翻页由程序内快捷键或外接键盘完成。
- **触屏拖拽排序**被长按菜单替代：触屏拖动与页签栏横向滚动、页签点击竞争，
  长按菜单的按钮更大，也能顺手完成「销毁会话」。
- **无惯性滚动**：沿用 xterm 自带的 touch 滚动实现。
- **键盘弹出高度**：iOS 上依赖 `visualViewport` + 100ms 防抖；iOS Safari 的
  真实软键盘行为无法由 Chrome 模拟，需真机确认（§5.2）。
- **抽屉滑入动画期间**（200ms）按钮仍在位移，测试在打开后等待动画结束再点按。
- 获取剪贴板/复制在非安全上下文走 `execCommand` 兜底；粘贴走手工输入框。

## 5. 验收

### 5.1 自动化（已通过）

命令与前置见 `scripts/e2e/mobile-ui.mjs` 文件头（隔离的 forwards / sessions /
title 文件运行 `gotty serve`，Chrome 以 `--remote-debugging-port=9222` 启动）。
同一 CDP 会话内启用 `Emulation.setDeviceMetricsOverride(390×844, mobile:true)`
与 `setTouchEmulationEnabled`，`Input.dispatchTouchEvent` 模拟触控，断言 66 项：

- 视口 meta、粗指针、`--app-h`、40px 顶栏与图标、延迟文字→色点、无横向溢出；
- 按键栏按键齐备与 40px 命中区；长按页签 → 菜单 → 右移持久化；
- 长按选字 → 复制按钮 → 剪贴板 `ALPHA BETA` → 点别处取消；双击选词 `GAMMA`；
- Esc/Tab/↑ 字节、Ctrl 粘滞 + 软键盘 c → `03`、Alt 粘滞 + x → `1b 78`；
- 禁用 `clipboard.readText` 模拟非安全上下文 → 粘贴弹窗 → 连续 Tab 不逃逸、
  Esc 关窗归还终端焦点 → 重新打开输入 `hi` → 终端收到 `68 69`；
- 设置抽屉：高度 844、四段、字号三项 → 选 16px → `gotty.fontSize=16`、
  `--term-font-size=16px`、格子宽变化并被终端 refit；
- 端口映射：表头隐藏/行变网格卡片、端口列跨两列铺满、工具栏逐行堆叠、
  无横向溢出、行按钮/关闭按钮 40px、编辑态两个端口框并排铺满、16px 输入框；
- 横屏 844×390：app 尺寸跟随、顶栏 40px；同宽高度从 844 骤降到 520 时
  `data-kb` 置位、`--app-h` 跟随，恢复后清除（模拟 Android 软键盘收缩）；
- 观看页（120×40 会话）：窄屏容器 `overflow auto`、画面宽于容器可平移、
  徽标/尺寸隐藏、按钮 40px、页面无横向溢出；
- 桌面回归：清掉触控模拟、1280×720 后指针非 coarse、顶栏回到 30px、图标
  26px、不渲染按键栏。

另：`node scripts/e2e/side-drawer.mjs` 桌面抽屉 e2e 全部通过（设置抽屉段数断言
已同步 4 段）；Go 侧 `go build ./...`、`go test ./...` 通过（本项未改 Go 代码）。

### 5.2 真机手工清单（未验证，当前环境无真机）

在 iOS Safari 与 Android Chrome 各跑一遍：

1. 软键盘弹出时终端不被键盘遮挡，底部行与光标可见；收起后恢复全高。
2. 聚焦抽屉/粘贴弹窗内输入框时页面不缩放（16px 输入框）。
3. 长按终端选字不弹系统文本菜单；长按页签不弹系统上下文菜单；点别处能取消。
4. 按键栏「粘贴」在 `http://局域网IP:端口` 下弹出兜底输入框，系统长按粘贴可用。
5. 横屏刘海不遮挡顶栏/抽屉内容，Home 条不遮住按键栏。
6. 软键盘输入中文（IME 组合）与 Ctrl/Alt 粘滞键组合行为正常。
7. 触摸拖动查看观看页横向/纵向内容。

## 6. 非目标

不做 PWA / 离线缓存 / 添加到主屏、原生 App、横屏引导页、方向锁定、震动、
手势切页签、双指缩放/平移终端、触控拖拽页签、鼠标模式拖动转滚轮、TUI 内
鼠标拖拽手势、服务端 PTY/协议/API 变更；不新增测试框架，也不把浏览器 e2e
接入 CI。桌面端布局与外观保持不变（唯一跨端变化是设置里的终端字号选项）。
