package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestSessionInheritCwdFromSource covers new-tab cwd inheritance
// (docs/feat/0017-session-cwd-inherit.md): the server reads the source
// session's live working directory when creating the child session.
func TestSessionInheritCwdFromSource(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("live process cwd probe is Linux-only")
	}
	cfgRequirePOSIXShell(t)
	ts := cfgNewSessionServer(t, 0)

	dir := t.TempDir()
	wantDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("failed to resolve %q: %s", dir, err)
	}
	otherDir := t.TempDir()
	wantOther, err := filepath.EvalSymlinks(otherDir)
	if err != nil {
		t.Fatalf("failed to resolve %q: %s", otherDir, err)
	}

	// Source shell starts in the server default directory, then cd's into dir,
	// proving the server reads the live cwd rather than the original launch cwd.
	sourceScript := fmt.Sprintf(`cd %s && echo src-cwd-set && sleep 30`, shellQuote(dir))
	sourceBody := cfgShCreateBody(sourceScript, 200, 20)
	sourceID := cfgCreateWithParams(t, ts, sourceBody)
	waitForAgentText(t, ts, sourceID, "src-cwd-set")
	t.Cleanup(func() { destroySessionForTest(t, ts.URL, sourceID) })

	// Child inherits the source session's live cwd.
	childBody := cfgShCreateBody(`echo "child-cwd=$(pwd -P)"; echo inherit-done`, 200, 20)
	childBody["inherit_cwd_from"] = sourceID
	childID := cfgCreateWithParams(t, ts, childBody)
	waitForAgentText(t, ts, childID, "inherit-done")
	status, screen := doGet(t, ts.URL+"/api/sessions/"+childID+"/screen")
	if status != http.StatusOK {
		t.Fatalf("screen: status %d (want %d)", status, http.StatusOK)
	}
	if !strings.Contains(screen, "child-cwd="+wantDir) {
		t.Fatalf("screen missing inherited cwd %q; screen:\n%s", wantDir, screen)
	}

	// Explicit cwd takes precedence over inheritance.
	explicitBody := cfgShCreateBody(`echo "explicit-cwd=$(pwd -P)"; echo explicit-done`, 200, 20)
	explicitBody["cwd"] = otherDir
	explicitBody["inherit_cwd_from"] = sourceID
	explicitID := cfgCreateWithParams(t, ts, explicitBody)
	waitForAgentText(t, ts, explicitID, "explicit-done")
	status, screen = doGet(t, ts.URL+"/api/sessions/"+explicitID+"/screen")
	if status != http.StatusOK {
		t.Fatalf("screen: status %d (want %d)", status, http.StatusOK)
	}
	if !strings.Contains(screen, "explicit-cwd="+wantOther) {
		t.Fatalf("screen missing explicit cwd %q; screen:\n%s", wantOther, screen)
	}

	// Missing source id is best-effort: creation succeeds and falls back to
	// the normal default (the user's home directory here).
	fallbackBody := cfgShCreateBody(`echo "fallback-cwd=$(pwd -P)"; echo fallback-done`, 200, 20)
	fallbackBody["inherit_cwd_from"] = "zzzzzzzzzzzzzzzz"
	fallbackID := cfgCreateWithParams(t, ts, fallbackBody)
	waitForAgentText(t, ts, fallbackID, "fallback-done")
	status, screen = doGet(t, ts.URL+"/api/sessions/"+fallbackID+"/screen")
	if status != http.StatusOK {
		t.Fatalf("screen: status %d (want %d)", status, http.StatusOK)
	}
	home, err := os.UserHomeDir()
	if err == nil {
		if resolved, err := filepath.EvalSymlinks(home); err == nil {
			home = resolved
		}
		if !strings.Contains(screen, "fallback-cwd="+home) {
			t.Fatalf("screen missing fallback cwd %q; screen:\n%s", home, screen)
		}
	}
}

func TestValidateInheritCwdFrom(t *testing.T) {
	ts := cfgNewSessionServer(t, 0)
	cmd, args := cfgQuickCommand(t)
	body := createSessionRequest{
		Command:        cmd,
		Args:           args,
		InheritCwdFrom: "not-a-valid-id",
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("failed to encode request: %s", err)
	}
	status, msg := cfgCreateStatus(t, ts, raw)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d (want %d), error %q", status, http.StatusBadRequest, msg)
	}
	if !strings.Contains(msg, "inherit_cwd_from") {
		t.Fatalf("error = %q, want it to mention inherit_cwd_from", msg)
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func destroySessionForTest(t *testing.T, baseURL, id string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, baseURL+"/api/sessions/"+id, nil)
	if err != nil {
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}
