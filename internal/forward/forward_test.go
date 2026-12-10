package forward

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %s", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// startEcho accepts connections and echoes everything back until EOF.
func startEcho(t *testing.T) int {
	return startEchoOn(t, "127.0.0.1")
}

func startEchoOn(t *testing.T, host string) int {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatalf("echo listen on %s: %s", host, err)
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

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestResolveTargetHost(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1":     "127.0.0.1",
		"192.168.4.198": "192.168.4.198",
		"::1":           "::1",
		"":              LoopbackHost,
		"0.0.0.0":       LoopbackHost,
		"::":            LoopbackHost,
		"[::]":          LoopbackHost,
	}
	for listen, want := range cases {
		if got := ResolveTargetHost(listen); got != want {
			t.Errorf("ResolveTargetHost(%q) = %q, want %q", listen, got, want)
		}
	}
}

func TestValidate(t *testing.T) {
	valid := []Spec{{ListenPort: 2222, TargetPort: 22}}
	cases := []struct {
		name    string
		specs   []Spec
		webPort int
		wantErr string
	}{
		{"valid", valid, 9049, ""},
		{"empty", nil, 9049, ""},
		{"listen low", []Spec{{ListenPort: 0, TargetPort: 22}}, 9049, "listen_port 0 out of range"},
		{"listen high", []Spec{{ListenPort: 70000, TargetPort: 22}}, 9049, "listen_port 70000 out of range"},
		{"target low", []Spec{{ListenPort: 2222, TargetPort: 0}}, 9049, "target_port 0 out of range"},
		{"target high", []Spec{{ListenPort: 2222, TargetPort: 70000}}, 9049, "target_port 70000 out of range"},
		{"duplicate", []Spec{{ListenPort: 2222, TargetPort: 22}, {ListenPort: 2222, TargetPort: 80}}, 9049, "duplicate listen_port 2222"},
		{"web port", []Spec{{ListenPort: 9049, TargetPort: 22}}, 9049, "is the web server port"},
		{"web port unknown", []Spec{{ListenPort: 9049, TargetPort: 22}}, 0, ""},
		{"named", []Spec{{Name: "SSH", ListenPort: 2222, TargetPort: 22}}, 9049, ""},
		{"name too long", []Spec{{Name: strings.Repeat("x", MaxNameRunes+1), ListenPort: 2222, TargetPort: 22}}, 9049, "longer than 64"},
		{"name newline", []Spec{{Name: "a\nb", ListenPort: 2222, TargetPort: 22}}, 9049, "line breaks"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.specs, tc.webPort)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %s", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "forwards.json")
	store := NewStore(path)

	specs, err := store.Load()
	if err != nil || specs != nil {
		t.Fatalf("load missing: specs=%v err=%v", specs, err)
	}

	want := []Spec{{Name: "SSH", ListenPort: 2222, TargetPort: 22}, {ListenPort: 8080, TargetPort: 80}}
	if err := store.Save(want); err != nil {
		t.Fatalf("save: %s", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %s", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("file mode = %04o, want 0600", mode)
	}

	got, err := store.Load()
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}

	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write corrupt: %s", err)
	}
	if _, err := store.Load(); err == nil || !strings.Contains(err.Error(), "parse") {
		t.Fatalf("corrupt file error = %v", err)
	}

	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("truncate: %s", err)
	}
	if specs, err := store.Load(); err != nil || specs != nil {
		t.Fatalf("empty file: specs=%v err=%v", specs, err)
	}
}

// TestRenameKeepsConnections guards the routing-only comparison in Replace:
// editing a label must not rebind the listener, because that would drop live
// sessions (an SSH login through the mapping) for a cosmetic change.
func TestRenameKeepsConnections(t *testing.T) {
	targetPort := startEcho(t)
	listenPort := freePort(t)
	store := NewStore(filepath.Join(t.TempDir(), "forwards.json"))
	spec := Spec{Name: "old", ListenPort: listenPort, TargetPort: targetPort}

	m := NewManager("127.0.0.1", "127.0.0.1", 0, store, []Spec{spec})
	t.Cleanup(m.Close)
	if statuses := m.Start(); len(statuses) != 1 || !statuses[0].Active {
		t.Fatalf("start statuses = %+v", statuses)
	}

	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort)))
	if err != nil {
		t.Fatalf("dial mapped port: %s", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatalf("write: %s", err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %s", err)
	}

	renamed := spec
	renamed.Name = "new"
	statuses, err := m.Replace([]Spec{renamed})
	if err != nil {
		t.Fatalf("replace renamed: %s", err)
	}
	if len(statuses) != 1 || statuses[0].Name != "new" || !statuses[0].Active {
		t.Fatalf("statuses after rename = %+v", statuses)
	}

	// The pre-rename connection is still forwarded.
	if _, err := conn.Write([]byte("pong")); err != nil {
		t.Fatalf("write after rename: %s", err)
	}
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "pong" {
		t.Fatalf("echo after rename = %q, err=%v", buf, err)
	}
}

func TestProbe(t *testing.T) {
	targetPort := startEcho(t)
	listenPort := freePort(t)
	store := NewStore("")
	spec := Spec{Name: "echo", ListenPort: listenPort, TargetPort: targetPort}

	m := NewManager("127.0.0.1", "127.0.0.1", 0, store, []Spec{spec})
	t.Cleanup(m.Close)
	if statuses := m.Start(); len(statuses) != 1 || !statuses[0].Active {
		t.Fatalf("start statuses = %+v", statuses)
	}

	result, err := m.Probe(listenPort)
	if err != nil {
		t.Fatalf("probe live target: %s", err)
	}
	if want := net.JoinHostPort("127.0.0.1", strconv.Itoa(targetPort)); result.Target != want {
		t.Fatalf("probe target = %q, want %q", result.Target, want)
	}
	if result.Latency <= 0 {
		t.Fatalf("probe latency = %s, want > 0", result.Latency)
	}

	// A closed target port is reported, not swallowed.
	deadPort := freePort(t)
	if _, err := m.Replace([]Spec{{ListenPort: listenPort, TargetPort: deadPort}}); err != nil {
		t.Fatalf("replace dead target: %s", err)
	}
	if _, err := m.Probe(listenPort); err == nil {
		t.Fatal("probe of closed target returned no error")
	}

	// Unknown mappings are distinguishable from dial failures.
	if _, err := m.Probe(freePort(t)); !errors.Is(err, ErrNoMapping) {
		t.Fatalf("probe unknown port error = %v, want ErrNoMapping", err)
	}
}

func TestMemoryStoreIsNoop(t *testing.T) {
	store := NewStore("")
	if err := store.Save([]Spec{{ListenPort: 2222, TargetPort: 22}}); err != nil {
		t.Fatalf("memory save: %s", err)
	}
	if specs, err := store.Load(); err != nil || specs != nil {
		t.Fatalf("memory load: specs=%v err=%v", specs, err)
	}
}

func TestForwardTrafficAndConnections(t *testing.T) {
	targetPort := startEcho(t)
	listenPort := freePort(t)
	store := NewStore(filepath.Join(t.TempDir(), "forwards.json"))

	m := NewManager("127.0.0.1", "127.0.0.1", 0, store, []Spec{{ListenPort: listenPort, TargetPort: targetPort}})
	t.Cleanup(m.Close)

	statuses := m.Start()
	if len(statuses) != 1 || !statuses[0].Active {
		t.Fatalf("start statuses = %+v", statuses)
	}

	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort)))
	if err != nil {
		t.Fatalf("dial mapped port: %s", err)
	}
	defer conn.Close()

	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatalf("write: %s", err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %s", err)
	}
	if string(buf) != "ping" {
		t.Fatalf("echo = %q", buf)
	}

	waitFor(t, "connection counter", func() bool {
		s := m.Status()
		return len(s) == 1 && s[0].Connections == 1
	})

	// Removing the mapping drops the active connection and frees the port.
	statuses, err = m.Replace(nil)
	if err != nil {
		t.Fatalf("replace empty: %s", err)
	}
	if len(statuses) != 0 {
		t.Fatalf("statuses after clear = %+v", statuses)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("connection still readable after mapping removed")
	}
	if _, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort)), 200*time.Millisecond); err == nil {
		t.Fatal("mapped port still accepting after removal")
	}
}

func TestHalfClosePropagates(t *testing.T) {
	// The target reads until EOF, then answers; the client half-closes its
	// write side and must still receive the answer.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("target listen: %s", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = io.Copy(io.Discard, c)
		_, _ = c.Write([]byte("done"))
	}()
	targetPort := ln.Addr().(*net.TCPAddr).Port
	listenPort := freePort(t)

	m := NewManager("127.0.0.1", "127.0.0.1", 0, NewStore(""), []Spec{{ListenPort: listenPort, TargetPort: targetPort}})
	t.Cleanup(m.Close)
	if statuses := m.Start(); len(statuses) != 1 || !statuses[0].Active {
		t.Fatalf("start statuses = %+v", statuses)
	}

	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort)))
	if err != nil {
		t.Fatalf("dial: %s", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("x")); err != nil {
		t.Fatalf("write: %s", err)
	}
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatalf("close write: %s", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read after half-close: %s", err)
	}
	if string(got) != "done" {
		t.Fatalf("answer = %q", got)
	}
}

func TestTargetHostIsUsed(t *testing.T) {
	// Bind the echo target to 127.0.0.2 so a dial to 127.0.0.1 cannot reach
	// it: success proves the manager uses the configured target host rather
	// than a hardcoded loopback default.
	probe, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skipf("127.0.0.2 not available: %s", err)
	}
	_ = probe.Close()

	targetPort := startEchoOn(t, "127.0.0.2")
	listenPort := freePort(t)
	m := NewManager("127.0.0.1", "127.0.0.2", 0, NewStore(""), []Spec{{ListenPort: listenPort, TargetPort: targetPort}})
	t.Cleanup(m.Close)
	if statuses := m.Start(); len(statuses) != 1 || !statuses[0].Active {
		t.Fatalf("start statuses = %+v", statuses)
	}

	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort)))
	if err != nil {
		t.Fatalf("dial mapped port: %s", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ok")); err != nil {
		t.Fatalf("write: %s", err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %s", err)
	}
	if string(buf) != "ok" {
		t.Fatalf("echo = %q", buf)
	}
}

func TestBindFailureIsPerEntry(t *testing.T) {
	targetPort := startEcho(t)
	busyPort := freePort(t)

	// Hold the port so the mapping cannot bind.
	hold, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(busyPort)))
	if err != nil {
		t.Fatalf("hold port: %s", err)
	}
	t.Cleanup(func() { _ = hold.Close() })

	goodPort := freePort(t)
	path := filepath.Join(t.TempDir(), "forwards.json")
	store := NewStore(path)
	m := NewManager("127.0.0.1", "127.0.0.1", 0, store, nil)
	t.Cleanup(m.Close)
	m.Start()

	statuses, err := m.Replace([]Spec{
		{ListenPort: busyPort, TargetPort: targetPort},
		{ListenPort: goodPort, TargetPort: targetPort},
	})
	if err != nil {
		t.Fatalf("replace: %s", err)
	}
	if len(statuses) != 2 {
		t.Fatalf("statuses = %+v", statuses)
	}
	if statuses[0].Active || statuses[0].Error == "" {
		t.Fatalf("busy port should be inactive with an error: %+v", statuses[0])
	}
	if !statuses[1].Active {
		t.Fatalf("good port should be active: %+v", statuses[1])
	}

	// The requested list (including the failed row) is persisted for retry.
	got, err := store.Load()
	if err != nil {
		t.Fatalf("load: %s", err)
	}
	if len(got) != 2 || got[0].ListenPort != busyPort || got[1].ListenPort != goodPort {
		t.Fatalf("persisted = %+v", got)
	}
}

func TestCloseDropsConnections(t *testing.T) {
	targetPort := startEcho(t)
	listenPort := freePort(t)
	m := NewManager("127.0.0.1", "127.0.0.1", 0, NewStore(""), []Spec{{ListenPort: listenPort, TargetPort: targetPort}})
	if statuses := m.Start(); len(statuses) != 1 || !statuses[0].Active {
		t.Fatalf("start statuses = %+v", statuses)
	}

	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(listenPort)))
	if err != nil {
		t.Fatalf("dial: %s", err)
	}
	defer conn.Close()
	waitFor(t, "connection counter", func() bool {
		s := m.Status()
		return len(s) == 1 && s[0].Connections == 1
	})

	m.Close()

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection still readable after Close")
	}
	if _, err := m.Replace(nil); err != ErrClosed {
		t.Fatalf("Replace after Close = %v, want ErrClosed", err)
	}
}
