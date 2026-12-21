# docs 文档索引

本目录按**文档性质**分类组织,每个类别一个子目录;文档自身的状态
(已实现 / 待实施 / 搁置)标注在各文档头部状态行,不另建按状态的目录。

## 类别定义

| 目录 | 类别 | 内容 | 命名 |
|---|---|---|---|
| [`adr/`](adr/) | 决策记录 | 已确定的技术决策与理由(含被否决的备选) | `NNNN-主题.md`,编号递增 |
| [`design/`](design/) | 设计文档 | 架构 / 功能 / 协议的完整设计方案(已落地或部分落地) | 按主题命名 |
| [`feat/`](feat/) | 优化提案 | 优化改动(含对标调研结论;已实施与待实施均在此,状态见各文档头部) | `NNNN-主题.md` + `index.md` 索引 |
| [`fix/`](fix/) | 修复记录 | 已修复问题的现象 / 根因 / 修复 / 提交 | `index.md` 汇总 |
| [`guide/`](guide/) | 操作指南 | 流程性说明(测试、部署、协作) | 按主题命名 |

## 全部文档

### 决策记录 — `docs/adr/`

| 文档 | 内容 |
|---|---|
| [`0001-client-generated-session-ids.md`](adr/0001-client-generated-session-ids.md) | 会话 id 由客户端生成,设备本地清单成为列表的唯一来源 |
| [`0002-local-port-forwarding.md`](adr/0002-local-port-forwarding.md) | 端口映射只做 L4,目标地址跟随监听地址(不做 SSH / 同端口复用) |
| [`0003-device-scoped-session-list.md`](adr/0003-device-scoped-session-list.md) | 会话列表按设备作用域,只列出 CLI 创建的会话 |

### 设计文档 — `docs/design/`

| 文档 | 内容 | 状态 |
|---|---|---|
| [`feat-architecture.md`](design/feat-architecture.md) | 现代化重构设计(多会话 / REST / 二进制 WS / 前端现代化) | 已落地 |
| [`capture-design.md`](design/capture-design.md) | capture 命令设计方案(M1–M5 里程碑) | M1–M5 均已实现(2026-11-04) |
| [`ws-multiplex.md`](design/ws-multiplex.md) | WebSocket 连接复用与二进制路由协议 | 已落地(见 0005 的 monitor 订阅) |
| [`readonly-watch.md`](design/readonly-watch.md) | 只读观看:分享链接、`mode=viewer` 全保真通道(不抢占/不改尺寸) | 已实现 |

### 优化提案 — `docs/feat/`

| 文档 | 内容 | 状态 |
|---|---|---|
| [`index.md`](feat/index.md) | 优化改动索引(含实施顺序建议) | — |
| [`0001-agent-driving-api.md`](feat/0001-agent-driving-api.md) | Agent 可驱动 API:读屏 / 等待 / 输入注入 | 已实施 |
| [`0002-native-emulator-completeness.md`](feat/0002-native-emulator-completeness.md) | native 仿真器完整度:查询应答与缺失 CSI 对齐 | 已实施(路线 A) |
| [`0003-distribution-self-update.md`](feat/0003-distribution-self-update.md) | 分发与自更新:install.sh + gotty self update | 已实施 |
| [`0004-agent-input-parity.md`](feat/0004-agent-input-parity.md) | 输入侧对齐:鼠标驱动 / 键名层 / 粘贴 + agent CLI 面 | 已实施(验收已补齐 2026-11-03) |
| [`0005-observation-and-config.md`](feat/0005-observation-and-config.md) | 观察侧与配置面补齐:scrollback / monitor / CJK 栅格化 / per-session 配置 / agent 自描述 | 已实施(验收已补齐 2026-11-03) |
| [`0006-ui-token-and-component-spec.md`](feat/0006-ui-token-and-component-spec.md) | UI Token 与组件规格:颜色 / 尺寸 / 控件收敛(对齐 VSCode Dark/Light Modern) | 已实施 |
| [`0007-theme-and-language-preference.md`](feat/0007-theme-and-language-preference.md) | 主题与语言偏好:都支持「跟随系统」且默认跟随 | 已实施 |
| [`0008-tui-test-skill.md`](feat/0008-tui-test-skill.md) | TUI 验收测试:`gotty run` + `gotty-tui-test` skill(harness 模板 / 失败取证 / CI 防腐) | 已实施 |
| [`0009-port-forwarding.md`](feat/0009-port-forwarding.md) | 端口映射:顶部栏抽屉维护「前端口 → 后端口」,纯 L4 转发 + 持久化 | 已实施(2026-12-08;2026-12-10 改右侧抽屉) |
| [`0010-serve-background.md`](feat/0010-serve-background.md) | 后台运行:`gotty serve --background` 重新 exec 自身并脱离终端 | 已实施(2026-12-09) |
| [`0011-session-list.md`](feat/0011-session-list.md) | 按设备的会话列表:`GET /api/sessions` + `gotty list`,只列本设备经 CLI 创建的存活会话 | 已实施(2026-12-11) |
| [`0012-network-info.md`](feat/0012-network-info.md) | 网络信息:延迟徽标可点击,弹窗展示延迟 / 抖动 / 上下行速度与流量 | 已实施(2026-12-14) |
| [`0013-image-paste.md`](feat/0013-image-paste.md) | 粘贴图片:上传到服务端后以绝对路径注入 PTY | 已实施(2026-12-15) |
| [`0014-mobile-ui.md`](feat/0014-mobile-ui.md) | 移动端展示与交互:软键盘避让、触控按键栏、字号偏好 | 已实施(2026-12-19);真机手工清单未验证 |
| [`0015-weak-network-resilience.md`](feat/0015-weak-network-resilience.md) | 弱网韧性与 WebSocket 压缩:轮询退避、断线自愈、退出即时清理、permessage-deflate | 已实施(2026-12-21);§6 偏差已修复 |
| [`0016-session-lock.md`](feat/0016-session-lock.md) | 会话锁定:锁定页签豁免 `--timeout` 空闲淘汰 | 已实施(2026-12-21) |
| [`0017-session-cwd-inherit.md`](feat/0017-session-cwd-inherit.md) | 新建会话继承当前页签工作目录:`inherit_cwd_from` + 服务端实时 cwd | 已实施(2026-12-21) |

### 修复记录 — `docs/fix/`

| 文档 | 内容 |
|---|---|
| [`index.md`](fix/index.md) | 已修复问题汇总(现象 / 根因 / 修复 / 提交) |

### 操作指南 — `docs/guide/`

| 文档 | 内容 |
|---|---|
| [`e2e-testing.md`](guide/e2e-testing.md) | 端到端测试指南(Go 集成测试 + 浏览器级 e2e 两层) |
