package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/gausszhou/gotty/internal/utils"
)

// backgroundChildEnv marks the re-executed child of `gotty serve --background`.
//
// The child runs the normal server, so it must not spawn another child; and
// because the parent already redirected its stdout/stderr to the log file, the
// log package writes there once instead of twice (console + file).
const backgroundChildEnv = "GOTTY_BACKGROUND_CHILD"

// isBackgroundChild reports whether this process is the detached child.
func isBackgroundChild() bool {
	return os.Getenv(backgroundChildEnv) == "1"
}

// backgroundLogPath resolves the file a detached server writes its log to.
//
// Empty means "console only", which a background process does not have, so
// the combination is rejected instead of silently discarding the output.
func backgroundLogPath(logFile string) (string, error) {
	if strings.TrimSpace(logFile) == "" {
		return "", fmt.Errorf("--background needs a log file: pass --log-file (default: ~/.gotty/logs/gotty.log)")
	}
	return utils.Expand(logFile), nil
}

// startBackground re-executes the current binary as a detached child and
// returns immediately: the parent never waits for it, so the terminal (or the
// shell script) that started `gotty serve --background` is free again.
//
// The child reuses the exact same arguments (including --background), which
// keeps every resolved flag/config value identical; the environment marker is
// what stops it from spawning yet another child.
func startBackground(cmd *cobra.Command) error {
	logPath, err := backgroundLogPath(appOptions.LogFile)
	if err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to locate the gotty executable: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return fmt.Errorf("failed to create log directory `%s`: %w", filepath.Dir(logPath), err)
	}

	// The log file doubles as the child's stdout/stderr, so early failures
	// (config errors, panics) are captured too — not only log.Printf lines.
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("failed to open log file `%s`: %w", logPath, err)
	}
	defer logFile.Close()

	devNull, err := os.Open(os.DevNull)
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", os.DevNull, err)
	}
	defer devNull.Close()

	child := exec.Command(exe, os.Args[1:]...)
	child.Stdin = devNull
	child.Stdout = logFile
	child.Stderr = logFile
	child.Env = append(os.Environ(), backgroundChildEnv+"=1")
	child.SysProcAttr = detachSysProcAttr()

	if err := child.Start(); err != nil {
		return fmt.Errorf("failed to start background server: %w", err)
	}

	// Give the child a moment to fail fast (port already in use, bad flag,
	// unwritable state file): reporting a PID that is already dead is worse
	// than pointing at the log with the real error. Wait (not a signal probe)
	// is what detects the exit: an exited child that has not been reaped still
	// answers signal 0, so a liveness check would miss exactly this case.
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	select {
	case err := <-exited:
		return fmt.Errorf("background server exited during startup (%v); see %s", err, logPath)
	case <-time.After(300 * time.Millisecond):
	}

	stop := fmt.Sprintf("kill %d", child.Process.Pid)
	if runtime.GOOS == "windows" {
		stop = fmt.Sprintf("taskkill /PID %d", child.Process.Pid)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "GoTTY server started in background (pid %d)\n", child.Process.Pid)
	fmt.Fprintf(out, "Logs: %s\n", logPath)
	fmt.Fprintf(out, "Stop: %s\n", stop)
	return nil
}
