package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gausszhou/gotty/internal/utils"
)

func TestEnsureClientIDCreatesStableFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(clientIDEnv, "")

	id, err := ensureClientID()
	if err != nil {
		t.Fatalf("ensureClientID: %s", err)
	}
	if !utils.IsValidSessionID(id) {
		t.Fatalf("generated client id %q is not 16 base36 chars", id)
	}

	path := filepath.Join(home, ".gotty", "client-id")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("client id file missing: %s", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("client id file mode = %v, want 0600", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read client id: %s", err)
	}
	if strings.TrimSpace(string(data)) != id {
		t.Fatalf("file content = %q, want %q", data, id)
	}

	again, err := ensureClientID()
	if err != nil {
		t.Fatalf("second ensureClientID: %s", err)
	}
	if again != id {
		t.Fatalf("client id changed on second call: %q -> %q", id, again)
	}
}

func TestEnsureClientIDEnvOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const override = "kkkkkkkkkkkkkkkk"
	t.Setenv(clientIDEnv, override)

	id, err := ensureClientID()
	if err != nil {
		t.Fatalf("ensureClientID: %s", err)
	}
	if id != override {
		t.Fatalf("client id = %q, want the env override", id)
	}
	if _, err := os.Stat(filepath.Join(home, ".gotty", "client-id")); !os.IsNotExist(err) {
		t.Fatalf("env override must not write the file, stat err = %v", err)
	}

	t.Setenv(clientIDEnv, "too-short")
	if _, err := ensureClientID(); err == nil || !strings.Contains(err.Error(), clientIDEnv) {
		t.Fatalf("invalid override error = %v, want it to name %s", err, clientIDEnv)
	}
}

func TestEnsureClientIDCorruptFileIsAnError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(clientIDEnv, "")

	dir := filepath.Join(home, ".gotty")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %s", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "client-id"), []byte("nope"), 0o600); err != nil {
		t.Fatalf("write: %s", err)
	}

	// Rotating silently would orphan every session created under the old id,
	// so a corrupt file must be reported rather than replaced.
	if _, err := ensureClientID(); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("error = %v, want a corrupt-file error", err)
	}
}
