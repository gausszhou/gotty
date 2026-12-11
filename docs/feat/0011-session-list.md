# 优化 11：按设备的会话列表 —— `gotty list` + `GET /api/sessions`

> 状态：**已实施（2026-12-11）**；决策见
> [ADR 0003](../adr/0003-device-scoped-session-list.md)，实施记录见 §6。
>
> 背景：`gotty run` 打印的 id 是 agent 唯一的会话凭据，而服务端按
> [ADR 0001](../adr/0001-client-generated-session-ids.md) 不保存全量列表
> （`CONTEXT.md`：清单是设备侧事实来源）。id 一丢，agent 就再也找不到自己的
> 会话——`0005 §5` 把这件事记为「要做必须先写 ADR」。本提案落地 ADR 0003 的
> 结论：**只返回本设备通过 CLI 创建、且仍然存活的会话**。

## 1. 现状盘点

| 项 | 现状 | 缺口 |
|---|---|---|
| 服务端列表 | `GET /api/sessions` 与 `/history` 已在 ADR 0001 中移除；`server.go` 注释写明原因 | 没有任何发现会话的手段 |
| 按 id 查状态 | `POST /api/sessions/status` 接受 id 列表 | 调用方仍须先知道 id |
| Web 清单 | localStorage `gotty.sessions` 是设备侧唯一事实来源 | 仅覆盖 Web |
| CLI | `gotty run` 打印 id，其余命令都要 `--session` | id 丢失即失联；无 `list` |

## 2. 设计

### 2.1 设备 id（Client ID）

- 格式与会话 id 相同：16 位 base36（`[0-9a-z]`），复用
  `utils.IsValidSessionID` 校验。
- CLI 首次需要时生成并持久化到 `~/.gotty/client-id`（目录 0755、文件 0600，
  临时文件 + rename 原子落盘）；之后固定不变。
- `GOTTY_CLIENT_ID` 环境变量覆盖（不落盘），供测试与隔离环境使用；值非法直接
  报错，不静默忽略。
- 设备 id 是**能力凭证**不是鉴权：与会话 id 同构，知道 id 就能看到该 id 名下的
  会话；访问控制仍由部署层负责（与 ADR 0002 的信任边界一致）。

### 2.2 创建时记录归属

- `POST /api/sessions` 读取请求头 `X-Gotty-Client`：
  - 缺省 → 无归属会话（Web UI、curl、旧版 CLI），**永远不进列表**；
  - 合法 16 位 base36 → 会话归属该设备，写入 `Metadata.ClientID`（持久化到会话
    记录文件）与内存会话；
  - 非法（长度/字符不合法）→ `400`，不创建。
- 复活路径（同 id 再创建）：**归属沿用记录里的值**，请求头不覆盖——不能靠
  「知道 id 再创建」把别人的会话改到自己名下。
- 旧记录文件没有 `client_id` 字段，读出来为空（无归属），向后兼容。

### 2.3 列表端点

`GET /api/sessions`：

- 必须携带 `X-Gotty-Client`；缺省或非法 → `400`（本端点刻意没有「全量列表」
  语义，缺头即拒绝，而不是退回全量）。
- 返回 `{"sessions": [StateDescription...]}`，只含该设备创建且**仍存活**的会话
  （已退出、等待清扫的会话不返回），按 `created_at` 升序、同刻再按 id 升序，
  保证输出稳定。
- 字段复用 `session.StateDescription`：`id / state / command / args / title /
  pid / created_at / cols / rows / exited / exit_code`。
- 无会话 → `{"sessions": []}`（空数组，不是 `null`）。

### 2.4 CLI 面

- `gotty run`：创建会话时自动带上设备 id；设备 id 无法读取/生成时报错，并提示
  用 `GOTTY_CLIENT_ID` 指定。
- `gotty list`：`--server` / `--json` / `--timeout`（与其它 agent 命令一致）。
  文本模式每个会话一行：`<id>  <state>  <标题或命令>`；stdout 不是 TTY 或
  `--json` 时输出单行 JSON（与仓库「TTY 文本 / 管道 JSON」的总约定一致）。
- `gotty list` 不要求 `--session`——它是唯一一个可以先于「知道 id」使用的 agent
  命令。
- `gotty usage` 与 `AGENTS.md` 的速查表各加一行。

### 2.5 范围外

1. **全量列表端点**：保持 ADR 0001 的结论，不做。
2. **Web 设备 id / 跨设备合并**：Web 清单已是事实来源，若要改需另立 ADR。
3. **已销毁但可复活的记录**：列表只报存活，复活仍只要 id。
4. **分页 / 过滤 / 搜索**：会话数受 `--max-session` 限制，先不做。
5. **鉴权**：沿用「访问控制由部署层负责」的策略，不新增认证。
6. **`daemon` 自动拉起**（0005 §5 搁置项）与本提案无关。

## 3. API 契约

| 方法 | 路径 | 头 | 响应 |
|---|---|---|---|
| `GET` | `/api/sessions` | `X-Gotty-Client: <16 位 base36>` | `200 {"sessions":[{…}]}`；`400` 缺头 / 非法 id |
| `POST` | `/api/sessions` | `X-Gotty-Client` 可选 | 原本的 `201/200`；非法 id `400` |

`StateDescription` 示例：

```json
{
  "id": "qfj9gpmpendtxr7o",
  "state": "running",
  "command": "/bin/bash",
  "args": [],
  "title": "",
  "pid": 1234,
  "created_at": "2026-12-11T17:45:00+08:00",
  "cols": 100,
  "rows": 30
}
```

## 4. 涉及文件

| 文件 | 改动 |
|---|---|
| `internal/session/store.go` | `Metadata.ClientID`（`client_id,omitempty`，旧记录兼容） |
| `internal/session/session.go` | 会话持有 `clientID` + `ClientID()`；`StateDescription` 不变 |
| `internal/session/manager.go` | `CreateWithID` 接收 clientID；复活沿用记录归属；`ListByClient`（存活 + 排序） |
| `internal/api/server.go` | 注册 `GET /api/sessions`；路由注释补一行 |
| `internal/api/session_handler.go` | 创建时读头并校验；新增 `handleListSessions` |
| `cmd/clientid.go`（新） | 设备 id 的读取/生成/持久化 + `GOTTY_CLIENT_ID` |
| `cmd/run.go` | 创建请求带 `X-Gotty-Client` |
| `cmd/list.go`（新） | `gotty list`，文本 / JSON 两种输出 |
| `cmd/agent.go` | 注册 `list`（顶层与 `gotty agent list`） |
| `cmd/usage.go` | 速查表加 `gotty list` |
| `AGENTS.md` | 速查循环加 `gotty list`；修正「服务端不保存列表」的表述 |
| `apps/docs/guide/usage.md` | REST 表加列表端点；agent 小节说明作用域 |
| `README.md` / `README.zh-CN.md` | REST 表与 `gotty run` 小节各补一处 |
| `scripts/e2e/agent-api.sh` | 列表作用域与缺头 400 的 e2e |

## 5. 测试与验收

- 单测（session）：不同设备 id 的会话互不可见；无归属会话永不出现在任何列表；
  已退出会话不返回；复活沿用记录归属；记录文件带 `client_id` 且旧记录可读。
- 单测（api）：带头创建 → 列表可见；不带头 → 不可见；另一设备 id → 不可见；
  缺头 / 非法头 → 400；空列表是 `[]` 而非 `null`；状态轮询端点不受影响。
- 单测（cmd）：`~/.gotty/client-id` 首次创建 0600 且稳定；`GOTTY_CLIENT_ID`
  覆盖且不落盘；非法值报错；`gotty list` 的 JSON/文本输出。
- e2e：`gotty run` → `gotty list` 能看到；`curl` 不带头创建的会话看不到；
  `curl` 不带头 `GET /api/sessions` → 400。
- 回归：`go build ./...`、`go vet ./...`、`gofmt`、`go test ./...`、`make build`
  与既有 e2e 全绿。

## 6. 实施记录（2026-12-11）

- 分支：`feat/cli-session-list`。
- 实现与上面的设计一致：设备 id 存 `~/.gotty/client-id`（`GOTTY_CLIENT_ID`
  可覆盖），创建时经 `X-Gotty-Client` 记录归属，`GET /api/sessions` 只返回
  该设备的存活会话；CLI 新增 `gotty list`。
- 无归属会话（Web / curl）不进入任何列表，服务端仍无全量列表端点。
