# 优化 13：粘贴图片 —— 上传到服务端后注入绝对路径

> 状态：**已实施（2026-12-15）**；实施记录见 §6。
>
> 背景：GoTTY 的网页终端只支持粘贴文本，剪贴板里只有截图时 Ctrl+V
> 什么也不会发生。opencode 等 TUI 已经接受"粘贴本机图片路径"来附加图片：
> 只要把服务端已有的图片绝对路径作为一个 paste 送进 PTY，TUI 会自己读取
> 文件并转成图片附件。本提案利用这条已有约定，补上浏览器截图 → 服务端
> 临时文件 → 路径注入的整条链路。

## 1. 现状盘点

| 项 | 现状 | 缺口 |
|---|---|---|
| 浏览器粘贴 | xterm 原生 paste 只读取 `text/plain`；右键粘贴同样只读文本 | 图片剪贴板被静默丢弃 |
| 网页终端图片 | `@xterm/addon-image` 显示程序输出的 sixel / iTerm2 inline image | 只能显示、不能从剪贴板传进去 |
| 服务端输入 | `POST /api/sessions/{id}/keys` 支持条件括号粘贴；镜像跟踪模式 2004 | 没有图片上传 / 路径注入接口 |
| opencode | 路径文本若指向本机 PNG/JPEG/GIF/WebP/AVIF/PDF，会读完转成附件；一次最多 32 个路径、总计 20 MiB | 网页终端无法把文件送到 opencode 所在机器 |

### 1.1 为什么不做 OSC 5522

OSC 5522（kitty 的 MIME 剪贴板协议）需要终端模拟器把浏览器剪贴板内容读给
程序。它有两个现实问题：

1. opencode 2.5.1 的读取路径仍只读宿主剪贴板，不消费 OSC 5522 读请求
   （[opencode#48628](https://github.com/anomalyco/opencode/issues/48628)）；
2. 浏览器 `navigator.clipboard.read()` 对图片通常要求安全上下文和用户手势，
   而程序发出的读请求发生在用户按键事件之外；在局域网 http 下更不可用。

路径粘贴不依赖任何新的终端协议，opencode 现在就能消费，也能跨浏览器 /
SSH 工作，因此先做这条。

## 2. 设计

### 2.1 协议（浏览器 → 服务端 → PTY）

```
浏览器 paste 事件（clipboardData 含 image/*）
  → POST /api/sessions/{id}/paste-image  {"images":[{"data":"<base64>"}]}
  → 服务端按字节嗅探格式，写入 0600 临时文件（绝对路径）
  → 把路径按 paste 语义写入 PTY（模式 2004 开启时包 ESC[200~ … ESC[201~）
  → opencode 读取路径指向的文件并成为图片附件
```

路径用双引号包裹：opencode 的路径解析器会去掉引号并处理 Unix 反斜杠转义，
多个路径以空格连接，仍是**一次** paste。临时目录可能含空格（例如 Windows
的 `%TEMP%`），无条件加引号比逐字符判断更不易出错。

服务端**不做**图片解码或缩放，只按魔数识别格式并原样落盘。文件读取、缩放
和模型附件转换都由目标程序负责。

### 2.2 HTTP 契约

`POST /api/sessions/{id}/paste-image`

请求体（`Content-Type: application/json`，受现有来源守卫约束）：

```json
{"images":[{"data":"iVBORw0KGgo..."}]}
```

- `images`：1–32 项；每项只含标准 base64 的 `data`，不接受 data URL 前缀。
- 服务端按**解码后的字节**嗅探格式，忽略客户端声称的 MIME。
- 每张图片最大 20 MiB；一次请求解码后总字节数最大 20 MiB（与 opencode
  路径粘贴的预算对齐）；请求体上限 28 MiB（覆盖 base64 膨胀）。
- 支持 PNG / JPEG / GIF / WebP / AVIF；其余格式返回 400。
- 需要 `--permit-write`，否则返回 403。
- 响应：

```json
{
  "paths": ["/tmp/gotty-paste-123/image-456.png"],
  "written": 47,
  "bracketed": true
}
```

`written` 是实际写进 PTY 的字节数（含括号粘贴标记），`bracketed` 表示这次
写入是否使用了模式 2004 包装，便于调用方和测试判断语义。

### 2.3 临时文件存储

- 每个 `api.Server` 惰性创建一个 `gotty-paste-*` 目录（0700，位于系统临时
  目录），文件以 `image-*.<ext>` 命名，权限 0600，返回绝对路径。
- 存储是有界的 FIFO：默认最多 64 个文件 / 128 MiB；超限时先删除最旧的
  文件，保证新粘贴的路径仍可用。opencode 在 paste 后立即读取文件并转成
  data URL，旧文件被回收不影响已附着的图片。
- 同一 Server 的"保存文件 → 注入路径"串行执行，避免并发的后一个请求在
  前一个请求尚未注入时按 FIFO 回收其刚保存的文件。
- 保存成功但注入 PTY 失败时，回滚删除本次刚写入的文件。
- 服务正常退出时删除整个临时目录；进程被强杀时可能留下文件，但目录位于
  系统临时目录，且单进程占用有上限。

### 2.4 前端

- 在终端容器上以捕获阶段监听 `paste`：只有剪贴板含 `image/*` 文件时才
  接管（`preventDefault` + `stopPropagation`），普通文本仍交给 xterm 原生
  paste，不改变既有复制/粘贴快捷键。
- 图片文件用 `FileReader` 转 base64，一次请求上传全部图片。最多 32 张、
  总计 20 MiB，超限在本地直接提示。
- 上传后**不**在浏览器端再插一次路径：服务端已经按括号粘贴语义注入，
  避免依赖浏览器对模式 2004 的本地状态。
- 状态提示：上传中 / 已粘贴 / 失败（本地错误与 HTTP 403、413、404 分别
  映射），短暂浮层显示，不阻塞终端输入。
- 观看页和只读终端不启用；CaptureView 复用 `Terminal` 时没有 `sessionId`，
  也不启用。

### 2.5 服务端解析与镜像

路径注入复用 `Session.Paste`：镜像跟踪到模式 2004 时自动包
`ESC[200~ … ESC[201~`。因此 `--mirror=false` 时无法判断括号粘贴模式，路径
会按普通文本写入；这是已知边界（opencode 默认开启括号粘贴，正常部署下
镜像开启）。

新增接口本身不需要终端附着：它只写 PTY，不依赖浏览器 WebSocket 上行。

## 3. API / 组件契约

| 名称 | 位置 | 说明 |
|---|---|---|
| `POST /api/sessions/{id}/paste-image` | `internal/api/image_paste_handler.go` | 图片上传 + 路径粘贴 |
| `pasteimage.Store` | `internal/pasteimage/store.go` | 有界临时文件存储（FIFO、回滚、关闭清理） |
| `pasteimage.Sniff` / `PathsText` | `internal/pasteimage/path.go` | 按字节识别 png/jpeg/gif/webp/avif；路径文本引用 |
| `pasteImages` | `apps/web/src/utils/api.ts` | 浏览器上传封装 |
| `clipboardImageFiles / validatePastedImages / fileToBase64` | `apps/web/src/utils/image-paste.ts` | 剪贴板图片采集、预算校验、base64 |
| `sessionId` prop / `image-paste` 事件 | `Terminal.vue` / `TerminalPane.vue` | 粘贴接管与状态浮层 |
| `image.*` | `apps/web/src/utils/i18n.ts` | 中英文案 |
| `--z-notice` | `apps/web/src/style/index.css` | 终端内状态提示层级 token |

## 4. 涉及文件

| 文件 | 改动 |
|---|---|
| `internal/pasteimage/store.go`（新） | 临时文件存储：惰性目录、上限、FIFO、回滚、关闭 |
| `internal/pasteimage/path.go`（新） | 格式嗅探与路径文本引用 |
| `internal/pasteimage/store_test.go` / `path_test.go`（新） | 存储、嗅探、路径引用单测 |
| `internal/api/image_paste_handler.go`（新） | HTTP 路由、校验、注入 PTY |
| `internal/api/server.go` | 注册路由，Server 持有 store，Run 退出时清理 |
| `internal/api/image_paste_test.go`（新） | 接口 / 括号粘贴 / 权限 / 限额测试 |
| `internal/api/agent_handler_test.go` | 测试服务器关闭时清理图片临时目录 |
| `internal/api/agent_paste_test.go` | 会话测试 helper 参数化，供图片粘贴用例复用 |
| `apps/web/src/utils/image-paste.ts`（新） | 剪贴板图片过滤、校验、base64 |
| `apps/web/src/utils/api.ts` | `pasteImages` 请求封装 |
| `apps/web/src/components/Terminal.vue` | 捕获 image paste，上传 |
| `apps/web/src/components/TerminalPane.vue` | 传 `sessionId`，显示状态浮层 |
| `apps/web/src/utils/i18n.ts` | `image.*` 中英文案 |
| `apps/web/src/style/index.css` | 增加终端内状态提示的 z-index token |
| `apps/docs/guide/usage.md` | 接口列表与"复制与粘贴"补图片粘贴 |
| `README.md` / `README.zh-CN.md` | 特性列表与 REST API 补图片粘贴 |
| `docs/feat/index.md` | 特性索引补 0013 |
| `scripts/e2e/image-paste.mjs`（新） | 浏览器级 e2e：图片 paste 被接管 + 路径进入会话 + 纯文本不回归 |

## 5. 测试与验收

- `go test ./...`：存储上限 / 回滚、格式嗅探、成功路径、括号粘贴包装、
  `--permit-write=false`、非法 base64、过多图片、超大请求、会话不存在。
- `vue-tsc --noEmit`、`pnpm --filter gotty-frontend build`、`go build ./...`。
- `scripts/e2e/image-paste.mjs`（真实 Chrome + CDP）：合成 `image/png`
  paste 事件 → 前端捕获 → 服务端临时文件 → 路径出现在 `cat` 会话；纯文本
  paste 仍能进入会话。
- 真实 opencode 验收：在 GoTTY 会话里运行 opencode，向 `paste-image` 提交
  一张 PNG，确认输入框出现图片附件，且临时文件真实存在、权限为 0600。
- 回归：文本粘贴仍走 xterm 原生 paste；截图以外内容不被接管。

## 6. 实施记录

- 分支：`master`（直接提交）。
- 后端：新增 `internal/pasteimage` 包的 `Store`（有界 FIFO 存储，默认 64
  文件 / 128 MiB，`Discard` 回滚与 `Close` 清理）及 `Sniff` / `PathsText`；
  `internal/api/image_paste_handler.go` 只保留 HTTP 路由、请求校验与
  `POST /api/sessions/{id}/paste-image` 注入；`server.go` 注册路由并在
  `Run` 退出时清理。路径统一用双引号包裹，Unix 下转义反斜杠/引号，Windows
  保留反斜杠，符合 opencode 的 `normalizePastedFilepath` /
  `parsePastedFilepaths` 规则。
- 前端：`Terminal.vue` 在捕获阶段监听 paste，仅在剪贴板含 `image/*` 时
  接管；`image-paste.ts` 负责采集 / 限额 / base64；`TerminalPane.vue`
  显示上传中 / 已粘贴 / 失败浮层；纯文本粘贴保持 xterm 原生流程（e2e 已
  验证）。
- 实测（2026-12-15，Linux）：
  - `go test ./...`、`go vet ./...`、`vue-tsc --noEmit`、`pnpm build`、
    `make` 全部通过。
  - 在 GoTTY 会话中运行 opencode 2.5.1，提交 1×1 PNG：接口返回
    `{"written":62,"bracketed":true}`，临时文件权限 `0600`，opencode 输入框
    出现 `[Image 1]`。
  - `scripts/e2e/image-paste.mjs`：S0 图片事件被捕获、状态浮层出现“正在粘贴
    图片…”、临时文件落盘且路径进入 `cat` 会话；S1 纯文本粘贴仍进入会话。
- 已知取舍：`--mirror=false` 时无法判断程序是否启用模式 2004，路径按普通
  文本写入；临时文件按进程有界存储，服务正常退出时清理，被强杀时可能留下
  临时目录（位于系统临时目录）。不做缩放/转码与非图片文件。
- 复审后修正（2026-12-15）：浏览器侧对 HTTP 404 单独提示“会话已结束”；
  前端只接管 `image/*` 剪贴板文件（去掉空 MIME + 扩展名回退）；保存与注入
  加互斥，消除并发下在途文件被回收的窗口；README 范围与两处无关的 EOF
  换行变化一并收敛。
- 标准复审后修正（2026-12-15）：临时文件存储、格式嗅探与路径引用移入
  `internal/pasteimage`，让 `api/` 保持薄协议层；状态浮层间距改用现有
  `--gap-*` token，并新增 `--z-notice`；图片测试复用已有的
  `pstPasteDoJSON` / `pstPasteSessionSized`，删除 `imgPasteDo` /
  `imgPasteSession`；`Store` 的两处删除逻辑合并为 `removeLocked`。
