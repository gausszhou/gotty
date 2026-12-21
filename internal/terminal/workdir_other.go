//go:build !linux

package terminal

import "errors"

// errWorkDirUnavailable is returned on platforms without a procfs-style view
// of another process's working directory. Callers treat this as best-effort
// and fall back to the normal default directory.
var errWorkDirUnavailable = errors.New("current working directory is unavailable on this platform")

func currentWorkDir(int) (string, error) {
	return "", errWorkDirUnavailable
}
