package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// 请求体在解码前就被限长:后置校验(env/args/title)管不住读取本身。
func TestCreateSessionRejectsOversizedBody(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)

	body := `{"command":"sh","args":["-c","true"],"env":["A=` + strings.Repeat("v", maxCreateBodyBytes) + `"]}`
	status, resp := doJSON(t, http.MethodPost, ts.URL+"/api/sessions", body)
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (%v)", status, resp)
	}
	if msg, _ := resp["error"].(string); !strings.Contains(msg, "too large") {
		t.Fatalf("error = %q, want it to mention the limit", msg)
	}
}

func TestCreateSessionRejectsTooManyArgs(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)

	args := make([]string, maxSessionArgs+1)
	for i := range args {
		args[i] = `"x"`
	}
	body := fmt.Sprintf(`{"command":"sh","args":[%s]}`, strings.Join(args, ","))
	status, resp := doJSON(t, http.MethodPost, ts.URL+"/api/sessions", body)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%v)", status, resp)
	}
	if msg, _ := resp["error"].(string); !strings.Contains(msg, "too many args") {
		t.Fatalf("error = %q, want it to mention the args limit", msg)
	}
}

func TestTitleRejectsOversizedBody(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	id := createAgentSession(t, ts, "sleep 5")

	body := fmt.Sprintf(`{"title":%q}`, strings.Repeat("t", maxSmallBodyBytes+1))
	status, resp := doJSON(t, http.MethodPut, ts.URL+"/api/sessions/"+id+"/title", body)
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 (%v)", status, resp)
	}
}
