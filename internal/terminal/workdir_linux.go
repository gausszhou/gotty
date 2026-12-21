//go:build linux

package terminal

import (
	"fmt"
	"os"
)

// currentWorkDir reads the live cwd of pid from procfs. On Linux the kernel
// keeps /proc/<pid>/cwd linked to the process's current directory, so a shell
// `cd` is visible immediately without any shell-side escape-sequence support.
func currentWorkDir(pid int) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("invalid process id: %d", pid)
	}
	return os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
}
