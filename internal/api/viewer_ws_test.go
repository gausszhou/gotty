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
	"net/http"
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
		case terminal.Theme:
			// Optional init frame when the driver already reported a theme.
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

// viewerReadUntilClose blocks until the connection closes and reports the
// close status plus the error text (which carries the close reason).
func viewerReadUntilClose(t *testing.T, conn *websocket.Conn) (websocket.StatusCode, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		if _, _, err := conn.Reader(ctx); err != nil {
			return websocket.CloseStatus(err), err.Error()
		}
	}
}

// TestViewerReceivesGeometryOnDriverResize keeps the watch page in sync: a
// resize from the attached driver must be pushed to viewers as a new
// ViewerGeometry frame.
func TestViewerReceivesGeometryOnDriverResize(t *testing.T) {
	ts, _ := newAgentTestServer(t, false, true)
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

	sendRoute(t, browser, id, terminal.ResizeTerminal, []byte(`{"columns":100,"rows":40}`))

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		typ, payload := viewerReadFrame(t, viewer)
		if typ != terminal.ViewerGeometry {
			continue
		}
		geom, err := terminal.DecodeViewerGeometry(payload)
		if err != nil {
			t.Fatalf("decode geometry: %s", err)
		}
		if geom.Cols == 100 && geom.Rows == 40 {
			return
		}
	}
	t.Fatal("viewer never received the driver's new geometry (100x40)")
}

// TestViewerClosedWithExitedStatus is the natural-exit path: when the process
// exits (not a REST destroy), the viewer gets a clean 1001 "session exited"
// close so the watch page can show the end state instead of reconnecting
// forever.
func TestViewerClosedWithExitedStatus(t *testing.T) {
	ts, _ := newAgentTestServer(t, false, true)
	id := createAgentSession(t, ts, "sleep 1")

	viewer := viewerDial(t, ts, id)
	defer viewer.CloseNow()
	viewerExpectInit(t, viewer)

	status, text := viewerReadUntilClose(t, viewer)
	if status != websocket.StatusGoingAway {
		t.Fatalf("close status = %d (%s), want 1001 going away", int(status), text)
	}
	if !strings.Contains(text, "session exited") {
		t.Fatalf("close reason = %q, want it to mention session exited", text)
	}
}

// TestViewerClosedWithDestroyedStatus is the REST-destroy path: the browser
// gets 1001 "session destroyed" rather than an abrupt EOF, so the watch page
// can show the end state directly.
func TestViewerClosedWithDestroyedStatus(t *testing.T) {
	ts, _ := newAgentTestServer(t, false, true)
	id := createAgentSession(t, ts, "read a; sleep 30")

	viewer := viewerDial(t, ts, id)
	defer viewer.CloseNow()
	viewerExpectInit(t, viewer)

	req, err := http.NewRequest(http.MethodDelete, ts.URL+"/api/sessions/"+id, nil)
	if err != nil {
		t.Fatalf("build delete request: %s", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("delete session: %s", err)
	}
	resp.Body.Close()

	status, text := viewerReadUntilClose(t, viewer)
	if status != websocket.StatusGoingAway {
		t.Fatalf("close status = %d (%s), want 1001 going away", int(status), text)
	}
	if !strings.Contains(text, "session destroyed") {
		t.Fatalf("close reason = %q, want it to mention session destroyed", text)
	}
}

// TestViewerThemeSyncsFromDriver keeps the shared watch page visually in sync
// with the source page: the attached browser reports its effective theme over
// its session channel, the server pushes it to current viewers, and a viewer
// joining later gets it in the init handshake.
func TestViewerThemeSyncsFromDriver(t *testing.T) {
	ts, _ := newAgentTestServer(t, false, true)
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

	sendRoute(t, browser, id, terminal.Theme, []byte("light"))
	deadline := time.Now().Add(5 * time.Second)
	gotTheme := false
	for time.Now().Before(deadline) {
		typ, payload := viewerReadFrame(t, viewer)
		if typ == terminal.Output {
			continue
		}
		if typ != terminal.Theme || string(payload) != "light" {
			t.Fatalf("frame = %q %q, want Theme light", string([]byte{typ}), payload)
		}
		gotTheme = true
		break
	}
	if !gotTheme {
		t.Fatal("viewer never received the driver's theme update")
	}

	// A viewer that connects after the theme was reported gets it before
	// replay, so it never flashes the wrong theme.
	late := viewerDial(t, ts, id)
	defer late.CloseNow()
	if typ, _ := viewerReadFrame(t, late); typ != terminal.SetWindowTitle {
		t.Fatalf("first late frame = %q, want SetWindowTitle", typ)
	}
	if typ, _ := viewerReadFrame(t, late); typ != terminal.ViewerGeometry {
		t.Fatalf("second late frame = %q, want ViewerGeometry", typ)
	}
	if typ, payload := viewerReadFrame(t, late); typ != terminal.Theme || string(payload) != "light" {
		t.Fatalf("late viewer theme frame = %q %q, want Theme light", string([]byte{typ}), payload)
	}
}
