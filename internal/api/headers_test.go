package api

import (
	"net/http"
	"strings"
	"testing"
)

// 页面能驱动真实 PTY,必须禁止被其他源 iframe;API 响应不得被缓存。
func TestSecurityHeaders(t *testing.T) {
	ts, _ := newAgentTestServer(t, true, true)

	get := func(path string) http.Header {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.Header
	}

	page := get("/")
	for name, want := range map[string]string{
		"X-Frame-Options":         "SAMEORIGIN",
		"Content-Security-Policy": "frame-ancestors 'self'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
	} {
		if got := page.Get(name); got != want {
			t.Errorf("GET / %s = %q, want %q", name, got, want)
		}
	}

	// API 响应带 no-store(会话 id 与屏幕内容是能力凭证)。
	apiHeaders := get("/api/title")
	if got := apiHeaders.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET /api/title Cache-Control = %q, want no-store", got)
	}

	// 守卫产生的 403 也要带安全头:中间件在守卫外层。
	resp, err := http.Post(ts.URL+"/api/sessions", "application/json",
		strings.NewReader(`{"command":"sh","args":["-c","true"]}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("X-Frame-Options"); got != "SAMEORIGIN" {
		t.Errorf("POST /api/sessions %s = %q, want SAMEORIGIN", "X-Frame-Options", got)
	}
}
