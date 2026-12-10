package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gausszhou/gotty/internal/forward"
)

func reservePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %s", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func startEchoTarget(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("echo listen: %s", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func newForwardTestServer(t *testing.T, modify func(*Options)) (*httptest.Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "forwards.json")
	ts, _ := newTestServer(t, func(o *Options) {
		o.EnableForwards = true
		o.ForwardsFile = path
		if modify != nil {
			modify(o)
		}
	})
	return ts, path
}

func doForwardJSON(t *testing.T, method, url, body string, headers map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("build request: %s", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %s", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %s", err)
	}
	return resp.StatusCode, data
}

func decodeForwards(t *testing.T, data []byte) forwardsResponse {
	t.Helper()
	var resp forwardsResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		t.Fatalf("decode forwards response %q: %s", data, err)
	}
	return resp
}

func TestGetForwardsEmpty(t *testing.T) {
	ts, _ := newForwardTestServer(t, nil)
	code, data := doForwardJSON(t, http.MethodGet, ts.URL+"/api/forwards", "", nil)
	if code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", code, data)
	}
	resp := decodeForwards(t, data)
	if resp.ListenAddress != "127.0.0.1" || resp.TargetAddress != "127.0.0.1" {
		t.Fatalf("addresses = %q -> %q", resp.ListenAddress, resp.TargetAddress)
	}
	if len(resp.Forwards) != 0 {
		t.Fatalf("forwards = %+v, want empty", resp.Forwards)
	}
}

func TestGetForwardsSharesListenAddress(t *testing.T) {
	const addr = "192.0.2.10"
	ts, _ := newForwardTestServer(t, func(o *Options) { o.Address = addr })
	code, data := doForwardJSON(t, http.MethodGet, ts.URL+"/api/forwards", "", nil)
	if code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", code, data)
	}
	resp := decodeForwards(t, data)
	if resp.ListenAddress != addr || resp.TargetAddress != addr {
		t.Fatalf("addresses = %q -> %q, want both %q", resp.ListenAddress, resp.TargetAddress, addr)
	}
}

func TestGetForwardsResolvesAddressKeywords(t *testing.T) {
	cases := []struct {
		value      string
		wantListen string
		wantTarget string
	}{
		{"localhost", "127.0.0.1", "127.0.0.1"},
		// A wildcard listen has no meaningful dial target; loopback is used.
		{"all", "0.0.0.0", "127.0.0.1"},
	}
	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			ts, _ := newForwardTestServer(t, func(o *Options) { o.Address = tc.value })
			code, data := doForwardJSON(t, http.MethodGet, ts.URL+"/api/forwards", "", nil)
			if code != http.StatusOK {
				t.Fatalf("GET status = %d, body = %s", code, data)
			}
			resp := decodeForwards(t, data)
			if resp.ListenAddress != tc.wantListen || resp.TargetAddress != tc.wantTarget {
				t.Fatalf("addresses = %q -> %q, want %q -> %q",
					resp.ListenAddress, resp.TargetAddress, tc.wantListen, tc.wantTarget)
			}
		})
	}
}

func TestPutForwardsAppliesAndPersists(t *testing.T) {
	targetPort := startEchoTarget(t)
	listenPort := reservePort(t)
	ts, path := newForwardTestServer(t, nil)

	body := fmt.Sprintf(`{"forwards":[{"listen_port":%d,"target_port":%d}]}`, listenPort, targetPort)
	code, data := doForwardJSON(t, http.MethodPut, ts.URL+"/api/forwards", body, nil)
	if code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", code, data)
	}
	resp := decodeForwards(t, data)
	if len(resp.Forwards) != 1 || !resp.Forwards[0].Active {
		t.Fatalf("PUT response = %+v", resp.Forwards)
	}

	// The mapping actually forwards bytes.
	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort)))
	if err != nil {
		t.Fatalf("dial mapped port: %s", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("hi")); err != nil {
		t.Fatalf("write: %s", err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %s", err)
	}
	if string(buf) != "hi" {
		t.Fatalf("echo = %q", buf)
	}

	// It is persisted for the next start.
	specs, err := forward.NewStore(path).Load()
	if err != nil {
		t.Fatalf("load persisted: %s", err)
	}
	if len(specs) != 1 || specs[0].ListenPort != listenPort || specs[0].TargetPort != targetPort {
		t.Fatalf("persisted = %+v", specs)
	}

	// Clearing the list closes the listener and the active connection.
	code, data = doForwardJSON(t, http.MethodPut, ts.URL+"/api/forwards", `{"forwards":[]}`, nil)
	if code != http.StatusOK {
		t.Fatalf("clear status = %d, body = %s", code, data)
	}
	resp = decodeForwards(t, data)
	if len(resp.Forwards) != 0 {
		t.Fatalf("after clear = %+v", resp.Forwards)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("connection still readable after clearing mappings")
	}
}

func TestPutForwardsNameIsTrimmedAndPersisted(t *testing.T) {
	targetPort := startEchoTarget(t)
	listenPort := reservePort(t)
	ts, path := newForwardTestServer(t, nil)

	body := fmt.Sprintf(`{"forwards":[{"name":"  SSH edge  ","listen_port":%d,"target_port":%d}]}`, listenPort, targetPort)
	code, data := doForwardJSON(t, http.MethodPut, ts.URL+"/api/forwards", body, nil)
	if code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", code, data)
	}
	resp := decodeForwards(t, data)
	if len(resp.Forwards) != 1 || resp.Forwards[0].Name != "SSH edge" {
		t.Fatalf("name after PUT = %+v", resp.Forwards)
	}

	specs, err := forward.NewStore(path).Load()
	if err != nil {
		t.Fatalf("load persisted: %s", err)
	}
	if len(specs) != 1 || specs[0].Name != "SSH edge" {
		t.Fatalf("persisted = %+v", specs)
	}

	// A label long enough to break the table is rejected before anything is
	// persisted.
	long := strings.Repeat("x", forward.MaxNameRunes+1)
	body = fmt.Sprintf(`{"forwards":[{"name":%q,"listen_port":%d,"target_port":%d}]}`, long, listenPort, targetPort)
	code, data = doForwardJSON(t, http.MethodPut, ts.URL+"/api/forwards", body, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("long name status = %d, body = %s", code, data)
	}
}

func TestTestForwardProbesTarget(t *testing.T) {
	targetPort := startEchoTarget(t)
	listenPort := reservePort(t)
	ts, _ := newForwardTestServer(t, nil)

	body := fmt.Sprintf(`{"forwards":[{"listen_port":%d,"target_port":%d}]}`, listenPort, targetPort)
	if code, data := doForwardJSON(t, http.MethodPut, ts.URL+"/api/forwards", body, nil); code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", code, data)
	}

	code, data := doForwardJSON(t, http.MethodPost, ts.URL+"/api/forwards/test",
		fmt.Sprintf(`{"listen_port":%d}`, listenPort), nil)
	if code != http.StatusOK {
		t.Fatalf("test status = %d, body = %s", code, data)
	}
	var probe struct {
		OK        bool   `json:"ok"`
		Target    string `json:"target"`
		LatencyMS int64  `json:"latency_ms"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		t.Fatalf("decode probe %q: %s", data, err)
	}
	if want := net.JoinHostPort("127.0.0.1", strconv.Itoa(targetPort)); !probe.OK || probe.Target != want {
		t.Fatalf("probe = %+v, want ok target %s", probe, want)
	}

	// A mapping that is not in the list cannot be tested.
	code, data = doForwardJSON(t, http.MethodPost, ts.URL+"/api/forwards/test",
		fmt.Sprintf(`{"listen_port":%d}`, reservePort(t)), nil)
	if code != http.StatusNotFound {
		t.Fatalf("unknown mapping status = %d, body = %s", code, data)
	}

	// Out-of-range input is a request error.
	code, _ = doForwardJSON(t, http.MethodPost, ts.URL+"/api/forwards/test", `{"listen_port":0}`, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("out-of-range status = %d, want 400", code)
	}
}

func TestTestForwardDisabled(t *testing.T) {
	ts, _ := newTestServer(t, nil)
	code, _ := doForwardJSON(t, http.MethodPost, ts.URL+"/api/forwards/test", `{"listen_port":2222}`, nil)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", code)
	}
}

func TestPutForwardsValidation(t *testing.T) {
	ts, _ := newForwardTestServer(t, func(o *Options) { o.Port = "9049" })

	cases := []struct {
		name string
		body string
	}{
		{"missing field", `{}`},
		{"listen out of range", `{"forwards":[{"listen_port":0,"target_port":22}]}`},
		{"target out of range", `{"forwards":[{"listen_port":2222,"target_port":0}]}`},
		{"duplicate listen", `{"forwards":[{"listen_port":2222,"target_port":22},{"listen_port":2222,"target_port":80}]}`},
		{"web port", `{"forwards":[{"listen_port":9049,"target_port":22}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, data := doForwardJSON(t, http.MethodPut, ts.URL+"/api/forwards", tc.body, nil)
			if code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400, body = %s", code, data)
			}
		})
	}

	// Nothing was persisted by the rejected requests.
	code, data := doForwardJSON(t, http.MethodGet, ts.URL+"/api/forwards", "", nil)
	if code != http.StatusOK {
		t.Fatalf("GET status = %d", code)
	}
	if got := decodeForwards(t, data).Forwards; len(got) != 0 {
		t.Fatalf("rejected requests left state: %+v", got)
	}
}

func TestPutForwardsBindFailureKeepsRow(t *testing.T) {
	busyPort := reservePort(t)
	hold, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(busyPort)))
	if err != nil {
		t.Fatalf("hold port: %s", err)
	}
	t.Cleanup(func() { _ = hold.Close() })

	goodPort := reservePort(t)
	ts, path := newForwardTestServer(t, nil)
	body := fmt.Sprintf(`{"forwards":[{"listen_port":%d,"target_port":22},{"listen_port":%d,"target_port":22}]}`, busyPort, goodPort)
	code, data := doForwardJSON(t, http.MethodPut, ts.URL+"/api/forwards", body, nil)
	if code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", code, data)
	}
	resp := decodeForwards(t, data)
	if len(resp.Forwards) != 2 {
		t.Fatalf("forwards = %+v", resp.Forwards)
	}
	if resp.Forwards[0].Active || resp.Forwards[0].Error == "" {
		t.Fatalf("busy row = %+v, want inactive with error", resp.Forwards[0])
	}
	if !resp.Forwards[1].Active {
		t.Fatalf("good row = %+v, want active", resp.Forwards[1])
	}
	specs, err := forward.NewStore(path).Load()
	if err != nil {
		t.Fatalf("load persisted: %s", err)
	}
	if len(specs) != 2 {
		t.Fatalf("failed row was not persisted: %+v", specs)
	}
}

func TestPutForwardsRejectsCrossSite(t *testing.T) {
	ts, _ := newForwardTestServer(t, nil)
	body := `{"forwards":[{"listen_port":2222,"target_port":22}]}`
	headers := map[string]string{
		"Origin":         "http://evil.example",
		"Sec-Fetch-Site": "cross-site",
	}
	code, data := doForwardJSON(t, http.MethodPut, ts.URL+"/api/forwards", body, headers)
	if code != http.StatusForbidden {
		t.Fatalf("cross-site PUT status = %d, want 403, body = %s", code, data)
	}
}

func TestForwardsDisabled(t *testing.T) {
	ts, _ := newTestServer(t, nil)
	code, _ := doForwardJSON(t, http.MethodGet, ts.URL+"/api/forwards", "", nil)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("GET status = %d, want 503", code)
	}
	code, _ = doForwardJSON(t, http.MethodPut, ts.URL+"/api/forwards", `{"forwards":[]}`, nil)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("PUT status = %d, want 503", code)
	}
}
