package api

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// doWrite posts with explicit Origin/Content-Type/Sec-Fetch-Site headers.
func doWrite(t *testing.T, method, url, body string, headers map[string]string) int {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// REST 写路由只信任浏览器自己附加的请求元数据:同源 Origin + JSON 才放行,
// 跨源或 text/plain 的简单请求必须被挡在解析之前。
func TestWriteGuardBrowserOrigins(t *testing.T) {
	ts, _, srv := newAgentTestServerFull(t, true, true)
	body := `{"command":"sh","args":["-c","true"]}`
	createURL := ts.URL + "/api/sessions"

	json := map[string]string{"Content-Type": "application/json"}

	cases := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"same-origin json", merge(json, map[string]string{"Origin": ts.URL, "Sec-Fetch-Site": "same-origin"}), http.StatusCreated},
		{"cross Origin", merge(json, map[string]string{"Origin": "http://evil.example"}), http.StatusForbidden},
		{"cross Sec-Fetch-Site", merge(json, map[string]string{"Sec-Fetch-Site": "cross-site"}), http.StatusForbidden},
		{"same Origin, text/plain body", merge(map[string]string{"Content-Type": "text/plain"}, map[string]string{"Origin": ts.URL}), http.StatusUnsupportedMediaType},
		{"same Origin, form body", merge(map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, map[string]string{"Origin": ts.URL}), http.StatusUnsupportedMediaType},
		{"malformed content type", merge(map[string]string{"Content-Type": "application/json; ="}, map[string]string{"Origin": ts.URL}), http.StatusUnsupportedMediaType},
		// 非浏览器客户端:没有 Origin,也不要求 JSON Content-Type。
		{"no Origin, text/plain", map[string]string{"Content-Type": "text/plain"}, http.StatusCreated},
		{"no Origin, no content type", nil, http.StatusCreated},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := doWrite(t, http.MethodPost, createURL, body, tc.headers); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}

	// --ws-origin 兼作 REST 的来源白名单:已声明信任的来源不被拦。
	srv.wsOriginMatcher = regexp.MustCompile(`^https://trusted\.example$`)
	if got := doWrite(t, http.MethodPost, createURL, body,
		merge(json, map[string]string{"Origin": "https://trusted.example"})); got != http.StatusCreated {
		t.Fatalf("allowlisted origin status = %d, want 201", got)
	}
	srv.wsOriginMatcher = nil

	// 读路由不受影响。
	if got := doWrite(t, http.MethodGet, ts.URL+"/api/sessions/nope", "", map[string]string{"Origin": "http://evil.example"}); got != http.StatusNotFound {
		t.Fatalf("GET status = %d, want 404", got)
	}
}

// DELETE 没有 body,来源检查同样生效(写方法一律过守卫)。
func TestWriteGuardDeleteCrossOrigin(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)
	id := createAgentSession(t, ts, "sleep 5")

	if got := doWrite(t, http.MethodDelete, ts.URL+"/api/sessions/"+id, "", map[string]string{"Origin": "http://evil.example"}); got != http.StatusForbidden {
		t.Fatalf("cross-origin DELETE status = %d, want 403", got)
	}
	if got := doWrite(t, http.MethodDelete, ts.URL+"/api/sessions/"+id, "", map[string]string{"Origin": ts.URL}); got != http.StatusNoContent {
		t.Fatalf("same-origin DELETE status = %d, want 204", got)
	}
}

func TestSameHost(t *testing.T) {
	cases := []struct {
		origin, host string
		want         bool
	}{
		{"http://127.0.0.1:9049", "127.0.0.1:9049", true},
		{"https://127.0.0.1:9049", "127.0.0.1:9049", true}, // scheme ignored
		{"http://127.0.0.1", "127.0.0.1:80", true},         // default port omitted on one side
		{"http://127.0.0.1:9049", "127.0.0.1:9000", false},
		{"http://evil.example", "127.0.0.1:9049", false},
		{"http://[::1]:9049", "[::1]:9049", true},
		{"not a url", "127.0.0.1:9049", false},
		{"", "127.0.0.1:9049", false},
	}
	for _, tc := range cases {
		if got := sameHost(tc.origin, tc.host); got != tc.want {
			t.Errorf("sameHost(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}
}

func merge(a, b map[string]string) map[string]string {
	out := make(map[string]string, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
