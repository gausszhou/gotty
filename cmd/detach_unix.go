//go:build !windows

package cmd

import "syscall"

// detachSysProcAttr puts the child in its own session, so it survives the
// terminal/SSH session that started the parent and has no controlling tty.
func detachSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
