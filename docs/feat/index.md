# 优化改动索引(docs/feat)

针对 [flipbit03/terminal-use](https://github.com/flipbit03/terminal-use) 调研
(2026-08-29 首轮、2026-08-30 复盘的输入侧与观察侧对标)确定的五项优化改动(0001–0005),
按实施依赖排序。另有 0006(UI 方法论)、0007(主题与语言偏好)、0008(TUI 验收测试)、0009(端口映射)、0010(后台运行)、0011(按设备的会话列表)独立立项,与上述调研无关:

| # | 文档 | 内容 | 依赖 / 状态 |
|---|---|---|---|
| 0001 | [Agent 可驱动 API —— 读屏 / 等待 / 输入注入](0001-agent-driving-api.md) | `GET /screen`、`POST /wait`、`POST /keys`,让 agent 像 `tu` 一样驱动运行中的会话 | 依赖 0002 的查询应答与 `Resize`;**已实施** |
| 0002 | [native 仿真器完整度 —— 选用现成仿真器或补齐手写引擎](0002-native-emulator-completeness.md) | 仿真层替换为 x/vt(查询应答、Resize、vttest 一致性)+ 图形提取保留 + 缺口补偿 | 无(0001 的前置);**已实施(路线 A)** |
| 0003 | [分发与自更新 —— install.sh + gotty self update](0003-distribution-self-update.md) | 一键安装、版本单一来源、构建矩阵 + 校验和、发布工作流 | 无(独立);**已实施** |
| 0004 | [输入侧对齐 —— 鼠标驱动 / 键名层 / 粘贴 + agent CLI 面](0004-agent-input-parity.md) | 鼠标事件构造 + 模式跟踪补位(复用 x/vt 的 X10/SGR 编码)+ `--on-text` 语义定位、`keys[]` 键名表、条件括号粘贴、`gotty mouse/press/paste/screen/…` 薄封装 | 依赖 0001 的镜像与 `/keys`;**已实施(2026-09-14);验收已补齐(2026-11-03,见 §6.3)** |
| 0005 | [观察侧与配置面补齐 —— scrollback / monitor / CJK 栅格化 / per-session 配置 / agent 自描述](0005-observation-and-config.md) | scrollback 读取 + 容量治理、只读镜像订阅的 `gotty monitor`、`--font`/`--font-size`、会话级 `env/cwd/term/scrollback`、`gotty usage` + `AGENTS.md` | 承接 0004 §5;daemon 自动拉起搁置,`list` 端点已由 0011 以设备作用域落地(2026-12-11);**已实施(2026-09-14);验收已补齐(2026-11-03,见 §6.3)** |
| 0006 | [UI Token 与组件规格 —— 颜色 / 尺寸 / 控件收敛](0006-ui-token-and-component-spec.md) | token 层补齐尺寸/间距/圆角/字号 + 共享控件 + 焦点环,页签「同底色 + 顶部 1px 强调条」、终端面同色、空态与弹窗规格 | 无(独立);**已实施** |
| 0007 | [主题与语言偏好 —— 都支持「跟随系统」且默认跟随](0007-theme-and-language-preference.md) | 两项偏好同构:`值 \| 值 \| system` 三选一、默认 system、持久化**偏好本身**、系统变化实时跟随 | 无(独立);**已实施** |
| 0008 | [TUI 验收测试 —— gotty run + gotty-tui-test skill](0008-tui-test-skill.md) | `gotty run` 建会话并打印 id;可安装 skill:隔离服务 + shell/jq harness 模板 + 失败取证 + 完成标准;CI 跑模板防腐烂 | 依赖 0004/0005 的驱动原语;场景运行器不做(`list` 已由 0011 落地);**已实施(2026-11-01)** |
| 0009 | [端口映射 —— 通过 gotty 暴露本机端口](0009-port-forwarding.md) | 顶部栏独立抽屉维护"前端口 → 后端口"列表,纯 L4 TCP 转发到同一监听地址,持久化 + 保存即生效;不做 SSH 协议、同端口复用、远程目标 | 无(独立);**已实施(2026-12-08;2026-12-10 改抽屉)** |
| 0010 | [后台运行 —— gotty serve --background](0010-serve-background.md) | 重新 exec 自身并脱离终端,stdout/stderr 与日志写入 `--log-file`,父进程打印 pid 后返回;不做 pid 文件/`gotty stop` | 无(独立);**已实施(2026-12-09)** |
| 0011 | [按设备的会话列表 —— gotty list + GET /api/sessions](0011-session-list.md) | CLI 设备 id(`GOTTY_CLIENT_ID` 可覆盖)标记归属;列表只返回本设备经 CLI 创建且存活的会话;不做全量列表/Web 设备 id | 依赖 ADR 0003;`list` 端点按 0005 §5 要求先写 ADR,已补;**已实施(2026-12-11)** |
| 0012 | [网络信息 —— 延迟徽标可点击 + 详情弹窗](0012-network-info.md) | 连接级字节计数与 RTT 采样(弹窗打开时 1s 探测);抖动=相邻 RTT 差值平均;速度=2s 滑动窗口;弹窗展示延迟/抖动/上下行速度/流量 | 无(独立);不做按会话吞吐/服务端统计/历史曲线/主动测速;**已实施(2026-12-14)** |
| 0013 | [粘贴图片 —— 上传到服务端后注入绝对路径](0013-image-paste.md) | 浏览器捕获剪贴板图片 → `POST /api/sessions/{id}/paste-image` → 服务端临时文件 → 条件括号粘贴路径;复用 opencode 已支持的路径附件约定 | 无(独立);不做 OSC 5522、缩放/转码、非图片文件;**已实施(2026-12-15)** |

> 注:0001 实施时已同步落地 0002 的最小查询应答与两侧应答回写;0002 本体
> (x/vt 仿真层替换 + 缺口补偿 + raw PTY + 回归)于 2026-08-29 完成——见文档
> 顶部状态块。0003 独立,随时可并行。0004 是复盘 `tu` 输入侧(`mouse`/`press`/
> `paste`)后新增的一项:0001 §5 曾把鼠标与键名 DSL 划为范围外,现按二次调研
> 结论收回——`tu` 的命令表里 `mouse` 是唯一我们完全没有对应物的能力。
> 0005 收拢 0004 §5 的观察侧与配置面缺口,其中 scrollback 最便宜(上游已有、
> 只是没暴露且默认 10000 行白白吃内存),monitor 是唯一有架构取舍的一项
> (需新增只读、不抢占的订阅通道)。
> 0006 与 0007 于 2026-09-11 落地:0006 是颜色/尺寸/控件全面对齐 VSCode
> Dark/Light Modern(含终端 ANSI 16 色与焦点环);0007 把主题与语言两项偏好
> 收敛成同一套「默认跟随系统」的模型 —— 原先两项都不完整(主题没有跟随项、
> 语言的"跟随"活不过一次手点),详见各文档的实施记录。
>
> 0004 与 0005 于 2026-09-14 随 PR #1(`feat/agent-api`)落地:功能可用,
> 但两文 §4 的增量测试与 e2e 当时没有进仓库。2026-11-03 补齐:单测覆盖鼠标
> 逐字节/语义定位/条件粘贴/mouse state、scrollback/monitor/per-session 配置/字体,
> e2e 落在 `scripts/e2e/agent-api.sh` 并接入 CI;补齐过程中顺带修了 6 个真实缺陷
> (scrollback 无上限、monitor 快照与版本非原子、纯 resize 不可见、monitor 空帧
> 空转、宽字符续列越界、drag 后光标不更新),详见各自 §6.3。
>
> 0008 于 2026-11-01 落地:补上 agent 建会话的 `gotty run`,并把"给任意 TUI
> 写 shell/jq 验收测试"的流程做成可安装 skill(`gotty skill`);模板由 CI 的
> `scripts/e2e/skill-smoke.sh` 实际执行,包含失败路径。
