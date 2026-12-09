package cmd

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/gausszhou/gotty/internal/api"
	"github.com/gausszhou/gotty/internal/config"
	"github.com/gausszhou/gotty/internal/session"
	"github.com/gausszhou/gotty/internal/terminal"
	"github.com/gausszhou/gotty/internal/utils"
)

// setupLogFile writes the server log to path (append mode) in addition
// to the console. Empty path keeps the console-only behavior.
//
// 落盘时按大小轮转(maxSizeMiB / maxBackups,见 api.Options):日志是纯追加的,
// 不轮转就会无限增长 —— 客户端每 2s 一次的状态心跳曾经是主要来源(现已不打
// 访问日志,见 api.accessLogSkipped),但会话创建/销毁、WS 连接、错误等仍然
// 会持续累积。maxSizeMiB <= 0 或 maxBackups <= 0 表示关闭轮转。
func setupLogFile(path string, maxSizeMiB, maxBackups int) error {
	if path == "" {
		return nil
	}

	logPath := utils.Expand(path)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return fmt.Errorf("failed to create log directory `%s`: %w", filepath.Dir(logPath), err)
	}
	writer, err := utils.NewRotatingWriter(logPath, int64(maxSizeMiB)<<20, maxBackups)
	if err != nil {
		return fmt.Errorf("failed to open log file `%s`: %w", logPath, err)
	}

	// 后台子进程的 stdout/stderr 已被父进程重定向到同一个日志文件:
	// 若这里再走 MultiWriter(os.Stderr, writer),每行日志会写两遍。
	if isBackgroundChild() {
		log.SetOutput(writer)
	} else {
		log.SetOutput(io.MultiWriter(os.Stderr, writer))
	}
	log.Printf("Server log file: %s", logPath)
	if maxSizeMiB > 0 && maxBackups > 0 {
		log.Printf("Server log rotates at %d MiB, keeping %d rotated files", maxSizeMiB, maxBackups)
	} else {
		log.Printf("Server log rotation is disabled (it will grow without bound)")
	}
	return nil
}

var (
	appOptions      = &api.Options{}
	terminalOptions = &terminal.Options{}
	mappings        map[string]string
)

// buildServeCmd creates the `gotty serve` subcommand.
//
// Usage: gotty serve [flags] [command [<arguments...>]]
//
// When a command is given on the CLI, it becomes the default command for
// sessions created without an explicit one (empty "command" in
// POST /api/sessions). Without a command, the user's login shell
// ($SHELL, falling back to /bin/sh) is used, so that opening the page
// always yields a usable session.
func buildServeCmd() *cobra.Command {
	serveCmd := &cobra.Command{
		Use:   "serve [flags] [command [<arguments...>]]",
		Short: "Start the terminal sharing server",
		Long: "Start the terminal sharing server.\n\n" +
			"Provide a command (e.g. `gotty serve top`) to run in shared\n" +
			"sessions; without one, the login shell ($SHELL) is used.",
		Args: cobra.ArbitraryArgs,
		RunE: runServe,
	}

	// Static configuration: flag defaults come from the struct tags.
	if err := config.ApplyDefaultValues(appOptions); err != nil {
		panic(err)
	}
	if err := config.ApplyDefaultValues(terminalOptions); err != nil {
		panic(err)
	}

	// Build CLI flags from option structs. The --config flag is a
	// persistent flag on the root command (see root.go).
	var err error
	mappings, err = config.AttachFlags(serveCmd, appOptions, terminalOptions)
	if err != nil {
		panic(err)
	}

	// --background is a process-level switch, not a server option: it decides
	// whether runServe re-executes goTTY detached or runs the server in place.
	// Keeping it out of Options also keeps it out of --config and GOTTY_* env
	// expansion, where persisting "always detach" would surprise anyone.
	serveCmd.Flags().Bool("background", false,
		"Run detached in the background; logs go to --log-file (default: ~/.gotty/logs/gotty.log)")

	return serveCmd
}

func runServe(cmd *cobra.Command, args []string) error {
	// Re-apply defaults for fresh option values
	if err := config.ApplyDefaultValues(appOptions); err != nil {
		return err
	}
	if err := config.ApplyDefaultValues(terminalOptions); err != nil {
		return err
	}

	// Apply configuration in precedence order:
	// env vars < config file < CLI flags
	if err := config.ApplyEnv(cmd, mappings, appOptions, terminalOptions); err != nil {
		return err
	}

	configFile, _ := cmd.Flags().GetString("config")
	_, statErr := os.Stat(utils.Expand(configFile))
	if cmd.Flags().Changed("config") || !os.IsNotExist(statErr) {
		// 显式 --config 时严格加载(不存在/目录均报错);
		// 默认路径(~/.gotty/config.json)仅在其存在时加载。
		if err := config.ApplyConfigFile(configFile, appOptions, terminalOptions); err != nil {
			return fmt.Errorf("failed to load config file: %w", err)
		}
	}

	config.ApplyFlags(cmd, mappings, appOptions, terminalOptions)

	// --background: re-exec the binary detached and return. The child repeats
	// this function with backgroundChildEnv set, so it falls through and runs
	// the server normally.
	background, err := cmd.Flags().GetBool("background")
	if err != nil {
		return err
	}
	if background && !isBackgroundChild() {
		return startBackground(cmd)
	}

	// 服务端日志落盘(默认 ~/.gotty/logs/gotty.log,文件 + 控制台双写,
	// 按大小轮转)
	// 必须在任何日志输出之前初始化
	if err := setupLogFile(appOptions.LogFile, appOptions.LogMaxSizeMiB, appOptions.LogMaxBackups); err != nil {
		return err
	}

	hostname, _ := os.Hostname()
	var defaultCommand string
	defaultArgs := []string{}
	if len(args) > 0 {
		defaultCommand = args[0]
		defaultArgs = args[1:]
	} else {
		// 无命令时回退到登录 shell,保证页面打开即有可用会话
		// (平台差异见 fallbackShell:$SHELL / COMSPEC / /bin/sh)。
		defaultCommand = fallbackShell()
		log.Printf("No command given, using the fallback shell: %s", defaultCommand)
	}
	appOptions.TitleVariables = map[string]interface{}{
		"command":  defaultCommand,
		"argv":     defaultArgs,
		"hostname": hostname,
	}
	// Sessions created without an explicit command (REST API)
	// use the command given on the CLI, when provided.
	appOptions.DefaultCommand = defaultCommand
	appOptions.DefaultArgs = defaultArgs

	// Port mappings (docs/feat/0009) are a deployment setting edited from the
	// page, never a CLI flag. Embedded servers (capture) leave this off so
	// they never read the operator's file or open listeners.
	appOptions.EnableForwards = true

	var store session.Store = session.NewMemoryStore()
	if appOptions.SessionFile != "" {
		storePath := utils.Expand(appOptions.SessionFile)
		fileStore, err := session.NewFileStore(storePath)
		if err != nil {
			return fmt.Errorf("failed to load session history: %w", err)
		}
		log.Printf("Session history file: %s", storePath)
		store = fileStore
	}

	manager := session.NewManager(
		session.WithMaxSession(appOptions.MaxSession),
		session.WithIdleTimeout(time.Duration(appOptions.Timeout)*time.Second),
		session.WithTerminalOptions(*terminalOptions),
		session.WithStore(store),
		session.WithMirrorFactory(api.MirrorFactory(appOptions.Mirror, appOptions.Scrollback)),
		session.WithAnswerQueries(appOptions.AnswerQueries),
	)

	srv, err := api.New(manager, appOptions)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	gCtx, gCancel := context.WithCancel(context.Background())

	log.Printf("GoTTY is starting with command: %s", strings.Join(append([]string{defaultCommand}, defaultArgs...), " "))

	errs := make(chan error, 1)
	go func() {
		errs <- srv.Run(ctx, api.WithGracefullContext(gCtx))
	}()
	err = waitSignals(errs, cancel, gCancel)

	if err != nil && err != context.Canceled {
		return err
	}

	return nil
}

func waitSignals(errs chan error, cancel context.CancelFunc, gracefullCancel context.CancelFunc) error {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(
		sigChan,
		syscall.SIGINT,
		syscall.SIGTERM,
	)

	select {
	case err := <-errs:
		return err

	case s := <-sigChan:
		switch s {
		case syscall.SIGINT:
			gracefullCancel()
			fmt.Println("C-C to force close")
			select {
			case err := <-errs:
				return err
			case <-sigChan:
				fmt.Println("Force closing...")
				cancel()
				return <-errs
			}
		default:
			cancel()
			return <-errs
		}
	}
}
