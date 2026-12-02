package api

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gausszhou/gotty/internal/session"
	"github.com/gausszhou/gotty/internal/terminal"
)

// errPingFailed stands in for a ping whose pong never arrived (timeout or
// write error); the watchdog only cares that it is an error.
var errPingFailed = errors.New("ping failed")

// fakePinger answers each Ping with the next scripted result (nil after the
// script runs out), so the miss/reset logic can be exercised without a socket.
type fakePinger struct {
	results []error
	calls   atomic.Int32
}

func (f *fakePinger) Ping(ctx context.Context) error {
	i := int(f.calls.Add(1)) - 1
	if i < len(f.results) {
		return f.results[i]
	}
	return nil
}

func TestKeepaliveOrDefaultUsesDefaultsForZeroValue(t *testing.T) {
	srv := &Server{}
	if got := srv.keepaliveOrDefault(); got != defaultKeepalive {
		t.Fatalf("zero-value config = %+v, want %+v", got, defaultKeepalive)
	}
	custom := keepaliveConfig{interval: time.Millisecond, timeout: 2 * time.Millisecond, misses: 5}
	srv.keepalive = custom
	if got := srv.keepaliveOrDefault(); got != custom {
		t.Fatalf("override = %+v, want %+v", got, custom)
	}
}

func TestWatchConnectionToleratesIsolatedMisses(t *testing.T) {
	// Alternating fail/ok: the counter resets on every success, so the peer is
	// never declared dead no matter how long this runs.
	p := &fakePinger{results: []error{errPingFailed, nil, errPingFailed, nil, errPingFailed, nil, errPingFailed, nil, errPingFailed, nil}}
	cfg := keepaliveConfig{interval: time.Millisecond, timeout: time.Millisecond, misses: 2}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	dead := make(chan int, 1)
	go watchConnection(ctx, p, cfg, func(misses int) { dead <- misses })

	select {
	case misses := <-dead:
		t.Fatalf("isolated misses declared the peer dead (misses=%d)", misses)
	case <-ctx.Done():
	}
	if p.calls.Load() < 4 {
		t.Fatalf("only %d pings issued, the scenario was too short to prove anything", p.calls.Load())
	}
}

func TestWatchConnectionDeclaresDeadAfterConsecutiveMisses(t *testing.T) {
	p := &fakePinger{results: []error{errPingFailed, errPingFailed, errPingFailed}}
	cfg := keepaliveConfig{interval: time.Millisecond, timeout: time.Millisecond, misses: 2}

	dead := make(chan int, 1)
	done := make(chan struct{})
	go func() {
		watchConnection(context.Background(), p, cfg, func(misses int) { dead <- misses })
		close(done)
	}()

	select {
	case misses := <-dead:
		if misses != cfg.misses {
			t.Fatalf("misses = %d, want %d", misses, cfg.misses)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watchConnection did not report a dead peer")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchConnection did not return after onDead")
	}
	if got := p.calls.Load(); got != int32(cfg.misses) {
		t.Fatalf("pings = %d, want %d (must stop at the limit)", got, cfg.misses)
	}
}

func TestWatchConnectionStopsWhenContextCancelled(t *testing.T) {
	p := &fakePinger{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		// interval far in the future: only ctx cancellation can end this.
		watchConnection(ctx, p, keepaliveConfig{interval: time.Hour, timeout: time.Millisecond, misses: 2}, func(int) {
			t.Error("cancelled watchdog must not declare the peer dead")
		})
		close(done)
	}()

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchConnection did not return after ctx cancellation")
	}
}

// newKeepaliveTestServer is newTestServer plus a shortened keepalive config, so
// half-open detection can be observed in milliseconds instead of 20+ seconds.
func newKeepaliveTestServer(t *testing.T) (*httptest.Server, *session.Manager) {
	t.Helper()

	options := &Options{
		Address:        "127.0.0.1",
		Port:           "0",
		TitleFormat:    "test-title",
		PermitWrite:    true,
		DefaultArgs:    []string{},
		TitleVariables: map[string]interface{}{"hostname": "testhost"},
	}

	manager := session.NewManager()
	ctx, cancel := context.WithCancel(context.Background())
	manager.Start(ctx)
	t.Cleanup(cancel)

	srv, err := New(manager, options)
	if err != nil {
		t.Fatalf("failed to create server: %s", err)
	}
	// timeout > interval is deliberate: the check is sequential, so a slow
	// round trip must not be counted twice.
	srv.keepalive = keepaliveConfig{interval: 150 * time.Millisecond, timeout: time.Second, misses: 2}

	ts := httptest.NewServer(srv.setupHandlers())
	t.Cleanup(ts.Close)
	return ts, manager
}

// TestHalfOpenClientReleasesSession is the acceptance test for server-side
// liveness: a client that stops reading also stops answering control pings
// (coder/websocket only answers them on the read path), which is exactly the
// half-open case. The watchdog must close the connection and the session must
// fall back to IDLE so Manager's idle expiry can reclaim it.
func TestHalfOpenClientReleasesSession(t *testing.T) {
	monSkipUnlessShellAvailable(t)

	ts, manager := newKeepaliveTestServer(t)
	created := createSession(t, ts, `{"command":"sh","args":["-c","sleep 30"]}`)
	sid, _ := created["id"].(string)

	conn := dialMultiplex(t, ts)
	defer conn.CloseNow()

	sendRoute(t, conn, sid, terminal.Attach, nil)
	readRouteUntil(t, conn, terminal.AttachOK)

	// From here on we never Read: no pongs go back, the server sees a peer that
	// is connected at the TCP level but silent.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		sess, err := manager.Get(sid)
		if err != nil {
			t.Fatalf("session disappeared: %s", err)
		}
		if sess.State() == session.StateIdle {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	sess, _ := manager.Get(sid)
	t.Fatalf("session state = %v after the client stopped answering pings, want idle", sess.State())
}

// TestKeepaliveKeepsReadingClientAttached is the control group: a client that
// keeps reading auto-answers control pings, so it must not be declared dead.
func TestKeepaliveKeepsReadingClientAttached(t *testing.T) {
	monSkipUnlessShellAvailable(t)

	ts, manager := newKeepaliveTestServer(t)
	created := createSession(t, ts, `{"command":"sh","args":["-c","sleep 30"]}`)
	sid, _ := created["id"].(string)

	conn := dialMultiplex(t, ts)
	defer conn.CloseNow()

	sendRoute(t, conn, sid, terminal.Attach, nil)
	readRouteUntil(t, conn, terminal.AttachOK)

	// Drain everything: reading is what makes the library answer pings.
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		for {
			_, r, err := conn.Reader(context.Background())
			if err != nil {
				return
			}
			if _, err := io.Copy(io.Discard, r); err != nil {
				return
			}
		}
	}()

	// Several ping rounds at 150ms; a reading client must survive them all.
	time.Sleep(time.Second)

	sess, err := manager.Get(sid)
	if err != nil {
		t.Fatalf("session disappeared: %s", err)
	}
	if sess.State() != session.StateRunning {
		t.Fatalf("session state = %v, want %v: a reading client must not be declared dead", sess.State(), session.StateRunning)
	}
}
