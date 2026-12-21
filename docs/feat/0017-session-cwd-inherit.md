# 优化 17：新建会话继承当前页签工作目录

> 状态：**已实施（2026-12-21）**。
>
> 背景：Web 端点击「＋」新建页签时，新会话总是从默认目录（`serve --cwd`
> 或用户 home）启动。与 GNOME Terminal 等桌面终端的习惯不同，用户在某个
> 目录里 `cd` 后再开新标签页，仍要重新进入目标目录。本改动只追求这一交互
> 效果，不引入 shell 侧 OSC 7 上报，也不在会话记录中持久化 cwd。

## 1. 目标与范围

- Web UI 的「＋」按钮和空态卡片仍走同一个 `createNewSession()` 入口；
  当前有活动页签时，新会话继承该页签的**实时**工作目录。
- 服务端在创建请求到达时读取源会话进程的 cwd，因此不依赖前端轮询缓存，
  也不受前端不知道 cwd 的限制。
- 继承失败（源页签已退出、id 不存在、平台不支持、目录已删除）时静默回退
  到原有的默认目录优先级，不影响新建会话。
- 显式 `cwd` 仍优先于继承。
- 范围外：不做 OSC 7 解析、不跟踪 vim/mc 等前台程序内部改目录后的 cwd
  （等价于 GNOME Terminal 的 "Shell only"），不改变 CLI 与同 id 复活语义。

## 2. 规格

### 2.1 服务端读取实时 cwd

- `internal/terminal` 增加 `Terminal.CurrentWorkDir()`：Linux 上读取
  `/proc/<pid>/cwd`，其中 `<pid>` 是会话 shell 进程；非 Linux 平台返回
  unavailable 错误。
- `internal/session` 增加 `Session.CurrentWorkDir()`，通过可选接口探测
  terminal 能力（与 `ExitCode`/`Size` 同模式），测试 stub 无需新增方法。

### 2.2 HTTP 契约

`POST /api/sessions` 新增可选字段：

```json
{"id":"...","command":"","args":[],"inherit_cwd_from":"<源会话 id>"}
```

- `inherit_cwd_from` 必须是 16 位 base36 会话 id，否则返回 `400`。
- 工作目录解析顺序：
  1. 请求显式 `cwd`（原有校验：不存在或非目录返回 `400`）
  2. `inherit_cwd_from` 指向的存活会话实时 cwd（需存在且为目录）
  3. `serve --cwd`
  4. 用户 home 目录
- 第 2 步任何失败（源会话不存在/已退出、读取失败、目录不存在）都回退到
  后续默认逻辑，不返回错误。

### 2.3 前端

- `createSession()` 增加可选第 4 参数 `inheritCwdFrom`，写入请求体。
- `App.vue` 的 `createNewSession()` 传入 `activeSession.value?.id`；空态无
  活动页签时不传。

## 3. 实施映射

| 文件 | 改动 |
|---|---|
| `internal/terminal/terminal.go` | `CurrentWorkDir()` |
| `internal/terminal/workdir_linux.go`（新） | Linux `/proc/<pid>/cwd` 读取 |
| `internal/terminal/workdir_other.go`（新） | 非 Linux 回退错误 |
| `internal/session/session.go` | `ErrWorkDirUnavailable`、`CurrentWorkDir()` 可选能力 |
| `internal/api/session_handler.go` | `createSessionRequest.InheritCwdFrom`、id 校验、`resolveInheritedCwd` |
| `apps/web/src/utils/api.ts` | `createSession()` 的 `CreateSessionOptions`（含 `inheritCwdFrom`） |
| `apps/web/src/App.vue` | 新建会话时传活动会话 id |

## 4. 验收

- `go test ./internal/terminal`：Linux 下 `currentWorkDir(self)` 返回进程 cwd。
- `go test ./internal/api`：
  - 源会话先 `cd` 到临时目录，子会话带 `inherit_cwd_from` 创建后
    `pwd -P` 为源目录；
  - 同时带显式 `cwd` 时显式值胜出；
  - 源 id 不存在时创建成功并回退默认目录；
  - 非法 `inherit_cwd_from` 返回 `400`。
- `pnpm --filter gotty-frontend build` 通过。
