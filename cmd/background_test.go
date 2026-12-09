package cmd

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestBackgroundLogPath(t *testing.T) {
	got, err := backgroundLogPath("/tmp/gotty.log")
	if err != nil {
		t.Fatalf("backgroundLogPath(/tmp/gotty.log): %s", err)
	}
	if got != "/tmp/gotty.log" {
		t.Fatalf("backgroundLogPath = %q, want /tmp/gotty.log", got)
	}

	// "console only" has no console in the background: reject it explicitly
	// instead of silently dropping every log line.
	for _, empty := range []string{"", "   "} {
		if _, err := backgroundLogPath(empty); err == nil {
			t.Fatalf("backgroundLogPath(%q) should fail", empty)
		}
	}
}

func TestBackgroundLogPathExpandsHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("~ expansion is HOME-based; windows uses a different profile path")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	got, err := backgroundLogPath("~/logs/gotty.log")
	if err != nil {
		t.Fatalf("backgroundLogPath: %s", err)
	}
	if want := filepath.Join(home, "logs", "gotty.log"); got != want {
		t.Fatalf("backgroundLogPath = %q, want %q", got, want)
	}
}

func TestIsBackgroundChild(t *testing.T) {
	t.Setenv(backgroundChildEnv, "1")
	if !isBackgroundChild() {
		t.Fatal("child marker not recognized")
	}
	t.Setenv(backgroundChildEnv, "")
	if isBackgroundChild() {
		t.Fatal("empty marker must not count as the background child")
	}
}
