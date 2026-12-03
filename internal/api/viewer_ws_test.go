package api

// Tests for the read-only live viewer channel (mode=viewer):
//   - the browser gets the same raw bytes as an attach (colors included),
//     after a title + geometry + replay + replay-done handshake;
//   - the channel works even when the screen mirror is disabled
//     (--mirror=false), unlike mode=mirror;
//   - a viewer never takes the attach slot: a browser can stay attached and
//     keep exchanging input while a viewer streams.

import (
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/gausszhou/gotty/internal/session"
	"github.com/gausszhou/gotty/internal/terminal"
)

// viewerDial opens the read-only live channel.
func viewerDial(t *testing.T, ts *httptest.Server, id string) *websocket.Conn {
	t.Helper()
	url := fmt.Sprintf("ws%s/ws?session_id=%s&mode=viewer",
		strings.TrimPrefix(ts.URL, "http"), id)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		Subprotocols: terminal.Protocols,
	})
	if err != nil {
		t.Fatalf("failed to dial viewer: %s", err)
	}
	return conn
}

// viewerReadFrame reads one raw single-session frame from a viewer.
func viewerReadFrame(t *testing.T, conn *websocket.Conn) (byte, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	typ, reader, err := conn.Reader(ctx)
	if err != nil {
		t.Fatalf("failed to read viewer frame: %s", err)
	}
	if typ != websocket.MessageBinary {
		t.Fatalf("unexpected viewer message type: %v", typ)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("failed to read viewer payload: %s", err)
	}
	if len(data) == 0 {
		t.Fatal("empty viewer frame")
	}
	return data[0], data[1:]
}

// viewerExpectInit consumes the handshake frames (title, geometry, replay
// output, replay-done) and returns the replayed output.
func viewerExpectInit(t *testing.T, conn *websocket.Conn) string {
	t.Helper()
	typ, _ := viewerReadFrame(t, conn)
	if typ != terminal.SetWindowTitle {
		t.Fatalf("first viewer frame type = %q, want SetWindowTitle", typ)
	}
	typ, payload := viewerReadFrame(t, conn)
	if typ != terminal.ViewerGeometry {
		t.Fatalf("second viewer frame type = %q, want ViewerGeometry", typ)
	}
	geom, err := terminal.DecodeViewerGeometry(payload)
	if err != nil {
		t.Fatalf("failed to decode viewer geometry: %s", err)
	}
	if geom.Cols <= 0 || geom.Rows <= 0 {
		t.Fatalf("viewer geometry = %+v, want a positive size", geom)
	}

	var replay strings.Builder
	for {
		typ, payload := viewerReadFrame(t, conn)
		switch typ {
		case terminal.Output:
			replay.Write(payload)
		case terminal.SetReplayDone:
			return replay.String()
		default:
			t.Fatalf("unexpected viewer init frame type %q", typ)
		}
	}
}

// viewerReadUntil collects Output payloads until they contain want.
func viewerReadUntil(t *testing.T, conn *websocket.Conn, want string) string {
	t.Helper()
	var acc strings.Builder
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		typ, payload := viewerReadFrame(t, conn)
		if typ == terminal.Output {
			acc.Write(payload)
		}
		if strings.Contains(acc.String(), want) {
			return acc.String()
		}
	}
	t.Fatalf("viewer never received %q (got %q)", want, acc.String())
	return ""
}

// TestViewerStreamsRawOutputWithoutMirror is the core of mode=viewer: it works
// with --mirror=false (the channel reads the PTY stream, not the mirror) and
// carries the raw bytes, escape sequences included.
func TestViewerStreamsRawOutputWithoutMirror(t *testing.T) {
	ts, manager := newAgentTestServer(t, false, true)
	id := createAgentSession(t, ts, "printf '\\033[31mviewer-raw\\033[0m'; sleep 30")

	conn := viewerDial(t, ts, id)
	defer conn.CloseNow()

	// The shell may not have produced its output before the viewer registers
	// (then it is empty and the bytes arrive live); collect from both paths.
	seen := viewerExpectInit(t, conn)
	if !strings.Contains(seen, "viewer-raw") {
		seen += viewerReadUntil(t, conn, "viewer-raw")
	}
	if !strings.Contains(seen, "\x1b[31m") {
		t.Fatalf("stream = %q, want the raw SGR bytes of the command output", seen)
	}
	if !strings.Contains(seen, "viewer-raw") {
		t.Fatalf("stream = %q, want it to contain the session output", seen)
	}

	sess, err := manager.Get(id)
	if err != nil {
		t.Fatalf("failed to get session: %s", err)
	}
	// A viewer is not an attachment: the session stays idle.
	if state := sess.State(); state != session.StateIdle {
		t.Fatalf("session state = %s with only a viewer, want idle", state)
	}
}

// TestViewerDoesNotPreemptAttach keeps the read-only promise end to end: a
// browser is attached and typing, a viewer subscribes, the browser survives
// and the viewer sees the same output.
func TestViewerDoesNotPreemptAttach(t *testing.T) {
	ts, manager := newAgentTestServer(t, false, true)
	id := createAgentSession(t, ts, "read a; sleep 30")

	browser := dialMultiplex(t, ts)
	defer browser.CloseNow()
	sendRoute(t, browser, id, terminal.Attach, nil)
	if _, msg := readRoute(t, browser); msg.Type != terminal.AttachOK {
		t.Fatalf("unexpected attach answer %q", msg.Type)
	}
	readRouteUntil(t, browser, terminal.SetReplayDone)

	viewer := viewerDial(t, ts, id)
	defer viewer.CloseNow()
	viewerExpectInit(t, viewer)

	sess, err := manager.Get(id)
	if err != nil {
		t.Fatalf("failed to get session: %s", err)
	}
	if state := sess.State(); state != session.StateRunning {
		t.Fatalf("session state = %s after viewer attached, want running", state)
	}

	sendRoute(t, browser, id, terminal.Input, []byte("viewer-coexist\n"))
	// The browser keeps its slot: input echoes back to it.
	if _, payload := readRouteUntil(t, browser, terminal.Output); !strings.Contains(string(payload), "viewer-coexist") {
		t.Fatalf("browser did not receive its echo (payload %q)", payload)
	}
	viewerReadUntil(t, viewer, "viewer-coexist")
	if state := sess.State(); state != session.StateRunning {
		t.Fatalf("viewer changed the attach state to %s, want running", state)
	}
}
