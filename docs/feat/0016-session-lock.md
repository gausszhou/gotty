# 优化 16：会话锁定 —— 锁定页签不被空闲淘汰

> 状态：**已实施（2026-12-21）**。
>
> 背景：服务端按 `--timeout`（默认 900s）销毁无客户端附着的空闲会话。
> 弱网长时间断线、电脑休眠、只读观看/agent 操作等场景下，会话可能在没有
> 明确“关闭”意图时被空闲淘汰。需要让用户能在界面上按会话锁定，显式豁免
> 空闲淘汰。

## 1. 目标与范围

- 每个会话有独立的 `locked` 布尔状态；锁定后 `DestroyExpired` 跳过该会话
  的空闲超时销毁。
- 锁定只豁免空闲淘汰：
  - 手动销毁（`DELETE /api/sessions/{id}` / 页签关闭按钮）仍会销毁；
  - 进程自行退出仍按退出清理（发 `'E' 0x03` / 移除存活表）；
  - 抢占、`--max-session` 名额统计不变（锁定的会话仍占用名额）。
- UI 入口：
  - 顶部栏右侧为当前活动会话提供锁定/解锁按钮（锁 / 开锁图标）；
  - 已锁定页签在标题旁显示锁图标；
  - 中英文 tooltip 说明锁定语义。
- 状态持久化：`Metadata.Locked` 写入会话记录（`~/.gotty/sessions.json`），
  同 id 复活的新会话保留锁定状态；旧记录缺省为未锁定。

## 2. HTTP 契约

`PUT /api/sessions/{id}/lock`

请求体：`{"locked": true}` / `{"locked": false}`

- `200`：`{"locked": true|false}`
- `404`：会话 id 不存在（存活会话与历史记录均可设置）
- `400`：请求体不是合法 JSON，或缺少 `locked` 字段

`locked` 同时出现在：

- `GET /api/sessions/{id}` 的会话详情
- `POST /api/sessions/status` 批量状态（轮询源）
- `POST /api/sessions` 创建/幂等/复活响应
- `GET /api/sessions`（设备作用域列表）

## 3. 实施映射

| 文件 | 改动 |
|---|---|
| `internal/session/session.go` | `locked` 字段（受 `s.mu` 保护）、`Locked()/SetLocked()`、`StateDescription.Locked` |
| `internal/session/store.go` | `Metadata.Locked`（`json:"locked,omitempty"`） |
| `internal/session/manager.go` | `UpdateLocked(id, locked)` 同步存活会话与 store；`CreateWithID` 复活继承锁定；`DestroyExpired` 跳过 `Locked()` 的空闲会话 |
| `internal/api/server.go` | 注册 `PUT /api/sessions/{id}/lock` |
| `internal/api/session_handler.go` | `handleUpdateLocked` |
| `apps/web/src/utils/api.ts` | `SessionInfo.locked`、`setSessionLocked()` |
| `apps/web/src/App.vue` | 乐观切换锁定并失败回滚；status 刷新同步活动会话字段 |
| `apps/web/src/components/TabBar.vue` | 顶部栏锁定/解锁按钮、页签锁图标、中英文 tooltip |
| `apps/web/src/utils/i18n.ts` | `tab.lock` / `tab.unlock` / `tab.locked` 文案 |

## 4. 验收

- `go test ./...`：
  - `TestManagerIdleTimeoutSkipsLocked`：锁定的空闲会话在 `lastTouched` 超时后
    不被销毁，解锁后正常淘汰；
  - `TestUpdateLockedPersistsAndSurvivesResurrection`：锁定标记写入记录、
    重启后复活仍为锁定，未知 id 返回 `ErrNotFound`；
  - `TestSessionLockEndpoint`：端点返回、GET/status 暴露 `locked`、非法请求与
    未知 id 错误码。
- `pnpm --filter gotty-frontend build` 通过。

## 5. 非目标

不做防止手动销毁的二次确认、不做全局“关闭所有空闲淘汰”开关（仍由
`--timeout=0` 控制）、不改变 viewer/monitor 不续期的语义、不新增 CLI 命令。
