# 优化 10:后台运行 —— gotty serve --background

> 状态:**已实施(2026-12-09)**
>
> 实施摘要:`serve --background` 重新 exec 自身并脱离终端(unix 用
> `Setsid`、Windows 用 detached process),子进程 stdin 指向 `/dev/null`,
> stdout/stderr 与日志一起写入 `--log-file`(默认
> `~/.gotty/logs/gotty.log`);父进程打印 pid/日志路径/停止命令后立即返回,
> 300ms 内子进程退出的启动失败会被识别并提示看日志。实现见
> `cmd/background.go`、`cmd/detach_*.go`。

## 1. 目标与范围

现状:无监督部署要么用 systemd(推荐),要么用 README 里的
`nohup ./build/gotty serve ... >/dev/null 2>&1 &`。后者不指定日志路径、
不打印 pid,且在 Windows 上没有对等物。

- `gotty serve --background [原有参数...]`:父进程立即返回,服务器在后台
  继续运行,终端/脚本不被占用。
- 日志沿用 `--log-file`(默认 `~/.gotty/logs/gotty.log`,按大小轮转);
  后台模式下该文件同时接收 stdout/stderr,启动错误与 panic 也不会丢。
- 父进程输出三行:pid、日志路径、`kill <pid>` 停止提示。
- 不做:pid 文件、`gotty stop`、看门狗/开机自启(systemd 已覆盖)。

## 2. 设计

- **重新 exec 自身**:父进程在配置解析完成之后(此时 `--log-file` 已按
  环境变量/配置文件/命令行解析完毕)用 `os.Executable()` + 原始
  `os.Args[1:]` 启动子进程。参数原样传递,子进程因此得到完全相同的配置;
  子进程通过 `GOTTY_BACKGROUND_CHILD=1` 识别身份,不再递归 spawn。
- **脱离终端**:平台差异收敛在 `cmd/detach_*.go` —— unix 用
  `SysProcAttr{Setsid: true}`(新 session,无控制终端,父终端关闭不会发
  SIGHUP);Windows 用 `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP`。
- **stdin/stdout/stderr**:stdin → `/dev/null`;stdout/stderr → 日志文件。
  `setupLogFile` 检测到后台子进程时只写文件,不再 `MultiWriter(os.Stderr,
  writer)`,否则每行日志会重复一遍(stderr 已经指向同一个文件)。
- **启动失败识别**:父进程 `Wait` 子进程并与 300ms 计时器 race。子进程在
  窗口内退出(端口占用、参数错误等)→ 父进程报错并指向日志;窗口内仍存活
  → 打印 pid 后退出,子进程被 init 收养。注意不能用 signal 0 探测:已退出
  但未 reap 的子进程仍是僵尸,signal 0 依然成功。
- **不进入配置**:`--background` 是进程级开关,不进 `Options`,因此不受
  `--config` / `GOTTY_*` 环境变量影响 —— 把"永远后台化"持久化到配置里
  只会给调试添乱。

## 3. 验收

- `go test ./cmd/`:flag 注册(`serve` 子命令)、日志路径解析(空值拒绝)、
  后台子进程标记识别。
- 手工验收:
  - `HOME=/tmp/h gotty serve --background --port 9123` → 父进程约 0.3s 返回
    并打印 pid;`curl 127.0.0.1:9123` 返回 200;`~/.gotty/logs/gotty.log`
    含启动与访问日志且无重复行;子进程 PPID 为 1(被 init 收养)。
  - 端口占用时再次 `--background` → 父进程非零退出并提示看日志,日志含
    `failed to listen ... address already in use`。
  - `--background --log-file ""` → 立即报错(无控制台可写)。
  - 前台 `gotty serve` 行为不变(控制台 + 文件双写)。
- 交叉编译:`GOOS=windows` / `GOOS=darwin` 通过。

## 4. 范围外

- pid 文件与 `gotty stop`:systemd 已提供停止/重启;需要脚本时用打印出的
  pid 即可。
- Windows 服务(SCM)、launchd plist:交给对应平台的服务管理器。
- 常驻升级检查/自动重启:与 0003 的 self update 解耦,不做。
