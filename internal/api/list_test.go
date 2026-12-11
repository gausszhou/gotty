package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	testDevA = "dddddddddddddddd"
	testDevB = "eeeeeeeeeeeeeeee"
)

// createWithClient posts a session with an optional X-Gotty-Client header and
// asserts the response status.
func createWithClient(t *testing.T, ts *httptest.Server, body, clientID string, wantStatus int) map[string]interface{} {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions", strings.NewReader(body))
	if err != nil {
		t.Fatalf("failed to build request: %s", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if clientID != "" {
		req.Header.Set(clientIDHeader, clientID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("failed to create session: %s", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("unexpected status: %d (want %d), body: %s", resp.StatusCode, wantStatus, data)
	}
	var result map[string]interface{}
	_ = json.Unmarshal(data, &result)
	return result
}

// listSessions issues GET /api/sessions with an optional device header.
func listSessions(t *testing.T, ts *httptest.Server, clientID string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/sessions", nil)
	if err != nil {
		t.Fatalf("failed to build request: %s", err)
	}
	if clientID != "" {
		req.Header.Set(clientIDHeader, clientID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("failed to list sessions: %s", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func TestListSessionsScopedByDevice(t *testing.T) {
	ts, _ := newTestServer(t, nil)

	const (
		idA = "a00000000000000a"
		idB = "a00000000000000b"
		idW = "a00000000000000c"
	)
	createWithClient(t, ts, `{"id":"`+idA+`","command":"sh","args":["-c","sleep 30"]}`, testDevA, http.StatusCreated)
	createWithClient(t, ts, `{"id":"`+idB+`","command":"sh","args":["-c","sleep 30"]}`, testDevB, http.StatusCreated)
	// No header: a web / curl session, unowned — never listed.
	createWithClient(t, ts, `{"id":"`+idW+`","command":"sh","args":["-c","sleep 30"]}`, "", http.StatusCreated)

	decode := func(body []byte) listSessionsResponse {
		t.Helper()
		var resp listSessionsResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatalf("invalid list response: %s (%s)", err, body)
		}
		return resp
	}

	status, body := listSessions(t, ts, testDevA)
	if status != http.StatusOK {
		t.Fatalf("list status = %d, want 200", status)
	}
	got := decode(body)
	if len(got.Sessions) != 1 || got.Sessions[0].ID != idA {
		t.Fatalf("device A list = %+v, want only %s", got.Sessions, idA)
	}

	status, body = listSessions(t, ts, testDevB)
	if status != http.StatusOK {
		t.Fatalf("list status = %d, want 200", status)
	}
	got = decode(body)
	if len(got.Sessions) != 1 || got.Sessions[0].ID != idB {
		t.Fatalf("device B list = %+v, want only %s", got.Sessions, idB)
	}

	// An unknown device gets an empty array, not null and not other sessions.
	status, body = listSessions(t, ts, "ffffffffffffffff")
	if status != http.StatusOK {
		t.Fatalf("unknown device status = %d, want 200", status)
	}
	if strings.TrimSpace(string(body)) != `{"sessions":[]}` {
		t.Fatalf("unknown device body = %s, want an empty array", body)
	}

	// The list is device-scoped: there is deliberately no all-sessions form.
	status, _ = listSessions(t, ts, "")
	if status != http.StatusBadRequest {
		t.Fatalf("headerless list status = %d, want 400", status)
	}
	status, _ = listSessions(t, ts, "short")
	if status != http.StatusBadRequest {
		t.Fatalf("invalid client id status = %d, want 400", status)
	}
}

func TestCreateSessionRejectsInvalidClientID(t *testing.T) {
	ts, manager := newTestServer(t, nil)
	before := manager.Count()

	createWithClient(t, ts, `{"command":"sh"}`, "not-a-client-id", http.StatusBadRequest)
	if after := manager.Count(); after != before {
		t.Fatalf("invalid client id created a session: %d -> %d", before, after)
	}
}
