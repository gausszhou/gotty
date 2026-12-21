package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestSessionLockEndpoint covers PUT /api/sessions/{id}/lock and that the
// flag is exposed by both GET /api/sessions/{id} and POST /api/sessions/status
// (the UI's poll source).
func TestSessionLockEndpoint(t *testing.T) {
	ts, _ := newTestServer(t, nil)
	created := createSession(t, ts, `{"command":"cat"}`)
	id := created["id"].(string)
	if locked, _ := created["locked"].(bool); locked {
		t.Fatal("new session must not be locked")
	}

	status, resp := doJSON(t, http.MethodPut, ts.URL+"/api/sessions/"+id+"/lock", `{"locked":true}`)
	if status != http.StatusOK || resp["locked"] != true {
		t.Fatalf("lock: status=%d resp=%v", status, resp)
	}

	getResp, err := http.Get(ts.URL + "/api/sessions/" + id)
	if err != nil {
		t.Fatalf("GET session: %v", err)
	}
	var desc map[string]interface{}
	if err := json.NewDecoder(getResp.Body).Decode(&desc); err != nil {
		getResp.Body.Close()
		t.Fatalf("decode session: %v", err)
	}
	getResp.Body.Close()
	if desc["locked"] != true {
		t.Fatalf("GET session locked = %v, want true", desc["locked"])
	}

	poll := postStatus(t, ts, []string{id})
	if !poll.Sessions[id].Locked {
		t.Fatal("status poll should expose locked=true")
	}

	status, resp = doJSON(t, http.MethodPut, ts.URL+"/api/sessions/"+id+"/lock", `{"locked":false}`)
	if status != http.StatusOK || resp["locked"] != false {
		t.Fatalf("unlock: status=%d resp=%v", status, resp)
	}
	if postStatus(t, ts, []string{id}).Sessions[id].Locked {
		t.Fatal("status poll should expose locked=false after unlock")
	}

	status, _ = doJSON(t, http.MethodPut, ts.URL+"/api/sessions/zzzzzzzzzzzzzzzz/lock", `{"locked":true}`)
	if status != http.StatusNotFound {
		t.Fatalf("unknown session lock status = %d, want 404", status)
	}
	status, _ = doJSON(t, http.MethodPut, ts.URL+"/api/sessions/"+id+"/lock", `{`)
	if status != http.StatusBadRequest {
		t.Fatalf("invalid lock body status = %d, want 400", status)
	}
	status, _ = doJSON(t, http.MethodPut, ts.URL+"/api/sessions/"+id+"/lock", `{}`)
	if status != http.StatusBadRequest {
		t.Fatalf("missing locked field status = %d, want 400", status)
	}
}
