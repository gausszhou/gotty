package terminal

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCurrentWorkDirReadsProcCwd verifies the Linux procfs probe used for
// new-tab cwd inheritance returns the live directory of a process.
func TestCurrentWorkDirReadsProcCwd(t *testing.T) {
	want, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %s", err)
	}
	if resolved, err := filepath.EvalSymlinks(want); err == nil {
		want = resolved
	}

	got, err := currentWorkDir(os.Getpid())
	if err != nil {
		t.Fatalf("currentWorkDir(self): %s", err)
	}
	if resolved, err := filepath.EvalSymlinks(got); err == nil {
		got = resolved
	}
	if got != want {
		t.Fatalf("currentWorkDir(self) = %q, want %q", got, want)
	}

	if _, err := currentWorkDir(0); err == nil {
		t.Fatal("currentWorkDir(0) must fail")
	}
}
