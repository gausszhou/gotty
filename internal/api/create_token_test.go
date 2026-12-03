package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gausszhou/gotty/internal/session"
)

// 嵌入 helper 的监听在 loopback 上但其他本机主体也能连到:创建会话是 exec 原语,
// 必须有 token 才能过,否则任意本地 peer 都能以服务进程身份执行命令。
func TestCreateSessionRequiresToken(t *testing.T) {
	srv, err := New(session.NewManager(), &Options{
		Address:            "127.0.0.1",
		Port:               "0",
		TitleFormat:        "test-title",
		PermitWrite:        false,
		SessionCreateToken: "sekret-token",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ts := httptest.NewServer(srv.setupHandlers())
	defer ts.Close()

	body := `{"command":"sh","args":["-c","true"]}`
	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"no token", "", http.StatusForbidden},
		{"wrong token", "nope", http.StatusForbidden},
		{"right token", "sekret-token", http.StatusCreated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := map[string]string{"Content-Type": "application/json"}
			if tc.header != "" {
				headers[createTokenHeader] = tc.header
			}
			if got := doWrite(t, http.MethodPost, ts.URL+"/api/sessions", body, headers); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}
}
