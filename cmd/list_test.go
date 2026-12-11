package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func executeListCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := buildAgentListCmd()
	var out strings.Builder
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestListSendsClientIDAndPrintsJSON(t *testing.T) {
	const clientID = "mmmmmmmmmmmmmmmm"
	var gotPath, gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotHeader = r.Header.Get(clientIDHeader)
		_, _ = io.WriteString(w, `{"sessions":[{"id":"abcdefghij012345","state":"running",`+
			`"command":"bash","args":[],"title":"my shell","created_at":"2026-12-11T17:45:00+08:00"}]}`)
	}))
	defer srv.Close()

	t.Setenv(clientIDEnv, clientID)
	out, err := executeListCmd(t, "--server", srv.URL, "--json")
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if gotPath != "/api/sessions" || gotHeader != clientID {
		t.Fatalf("request = GET %s with %s=%q, want /api/sessions with the client id",
			gotPath, clientIDHeader, gotHeader)
	}

	var resp sessionListResponse
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &resp); err != nil {
		t.Fatalf("stdout is not the list JSON: %q (%v)", out, err)
	}
	if len(resp.Sessions) != 1 || resp.Sessions[0].ID != "abcdefghij012345" {
		t.Fatalf("decoded sessions = %+v, want the server payload", resp.Sessions)
	}
}

func TestFormatSessionList(t *testing.T) {
	out := formatSessionList(sessionListResponse{Sessions: []sessionListEntry{
		{ID: "abcdefghij012345", State: "running", Title: "my shell"},
		{ID: "abcdefghij012346", State: "idle", Command: "top", Args: []string{"-d", "2"}},
		{ID: "abcdefghij012347", State: "idle"},
	}})
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines, want 3: %q", len(lines), out)
	}
	for i, want := range []struct{ id, state, name string }{
		{"abcdefghij012345", "running", "my shell"},
		{"abcdefghij012346", "idle", "top -d 2"},
		{"abcdefghij012347", "idle", "-"},
	} {
		if !strings.HasPrefix(lines[i], want.id+"  ") {
			t.Errorf("line %d = %q, want id prefix", i, lines[i])
		}
		if !strings.Contains(lines[i], want.state) || !strings.Contains(lines[i], want.name) {
			t.Errorf("line %d = %q, want state %q and name %q", i, lines[i], want.state, want.name)
		}
	}
}

func TestListRegisteredAtRootAndUnderAgent(t *testing.T) {
	for _, path := range [][]string{{"list"}, {"agent", "list"}} {
		found, _, err := rootCmd.Find(path)
		if err != nil || found == nil || found.Name() != "list" {
			t.Errorf("rootCmd.Find(%v) = %v, %v; want the list command", path, found, err)
		}
	}
}
