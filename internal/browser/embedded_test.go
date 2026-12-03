package browser

import (
	"net/http"
	"strings"
	"testing"
)

// helper 自己建会话必须带 token;没有 token 的本地 peer 被挡在 exec 之前。
func TestEmbeddedServerGatesSessionCreation(t *testing.T) {
	base, token, shutdown, err := NewEmbeddedServer(nil)
	if err != nil {
		t.Fatalf("NewEmbeddedServer: %v", err)
	}
	defer shutdown()

	if token == "" {
		t.Fatal("embedded server returned an empty create token")
	}

	body := `{"command":"sh","args":["-c","true"]}`
	post := func(token string) int {
		req, err := http.NewRequest(http.MethodPost, base+"/api/sessions", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("X-Gotty-Create-Token", token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	if got := post(""); got != http.StatusForbidden {
		t.Fatalf("create without token = %d, want 403", got)
	}
	if got := post("wrong"); got != http.StatusForbidden {
		t.Fatalf("create with wrong token = %d, want 403", got)
	}
	if got := post(token); got != http.StatusCreated {
		t.Fatalf("create with token = %d, want 201", got)
	}
}
