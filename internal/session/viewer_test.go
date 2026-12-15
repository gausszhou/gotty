package session

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gausszhou/gotty/internal/terminal"
)

// viewerRecordingConn captures the frames ServeViewer writes, so tests can
// assert ordering (title → geometry → replay → replay-done → live output)
// without racing a shared buffer.
type viewerRecordingConn struct {
	ch chan []byte
}

func newViewerRecordingConn() *viewerRecordingConn {
	return &viewerRecordingConn{ch: make(chan []byte, 256)}
}

func (c *viewerRecordingConn) Read([]byte) (int, error) { return 0, io.EOF }

func (c *viewerRecordingConn) Write(p []byte) (int, error) {
	c.ch <- append([]byte(nil), p...)
	return len(p), nil
}

func nextViewerFrame(t *testing.T, ch <-chan []byte) []byte {
	t.Helper()
	select {
	case frame := <-ch:
		return frame
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a viewer frame")
		return nil
	}
}

// waitViewerTotal polls until the session has pumped at least n bytes, i.e.
// the output written to the stub terminal is in the replay ring.
// syncBuffer is a bytes.Buffer safe to read while a session goroutine writes
// to it (the attach tests poll it for progress).
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Len()
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func waitForSyncText(t *testing.T, buf *syncBuffer, needle string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), needle) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("buffer never contained %q, got: %q", needle, buf.String())
}

func waitViewerTotal(t *testing.T, sess *Session, n int64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sess.outMu.Lock()
		total := sess.total
		sess.outMu.Unlock()
		if total >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("session never pumped %d bytes", n)
}

func waitViewerCount(t *testing.T, sess *Session, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sess.outMu.Lock()
		n := len(sess.viewers)
		sess.outMu.Unlock()
		if n == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("viewer count did not reach %d", want)
}

// TestViewerReplaysTailAndStreamsLive verifies the watch-page contract: a
// viewer first gets the window title, the current geometry, the replay tail
// and the replay-done marker, then the live output stream.
func TestViewerReplaysTailAndStreamsLive(t *testing.T) {
	factory, stub := stubFactory()
	m := NewManager(WithTerminalFactory(factory))
	sess, err := m.Create("mock", nil)
	if err != nil {
		t.Fatalf("failed to create session: %s", err)
	}

	const pre = "before-viewer"
	if _, err := stub.writer.Write([]byte(pre)); err != nil {
		t.Fatalf("failed to write stub output: %s", err)
	}
	waitViewerTotal(t, sess, int64(len(pre)))

	conn := newViewerRecordingConn()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- sess.ServeViewer(ctx, conn, ViewerOptions{WindowTitle: []byte("viewer-title")})
	}()
	waitViewerCount(t, sess, 1)

	if frame := nextViewerFrame(t, conn.ch); frame[0] != terminal.SetWindowTitle ||
		string(frame[1:]) != "viewer-title" {
		t.Fatalf("first frame = %q, want the window title", frame)
	}
	geom, err := terminal.DecodeViewerGeometry(nextViewerFrame(t, conn.ch)[1:])
	if err != nil {
		t.Fatalf("failed to decode geometry: %s", err)
	}
	if geom.Cols < 0 || geom.Rows < 0 {
		t.Fatalf("geometry must not be negative: %+v", geom)
	}

	var replayed strings.Builder
	for {
		frame := nextViewerFrame(t, conn.ch)
		switch frame[0] {
		case terminal.Output:
			replayed.Write(frame[1:])
			continue
		case terminal.SetReplayDone:
		default:
			t.Fatalf("unexpected frame during init: %q", frame[:1])
		}
		break
	}
	if !strings.Contains(replayed.String(), pre) {
		t.Fatalf("replay = %q, want it to contain %q", replayed.String(), pre)
	}

	const live = "after-viewer"
	if _, err := stub.writer.Write([]byte(live)); err != nil {
		t.Fatalf("failed to write live output: %s", err)
	}
	var streamed strings.Builder
	for !strings.Contains(streamed.String(), live) {
		frame := nextViewerFrame(t, conn.ch)
		if frame[0] != terminal.Output {
			t.Fatalf("unexpected frame after init: %q", frame[:1])
		}
		streamed.Write(frame[1:])
	}

	cancel()
	if err := <-errCh; err != context.Canceled {
		t.Fatalf("ServeViewer returned %v, want context.Canceled", err)
	}
	waitViewerCount(t, sess, 0)
}

// TestViewerDoesNotPreemptOrResize is the read-only contract at the session
// level: an attached client keeps its slot and its output while a viewer
// subscribes, and the viewer never resizes the PTY.
func TestViewerDoesNotPreemptOrResize(t *testing.T) {
	factory, stub := stubFactory()
	m := NewManager(WithTerminalFactory(factory))
	sess, err := m.Create("mock", nil)
	if err != nil {
		t.Fatalf("failed to create session: %s", err)
	}

	attached := &syncBuffer{}
	actx, acancel := context.WithCancel(context.Background())
	defer acancel()
	aerr := make(chan error, 1)
	go func() {
		aerr <- sess.Attach(actx, &splitConn{reader: blockedReader{}, writer: attached}, AttachOptions{})
	}()
	// Attach writes its init frames synchronously before the bridge starts;
	// wait until at least one arrived so the attach is provably live.
	attachDeadline := time.Now().Add(2 * time.Second)
	for attached.Len() == 0 && time.Now().Before(attachDeadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if attached.Len() == 0 {
		t.Fatal("attach never sent its init frames")
	}
	if state := sess.State(); state != StateRunning {
		t.Fatalf("session state = %s after attach, want running", state)
	}

	conn := newViewerRecordingConn()
	vctx, vcancel := context.WithCancel(context.Background())
	defer vcancel()
	verr := make(chan error, 1)
	go func() {
		verr <- sess.ServeViewer(vctx, conn, ViewerOptions{})
	}()
	waitViewerCount(t, sess, 1)

	// Both consumers see the same bytes; the attach is not preempted.
	const shared = "shared-output"
	if _, err := stub.writer.Write([]byte(shared)); err != nil {
		t.Fatalf("failed to write output: %s", err)
	}
	waitForSyncText(t, attached, shared)

	var streamed strings.Builder
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(streamed.String(), shared) && time.Now().Before(deadline) {
		frame := nextViewerFrame(t, conn.ch)
		if frame[0] == terminal.Output {
			streamed.Write(frame[1:])
		}
	}
	if !strings.Contains(streamed.String(), shared) {
		t.Fatalf("viewer never saw %q (got %q)", shared, streamed.String())
	}
	if state := sess.State(); state != StateRunning {
		t.Fatalf("session state = %s after viewer attached, want running", state)
	}

	stub.mu.Lock()
	resizes := len(stub.resizes)
	written := append([]byte(nil), stub.written...)
	stub.mu.Unlock()
	if resizes != 0 {
		t.Fatalf("viewer resized the PTY %d times; it must never resize", resizes)
	}
	if len(written) != 0 {
		t.Fatalf("viewer wrote %q into the PTY; it must never write", written)
	}

	vcancel()
	if err := <-verr; err != context.Canceled {
		t.Fatalf("ServeViewer returned %v, want context.Canceled", err)
	}
	acancel()
	<-aerr
}

// TestPumpDropsSlowViewer verifies the backpressure policy: a viewer that
// cannot keep up is dropped instead of stalling the PTY pump that the driver
// also depends on.
func TestPumpDropsSlowViewer(t *testing.T) {
	factory, stub := stubFactory()
	m := NewManager(WithTerminalFactory(factory))
	sess, err := m.Create("mock", nil)
	if err != nil {
		t.Fatalf("failed to create session: %s", err)
	}

	// An unbuffered channel guarantees the non-blocking send in pumpChunk
	// fails, which is exactly the "slow consumer" case.
	v := &viewer{ch: make(chan []byte), done: make(chan struct{})}
	sess.outMu.Lock()
	if sess.viewers == nil {
		sess.viewers = make(map[*viewer]struct{})
	}
	sess.viewers[v] = struct{}{}
	sess.outMu.Unlock()

	if _, err := stub.writer.Write([]byte("x")); err != nil {
		t.Fatalf("failed to write output: %s", err)
	}

	select {
	case <-v.done:
	case <-time.After(2 * time.Second):
		t.Fatal("slow viewer was not dropped")
	}
	waitViewerCount(t, sess, 0)

	// A later write still reaches the ring: dropping one viewer must not break
	// the pump or the attached-client path.
	if _, err := stub.writer.Write([]byte("y")); err != nil {
		t.Fatalf("failed to write after drop: %s", err)
	}
	waitViewerTotal(t, sess, 2)
}

// TestViewerReceivesGeometryOnResize verifies that a driver resize is pushed
// to viewers as a new geometry frame, so the watch page never keeps rendering
// the previous size.
func TestViewerReceivesGeometryOnResize(t *testing.T) {
	factory, _ := stubFactory()
	m := NewManager(WithTerminalFactory(factory))
	sess, err := m.Create("mock", nil)
	if err != nil {
		t.Fatalf("failed to create session: %s", err)
	}

	conn := newViewerRecordingConn()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = sess.ServeViewer(ctx, conn, ViewerOptions{}) }()
	waitViewerCount(t, sess, 1)

	// Drain the init handshake: title, initial geometry, replay-done.
	for _, want := range []byte{terminal.SetWindowTitle, terminal.ViewerGeometry, terminal.SetReplayDone} {
		if frame := nextViewerFrame(t, conn.ch); frame[0] != want {
			t.Fatalf("init frame = %q, want type %q", frame[:1], want)
		}
	}

	if err := sess.resizeTerminal(100, 40); err != nil {
		t.Fatalf("resizeTerminal: %s", err)
	}
	frame := nextViewerFrame(t, conn.ch)
	if frame[0] != terminal.ViewerGeometry {
		t.Fatalf("frame after resize = %q, want ViewerGeometry", frame[:1])
	}
	geom, err := terminal.DecodeViewerGeometry(frame[1:])
	if err != nil {
		t.Fatalf("decode geometry: %s", err)
	}
	if geom.Cols != 100 || geom.Rows != 40 {
		t.Fatalf("geometry after resize = %dx%d, want 100x40", geom.Cols, geom.Rows)
	}
}

// TestViewerReceivesThemeInitAndUpdate verifies that the driver page's theme
// is part of the viewer init handshake and is broadcast live when it changes,
// so the watch page matches the source page instead of using the viewer's
// own browser preference.
func TestViewerReceivesThemeInitAndUpdate(t *testing.T) {
	factory, _ := stubFactory()
	m := NewManager(WithTerminalFactory(factory))
	sess, err := m.Create("mock", nil)
	if err != nil {
		t.Fatalf("failed to create session: %s", err)
	}

	// Invalid values must not be stored or sent.
	sess.SetViewerTheme("bogus")
	sess.SetViewerTheme("light")

	conn := newViewerRecordingConn()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = sess.ServeViewer(ctx, conn, ViewerOptions{}) }()
	waitViewerCount(t, sess, 1)

	for _, want := range []byte{terminal.SetWindowTitle, terminal.ViewerGeometry, terminal.Theme} {
		frame := nextViewerFrame(t, conn.ch)
		if frame[0] != want {
			t.Fatalf("init frame = %q, want type %q", frame[:1], want)
		}
		if want == terminal.Theme && string(frame[1:]) != "light" {
			t.Fatalf("init theme = %q, want light", frame[1:])
		}
	}
	for {
		frame := nextViewerFrame(t, conn.ch)
		if frame[0] == terminal.SetReplayDone {
			break
		}
		if frame[0] != terminal.Output {
			t.Fatalf("unexpected init frame %q", frame[:1])
		}
	}

	sess.SetViewerTheme("dark")
	frame := nextViewerFrame(t, conn.ch)
	if frame[0] != terminal.Theme || string(frame[1:]) != "dark" {
		t.Fatalf("theme update frame = %q, want dark", frame)
	}

	// Re-setting the same theme is a no-op (no duplicate frame).
	sess.SetViewerTheme("dark")
	// An invalid update is ignored, so the next frame is still dark.
	sess.SetViewerTheme("nope")
	sess.SetViewerTheme("light")
	frame = nextViewerFrame(t, conn.ch)
	if frame[0] != terminal.Theme || string(frame[1:]) != "light" {
		t.Fatalf("theme update frame = %q, want light", frame)
	}

	cancel()
	waitViewerCount(t, sess, 0)
}
