package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/gausszhou/gotty/internal/terminal"
)

// State is the lifecycle state of a session.
type State int

const (
	// StateIdle means the PTY is running and no client is attached.
	StateIdle State = iota
	// StateRunning means the PTY is running and a client is attached.
	StateRunning
	// StateDestroyed means the session has been destroyed.
	StateDestroyed
)

// String returns the wire representation of the state.
func (s State) String() string {
	switch s {
	case StateIdle:
		return "idle"
	case StateRunning:
		return "running"
	case StateDestroyed:
		return "destroyed"
	default:
		return "unknown"
	}
}

// Errors returned by session operations.
var (
	// ErrSessionPreempted is returned by an attach that was taken over
	// by a newer attach to the same session (same session id).
	ErrSessionPreempted = errors.New("session preempted by another client")
	// ErrSessionDestroyed is returned when operating on a destroyed session.
	ErrSessionDestroyed = errors.New("session is destroyed")
	// ErrClientClosed indicates the client connection was closed.
	ErrClientClosed = errors.New("client closed")
	// ErrMirrorDisabled is returned by the screen/wait endpoints when
	// the screen mirror is off (--mirror=false): there is no grid to
	// read, so the agent-driving API has no data source.
	ErrMirrorDisabled = errors.New("screen mirror disabled")
	// ErrWorkDirUnavailable is returned when the terminal implementation
	// cannot report its live working directory (unsupported platform or
	// terminal stub without the capability).
	ErrWorkDirUnavailable = errors.New("working directory unavailable")
)

// AttachOptions parameterizes a single attach operation.
type AttachOptions struct {
	// PermitWrite allows the client to write input to the PTY.
	PermitWrite bool
	// FixedCols/FixedRows pin the terminal size; client resize requests
	// are ignored while they are non-zero.
	FixedCols, FixedRows int
	// WindowTitle is sent as a SetWindowTitle frame on attach.
	WindowTitle []byte
	// ReconnectSeconds enables client reconnection when > 0.
	ReconnectSeconds int
	// Preferences is sent as a SetPreferences frame when non-empty.
	Preferences []byte
}

// CloseReasoner lets a logical channel (a multiplexed WebSocket) report WHY
// it is being torn down, so the server can send the right event frame
// (preempted vs destroyed) instead of a generic connection close. A plain
// io.Closer is still supported for non-multiplexed connections (where the
// whole connection is the channel).
type CloseReasoner interface {
	CloseWithReason(reason byte) error
}

// Terminal is the capability a session needs from the terminal layer.
// *terminal.Terminal implements it; tests may plug in stubs.
type Terminal interface {
	io.ReadWriter

	Resize(cols, rows int) error
	Signal(sig syscall.Signal) error
	Close() error
	Exited() bool
	Wait() error

	PID() int
	Command() string
	Args() []string
	WindowTitleVariables() map[string]interface{}
}

// outputRingCapacity bounds the per-session output buffer kept for the
// attach-time screen restore (see attachReplayTailBytes). 4MB keeps the
// tail slice inside a self-consistent window for essentially any session.
const outputRingCapacity = 4 * 1024 * 1024

// attachReplayTailBytes is how much of the recent output a fresh attach
// replays so the client sees the pre-refresh screen instead of a blank
// terminal. It is a small tail (a few thousand lines), NOT the whole
// history: replaying megabytes scrolls the page frantically and, once the
// ring has wrapped, starts at an arbitrary byte that no longer reconstructs
// the terminal state. A short tail renders instantly, and xterm tolerates
// a cut-in sequence (dropped escape); full-screen programs redraw anyway
// on the attach-time SIGWINCH, and the shell prompt is inside the tail.
const attachReplayTailBytes = 256 * 1024

// Session is one terminal process with its lifecycle state.
// A Session is safe for concurrent use.
type Session struct {
	id        string
	term      Terminal
	createdAt time.Time
	title     string // 显示名(重命名;同时持久化在 Store)
	// clientID is the device that created the session (the CLI's client id,
	// ADR 0003). Empty means no owner (web UI / curl); the device-scoped
	// list never returns those. Immutable after creation.
	clientID string

	mu          sync.Mutex
	state       State
	conn        io.ReadWriter
	lastTouched time.Time // last attach or detach; idle-timeout reference
	// locked exempts the session from idle eviction (docs/feat/0016).
	// Manual destroy and process exit still apply. Persisted in the Store
	// so a resurrected session keeps its lock.
	locked bool
	// attachEpoch 是所有权令牌:每次 Attach 递增;被抢占的旧 attach
	// 只有在自己的 epoch 仍是当前值时才能把状态退回 Idle。
	attachEpoch uint64

	// outMu makes ring writes (outputPump), the attach-time replay
	// snapshot and the replay boundary atomic relative to each other.
	outMu sync.Mutex
	// total counts the bytes ever appended to out (monotonic).
	total int64
	// replaySeq is the value of total captured when the current attach
	// took its replay snapshot. The pump delivers a chunk live only when
	// its start sequence is >= replaySeq (i.e. the chunk is not part of
	// the tail that was just replayed to this client).
	replaySeq int64

	// viewers are read-only subscribers of the same byte stream (the browser
	// watch page, mode=viewer). They never write to the PTY, never change the
	// terminal size and never take part in attach preemption; the pump fans
	// each chunk out to them as well. Guarded by outMu.
	viewers map[*viewer]struct{}
	// viewerTheme is the driver browser's effective UI theme ("dark"/"light"),
	// reported over the attach channel so viewers can match the source page.
	// Empty until a driver reports one. Guarded by outMu.
	viewerTheme string

	// out keeps the most recent terminal output so that a fresh attach
	// can replay its tail (the client screen would otherwise stay blank
	// until the process produces new output).
	out *ring

	// lastCols/lastRows remember the most recent successful resize, used
	// to jitter the PTY size when a restored attach replays history (see
	// jitterSize). Zero means the terminal was never resized.
	lastCols, lastRows int

	// termExited is closed by outputPump once reading the PTY fails,
	// i.e. the terminal process has gone away.
	termExited chan struct{}

	// mirror renders the session's PTY output into a screen grid (the
	// agent-driving API: GET /screen, POST /wait). It is fed by
	// outputPump alongside the ring; Screen/Wait snapshot it under
	// mirrorMu. mirror is nil when the feature is disabled (--mirror=false).
	mirrorMu   sync.Mutex
	mirror     ScreenMirror
	mirrorVer  uint64    // bumped per output chunk (wait uses it for change detection)
	mirrorLast time.Time // last chunk time (wait quiet detection)
	// mirrorCols/mirrorRows remember the size last applied to the mirror so a
	// redundant resize does not bump mirrorVer (which would make every monitor
	// re-snapshot the grid for nothing).
	mirrorCols int
	mirrorRows int

	// captureMu guards the attached-engine request/response pair (see
	// capture.go): at most one capture is in flight, and the last successful
	// result is kept for GET /captures/latest.
	captureMu     sync.Mutex
	captureWaiter chan captureReply
	captureChunks []string
	captureLatest *CaptureResult

	// answerQueries gates the mirror's terminal-query answers: they are
	// written back into the PTY only when it is set AND no browser client
	// is attached (an attached xterm answers queries itself; double
	// replies would corrupt the program state). Disabled with
	// --answer-queries=false.
	answerQueries bool
}

// ScreenMirror renders the PTY output stream into a screen grid for the
// agent-driving API. The concrete implementation wraps capture.Emulator
// and is injected by the api layer: the capture package's browser engine
// depends on session, so session must not import capture (it would
// create an import cycle).
type ScreenMirror interface {
	io.Writer
	// Resize syncs the mirror grid to the PTY size.
	Resize(cols, rows int)
	// DrainAnswers returns and clears terminal query responses the mirror
	// generated while parsing the output; the caller writes them back
	// into the PTY when no browser client is attached to answer them.
	DrainAnswers() []byte
	// Snapshot deep-copies the current screen. Text powers wait regex
	// matching; Raw carries the implementation's render-ready state,
	// type-asserted by the mirror's owner (api layer: *capture.Snapshot).
	Snapshot() ScreenSnapshot
}

// ScreenSnapshot is the session-visible view of one mirror snapshot.
type ScreenSnapshot struct {
	// Text is the plain-text rendering of the screen (wait regex source).
	Text string
	// Raw is the implementation's render-ready snapshot, opaque to the
	// session (api layer asserts it back to *capture.Snapshot).
	Raw interface{}
}

// SessionOption configures a Session at construction.
type SessionOption func(*Session)

// WithScreenMirror attaches the screen mirror that powers the
// agent-driving API; nil disables the feature (--mirror=false).
func WithScreenMirror(m ScreenMirror) SessionOption {
	return func(s *Session) {
		s.mirror = m
	}
}

// withAnswerQueries enables answering terminal queries (DA/DSR/DECRQM/OSC
// colors) from the mirror when no browser client is attached. It is wired
// by the Manager from the --answer-queries flag (default on).
func withAnswerQueries(enabled bool) SessionOption {
	return func(s *Session) {
		s.answerQueries = enabled
	}
}

// New creates a Session wrapping an already-started terminal.
func New(id string, term Terminal, opts ...SessionOption) *Session {
	s := &Session{
		id:            id,
		term:          term,
		createdAt:     time.Now(),
		state:         StateIdle,
		lastTouched:   time.Now(),
		out:           newRing(outputRingCapacity),
		termExited:    make(chan struct{}),
		answerQueries: true, // 与 --answer-queries 默认一致;Manager 显式传值
	}
	for _, opt := range opts {
		opt(s)
	}
	// A single persistent reader owns the PTY for the whole session
	// lifetime. If the pump lived inside Attach, a detached client would
	// leave a goroutine stuck in PTY read that steals the output of the
	// next attach.
	go s.outputPump()
	return s
}

// ID returns the session id.
func (s *Session) ID() string { return s.id }

// ClientID returns the device id that created the session ("" when it was
// created without one, e.g. from the web UI). See ADR 0003.
func (s *Session) ClientID() string { return s.clientID }

// CreatedAt returns the creation time.
func (s *Session) CreatedAt() time.Time { return s.createdAt }

// Title returns the display name (empty = automatic numbering).
//
// title is read by REST status/title requests while the manager thread writes
// it on rename, so it lives under s.mu like the neighbouring accessors (the
// manager lock orders only map access).
func (s *Session) Title() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.title
}

// SetTitle updates the display name.
func (s *Session) SetTitle(title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.title = title
}

// Locked reports whether the session is exempt from idle eviction.
func (s *Session) Locked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.locked
}

// SetLocked pins/unpins the session against idle eviction.
func (s *Session) SetLocked(locked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.locked = locked
}

// Command returns the command running in the session.
func (s *Session) Command() string { return s.term.Command() }

// Args returns the arguments of the command.
func (s *Session) Args() []string { return s.term.Args() }

// PID returns the process id of the session.
func (s *Session) PID() int { return s.term.PID() }

// CurrentWorkDir returns the live working directory of the session process.
// The capability is discovered through an optional interface so test terminal
// stubs need not implement it; the API uses it to let a new tab inherit the
// active tab's directory (docs/feat/0017-session-cwd-inherit.md).
func (s *Session) CurrentWorkDir() (string, error) {
	if wd, ok := s.term.(interface{ CurrentWorkDir() (string, error) }); ok {
		return wd.CurrentWorkDir()
	}
	return "", ErrWorkDirUnavailable
}

// State returns the current lifecycle state.
func (s *Session) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Exited reports whether the underlying terminal process has exited.
func (s *Session) Exited() bool { return s.term.Exited() }

// Resize resizes the underlying PTY and syncs the mirror grid to match.
// Geometry is validated here as well as at the transports: the REST route and
// the routed ResizeTerminal frame are separate entrypoints, and the mirror
// allocation must not depend on which one called.
func (s *Session) Resize(cols, rows int) error {
	if err := terminal.ValidateSize(cols, rows); err != nil {
		return err
	}
	return s.resizeTerminal(cols, rows)
}

// resizeTerminal applies one successful size change: PTY, mirror grid, and
// read-only viewers. Every resize entrypoint goes through here so viewers can
// never be left rendering the driver's previous geometry.
func (s *Session) resizeTerminal(cols, rows int) error {
	if err := s.term.Resize(cols, rows); err != nil {
		return err
	}
	s.syncMirrorSize(cols, rows)
	s.announceGeometry(cols, rows)
	return nil
}

// syncMirrorSize resizes the mirror grid to match the PTY.
//
// A real size change also bumps mirrorVer: resizing re-indexes every row, so it
// is a visible change even when no output arrived. Without the bump a monitor
// (or a later read) that short-circuits on an unchanged version would never
// learn about "resize only, no output" until the next chunk.
func (s *Session) syncMirrorSize(cols, rows int) {
	s.mirrorMu.Lock()
	if s.mirror != nil && (s.mirrorCols != cols || s.mirrorRows != rows) {
		s.mirror.Resize(cols, rows)
		s.mirrorCols, s.mirrorRows = cols, rows
		s.mirrorVer++
		s.mirrorLast = time.Now()
	}
	s.mirrorMu.Unlock()
}

// Screen returns a deep-copied snapshot of the rendered terminal screen
// (the agent-driving read primitive). ErrMirrorDisabled when --mirror=false.
func (s *Session) Screen() (*ScreenSnapshot, error) {
	s.mirrorMu.Lock()
	defer s.mirrorMu.Unlock()
	if s.mirror == nil {
		return nil, ErrMirrorDisabled
	}
	snap := s.mirror.Snapshot()
	return &snap, nil
}

// Input writes raw bytes into the PTY as if typed by a client, without
// requiring an attached connection (the agent keys API). Concurrent
// writes (attach input / answers) are serialized by the terminal's
// write lock, so frames never interleave.
func (s *Session) Input(p []byte) error {
	if s.State() == StateDestroyed {
		return ErrSessionDestroyed
	}
	_, err := s.term.Write(p)
	return err
}

// WaitResult describes why a Wait call returned.
type WaitResult struct {
	Matched  bool `json:"matched"`   // regex matched the screen text
	Quiet    bool `json:"quiet"`     // output stayed silent for quiet
	TimedOut bool `json:"timed_out"` // timeout deadline reached
}

// Wait blocks until the screen text matches regex, output stays silent
// for quiet, or timeout elapses — whichever comes first — and returns
// the screen at that moment. A nil regex disables matching, a zero
// quiet disables quiet detection, a zero timeout blocks until ctx is
// done or the terminal exits. ErrMirrorDisabled when --mirror=false.
func (s *Session) Wait(ctx context.Context, regex *regexp.Regexp, timeout, quiet time.Duration) (*ScreenSnapshot, WaitResult, error) {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	// Snapshot only when the mirror actually changed. Re-copying the grid and
	// re-rendering the text on every 20 ms tick while the screen is idle kept a
	// single waiter burning CPU and blocking the output pump on mirrorMu for the
	// whole wait. mirrorVer is bumped by every output chunk and by a real
	// resize, so an unchanged version means the rendered text is unchanged too;
	// quiet detection only needs the last-write timestamp, which is cheap.
	var snap ScreenSnapshot
	var lastVer uint64
	haveSnap := false

	for {
		s.mirrorMu.Lock()
		if s.mirror == nil {
			s.mirrorMu.Unlock()
			return nil, WaitResult{}, ErrMirrorDisabled
		}
		ver := s.mirrorVer
		lastWrite := s.mirrorLast
		if !haveSnap || ver != lastVer {
			snap = s.mirror.Snapshot()
			lastVer = ver
			haveSnap = true
		}
		s.mirrorMu.Unlock()

		if regex != nil && regex.MatchString(snap.Text) {
			return &snap, WaitResult{Matched: true}, nil
		}
		if quiet > 0 && time.Since(lastWrite) >= quiet {
			return &snap, WaitResult{Quiet: true}, nil
		}
		if timeout > 0 && time.Now().After(deadline) {
			return &snap, WaitResult{TimedOut: true}, nil
		}

		select {
		case <-ctx.Done():
			return nil, WaitResult{}, ctx.Err()
		case <-s.termExited:
			// 进程退出:屏幕定格,返回最终画面。termExited 在最后一次
			// 输出被喂进镜像之后才关闭,最终画面就是程序最后的屏幕;
			// 若它在退出瞬间才匹配正则,这里仍算匹配。
			final, err := s.Screen()
			if err != nil {
				return nil, WaitResult{}, err
			}
			if regex != nil && regex.MatchString(final.Text) {
				return final, WaitResult{Matched: true}, nil
			}
			return final, WaitResult{}, nil
		case <-ticker.C:
		}
	}
}

// Signal sends a signal to the underlying process.
func (s *Session) Signal(sig syscall.Signal) error {
	if s.State() == StateDestroyed {
		return ErrSessionDestroyed
	}
	return s.term.Signal(sig)
}

// StateDescription returns the view of the session used by the REST API.
func (s *Session) StateDescription() StateDescription {
	desc := StateDescription{
		ID:        s.id,
		State:     s.State().String(),
		Command:   s.Command(),
		Args:      s.Args(),
		PID:       s.PID(),
		Exited:    s.Exited(),
		Title:     s.Title(),
		Locked:    s.Locked(),
		CreatedAt: s.createdAt.Format(time.RFC3339),
	}
	// exit code / size are discovered through optional interfaces so test
	// terminal stubs need not grow new methods (0004 §2.8).
	if ec, ok := s.term.(interface{ ExitCode() *int }); ok {
		desc.ExitCode = ec.ExitCode()
	}
	desc.Cols, desc.Rows = s.currentSize()
	return desc
}

// currentSize returns the current terminal size, falling back to the mirror
// grid when the PTY size was never set explicitly.
func (s *Session) currentSize() (int, int) {
	if sz, ok := s.term.(interface{ Size() (int, int) }); ok {
		if cols, rows := sz.Size(); cols > 0 && rows > 0 {
			return cols, rows
		}
	}
	s.mirrorMu.Lock()
	defer s.mirrorMu.Unlock()
	if sz, ok := s.mirror.(interface{ Size() (int, int) }); ok {
		return sz.Size()
	}
	return 0, 0
}

// StateDescription is the wire representation of a session.
type StateDescription struct {
	ID        string   `json:"id"`
	State     string   `json:"state"`
	Command   string   `json:"command"`
	Args      []string `json:"args"`
	PID       int      `json:"pid"`
	Exited    bool     `json:"exited"`
	Title     string   `json:"title,omitempty"` // 显示名(空 = 自动编号)
	Locked    bool     `json:"locked"`          // 已锁定:豁免空闲淘汰(docs/feat/0016)
	CreatedAt string   `json:"created_at"`
	// ExitCode is the process exit status once it has exited (nil while
	// running, or when the status is unavailable — 0004 §2.8).
	ExitCode *int `json:"exit_code,omitempty"`
	// Cols/Rows are the current terminal size.
	Cols int `json:"cols,omitempty"`
	Rows int `json:"rows,omitempty"`
}

// Attach bridges conn with the terminal using the binary protocol and
// blocks until the client disconnects, the context is canceled, or the
// terminal process exits.
//
// Attach implements preemption: at most one client is attached per
// session, and a new attach (same session id — e.g. a page refresh)
// immediately takes over by closing the previous client connection.
// The preempted attach returns ErrSessionPreempted and does not touch
// the session state.
func (s *Session) Attach(ctx context.Context, conn io.ReadWriter, opts AttachOptions) error {
	s.mu.Lock()
	if s.state == StateDestroyed {
		s.mu.Unlock()
		return ErrSessionDestroyed
	}
	// 抢占:接管现有附着者
	old := s.conn
	s.attachEpoch++
	myEpoch := s.attachEpoch
	s.conn = conn
	s.state = StateRunning
	s.lastTouched = time.Now()
	s.mu.Unlock()

	if old != nil {
		// 在锁外关闭旧连接,避免阻塞状态机。多路复用通道携带原因
		// (preempted),普通整连接仍是通用 Close。
		if cr, ok := old.(CloseReasoner); ok {
			_ = cr.CloseWithReason(terminal.EventPreempted)
		} else if closer, ok := old.(io.Closer); ok {
			_ = closer.Close()
		}
	}

	err := s.bridge(ctx, conn, opts)

	s.mu.Lock()
	switch {
	case s.state == StateDestroyed:
		// 会话已销毁:状态已定,不回收
	case s.attachEpoch == myEpoch:
		// 仍持有所有权:正常脱离
		s.state = StateIdle
		if s.conn == conn {
			s.conn = nil
		}
	default:
		// 已被更新的 attach 接管,不动状态
		err = ErrSessionPreempted
	}
	s.lastTouched = time.Now()
	s.mu.Unlock()

	return err
}

// Detach force-closes the current client connection, if any.
// The PTY keeps running.
func (s *Session) Detach() {
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()

	if closer, ok := conn.(io.Closer); ok && conn != nil {
		closer.Close()
	}
}

// Destroy tears the session down: it closes the client connection when
// attached and kills the terminal process, then marks the session destroyed.
// attachEpoch is bumped so a still-running attach loses ownership and
// cannot flip the state back to Idle afterwards.
func (s *Session) Destroy() error {
	s.mu.Lock()
	if s.state == StateDestroyed {
		s.mu.Unlock()
		return nil
	}
	s.state = StateDestroyed
	s.attachEpoch++
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()

	if cr, ok := conn.(CloseReasoner); ok && conn != nil {
		_ = cr.CloseWithReason(terminal.EventDestroyed)
	} else if closer, ok := conn.(io.Closer); ok && conn != nil {
		_ = closer.Close()
	}

	return s.term.Close()
}

// LastTouched returns the time of the last attach or detach.
func (s *Session) LastTouched() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastTouched
}

// ── Read-only viewers (mode=viewer) ──
//
// A viewer is a second consumer of the PTY byte stream: it receives the same
// bytes as the attached client (colors, cursor movement, graphics protocols —
// full fidelity) after the same replay tail, but it can never write input,
// never resizes the terminal (the size belongs to the driver) and never takes
// part in attach preemption. This is what the browser watch page subscribes
// to; the screen mirror (mode=mirror) stays the agent-facing, text-only view.
//
// A viewer does not touch lastTouched either, so watching never keeps an idle
// session alive.

const (
	// viewerQueueChunks bounds how far a viewer may fall behind before it is
	// dropped. 64 chunks (>1 MiB at the 32 KiB pump chunk size) is plenty for
	// a browser on a slow link; beyond that, reconnecting for a fresh replay
	// snapshot is better than stalling the pump the driver also depends on.
	viewerQueueChunks = 64
)

// errViewerDropped is returned by ServeViewer when the pump dropped this
// viewer for falling behind.
var errViewerDropped = errors.New("viewer dropped: consumer too slow")

type viewer struct {
	// startSeq is s.total at registration: chunks beginning before it are
	// part of the replay snapshot and must not be sent live.
	startSeq int64
	// ch carries fully encoded server frames: output chunks and geometry
	// updates, in the order they happened.
	ch   chan []byte
	done chan struct{}
	once sync.Once
}

// ViewerOptions configures ServeViewer.
type ViewerOptions struct {
	// WindowTitle is the encoded SetWindowTitle frame sent before output.
	WindowTitle []byte
}

// ServeViewer streams session output to a read-only subscriber until ctx is
// cancelled, the session ends, or the subscriber falls too far behind.
//
// It writes (in order): the window title, the current geometry, the replay
// tail and the replay-done marker, then live output chunks. Registration and
// the replay snapshot are taken atomically under outMu, so no byte is both
// replayed and delivered live.
func (s *Session) ServeViewer(ctx context.Context, conn io.ReadWriter, opts ViewerOptions) error {
	if s.State() == StateDestroyed {
		return terminal.ErrTerminalClosed
	}

	v := &viewer{
		ch:   make(chan []byte, viewerQueueChunks),
		done: make(chan struct{}),
	}
	s.outMu.Lock()
	v.startSeq = s.total
	if s.viewers == nil {
		s.viewers = make(map[*viewer]struct{})
	}
	s.viewers[v] = struct{}{}
	snapshot := s.out.Bytes()
	theme := s.viewerTheme
	s.outMu.Unlock()
	defer s.removeViewer(v)

	cols, rows := s.currentSize()
	initFrames := [][]byte{
		terminal.EncodeWindowTitle(opts.WindowTitle),
		terminal.EncodeViewerGeometry(cols, rows),
	}
	if theme != "" {
		initFrames = append(initFrames, terminal.EncodeTheme(theme))
	}
	for _, frame := range initFrames {
		if _, err := conn.Write(frame); err != nil {
			return fmt.Errorf("failed to send viewer init frame: %w", err)
		}
	}
	// Replaying the tail is what makes the watch page show the screen as it
	// is right now, not a blank terminal until the next output arrives. Unlike
	// attach there is no SIGWINCH jitter: a viewer must not perturb the PTY.
	if err := s.replayOutput(conn, snapshot); err != nil {
		return err
	}
	if _, err := conn.Write(terminal.EncodeReplayDone()); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.termExited:
			return terminal.ErrTerminalClosed
		case <-v.done:
			return errViewerDropped
		case frame := <-v.ch:
			if _, err := conn.Write(frame); err != nil {
				return err
			}
		}
	}
}

// removeViewer unregisters a viewer and wakes a ServeViewer goroutine that is
// still selecting on its done channel. Safe to call more than once: the pump
// may have dropped the viewer first.
func (s *Session) removeViewer(v *viewer) {
	s.outMu.Lock()
	delete(s.viewers, v)
	s.outMu.Unlock()
	v.once.Do(func() { close(v.done) })
}

// broadcastViewerFrameLocked queues a frame for every viewer. Callers must
// hold outMu. A viewer whose queue is full is dropped and reconnects for a
// fresh snapshot, matching the output pump's backpressure policy.
func (s *Session) broadcastViewerFrameLocked(frame []byte) {
	for v := range s.viewers {
		select {
		case v.ch <- frame:
		default:
			delete(s.viewers, v)
			v.once.Do(func() { close(v.done) })
		}
	}
}

// announceGeometry pushes the current PTY size to every viewer, so a resize by
// the driver is reflected on the watch page immediately instead of leaving the
// viewer on stale geometry.
func (s *Session) announceGeometry(cols, rows int) {
	if cols <= 0 || rows <= 0 {
		return
	}
	frame := terminal.EncodeViewerGeometry(cols, rows)
	s.outMu.Lock()
	s.broadcastViewerFrameLocked(frame)
	s.outMu.Unlock()
}

// SetViewerTheme records the driver page's effective UI theme and broadcasts
// it to all current viewers. Invalid values are ignored so a malformed frame
// cannot poison the saved state.
func (s *Session) SetViewerTheme(theme string) {
	if theme != "dark" && theme != "light" {
		return
	}
	s.outMu.Lock()
	if s.viewerTheme == theme {
		s.outMu.Unlock()
		return
	}
	s.viewerTheme = theme
	s.broadcastViewerFrameLocked(terminal.EncodeTheme(theme))
	s.outMu.Unlock()
}

// bridge pumps bytes in both directions.
func (s *Session) bridge(ctx context.Context, conn io.ReadWriter, opts AttachOptions) error {
	// 刷新/重连时重放最近一段输出(attachReplayTailBytes),让新客户端
	// 看到刷新前的画面而不是空白终端。只重放尾部——全量重放会疯狂
	// 滚动,且环形回绕后从任意字节开始,无法重建终端状态(画面拼错)。
	// 备用屏(全屏程序)场景由客户端首个 resize 的 SIGWINCH 整帧重绘兜底。
	s.outMu.Lock()
	s.replaySeq = s.total
	snapshot := s.out.Bytes()
	s.outMu.Unlock()

	if err := s.sendInitializeMessage(conn, opts); err != nil {
		return err
	}
	if err := s.replayOutput(conn, snapshot); err != nil {
		return err
	}
	// 握手完成标记:客户端收到它之后才允许上行输入。新 xterm 会对自身
	// 生成的终端查询(DSR/DECRQM/OSC)自动应答;在输入上行开启前这些应答
	// 被静默丢弃,不会写回 PTY。见 apps/web/src/utils/ws.ts 的输入静默。
	if _, err := conn.Write(terminal.EncodeReplayDone()); err != nil {
		return err
	}
	// 恢复历史会话(重放了非空输出尾部):重放只是字节回放,画面可能与
	// 程序真实状态不一致(备用屏入口丢失/半帧/旧几何)。补一次真实
	// TIOCSWINSZ 抖动向 PTY 前台进程组发 SIGWINCH,让前台程序整帧重绘,
	// 画面与真实状态收敛。新会话(ring 为空)不抖,避免打扰程序启动。
	if len(snapshot) > 0 {
		s.jitterSize()
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	errs := make(chan error, 1)
	go func() {
		errs <- s.masterToSlave(ctx, conn, opts)
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-s.termExited:
		return terminal.ErrTerminalClosed
	}
}

func (s *Session) sendInitializeMessage(conn io.ReadWriter, opts AttachOptions) error {
	messages := [][]byte{
		terminal.EncodeWindowTitle(opts.WindowTitle),
	}
	if opts.ReconnectSeconds > 0 {
		messages = append(messages, terminal.EncodeReconnect(opts.ReconnectSeconds))
	}
	if len(opts.Preferences) > 0 {
		messages = append(messages, terminal.EncodePreferences(opts.Preferences))
	}

	for _, message := range messages {
		if _, err := conn.Write(message); err != nil {
			return fmt.Errorf("failed to send initializing message: %w", err)
		}
	}
	return nil
}

// replayOutput sends the tail of a pre-captured output snapshot (from
// bridge) as output frames, capped at attachReplayTailBytes — enough to
// restore the screen the user saw before the refresh, without scrolling
// through the whole history. A tail cut in the middle of an escape
// sequence is tolerated by xterm (the partial sequence is dropped);
// full-screen programs redraw on the attach-time SIGWINCH anyway.
func (s *Session) replayOutput(conn io.Writer, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if len(data) > attachReplayTailBytes {
		// 切尾只取最近 attachReplayTailBytes,并把起点对齐到安全边界:
		// 直接截断会把转义序列(OSC/CSI/DCS)拦腰切开,其载荷会被 xterm
		// 当普通文本显示 —— 退出 TUI(opencode 等)后刷新,屏上出现
		// "10;rgb:...""1R10..." 这类乱码。见 alignTailStart。
		data = data[alignTailStart(data, len(data)-attachReplayTailBytes):]
	}

	const chunk = 32 * 1024
	for len(data) > 0 {
		n := len(data)
		if n > chunk {
			n = chunk
		}
		if _, err := conn.Write(terminal.EncodeOutput(data[:n])); err != nil {
			return err
		}

		data = data[n:]
	}
	return nil
}

// alignTailStart moves the tail-cut start to a safe byte boundary:
//
//   - UTF-8 continuation bytes at the start are skipped, so a multi-byte
//     character cut in half never shows as a corrupted glyph;
//   - when the start is inside (or right after) an escape sequence, it
//     rewinds to the nearest ESC (0x1b, within 1KB): xterm then parses
//     the sequence from its head — its payload (OSC colors, CSI
//     responses, DCS data) is consumed silently instead of being echoed
//     as garbage text. Sequences whose terminator lies beyond the tail
//     end stay in "collecting" state and never render either.
func alignTailStart(b []byte, start int) int {
	if start >= len(b) {
		return start
	}
	for start < len(b) && b[start]&0xC0 == 0x80 {
		start++ // 跳过被切开的 UTF-8 续字节(丢弃半个字符而非显示乱码)
	}
	for i := start - 1; i >= 0 && start-i <= 1024; i-- {
		if b[i] == 0x1b {
			return i
		}
	}
	return start
}

// jitterSize nudges the PTY size (rows-1 → rows), each jump sending a real
// SIGWINCH to the foreground process group so the foreground program
// redraws its whole frame. Manual SIGWINCH does not reach the program
// through the shell; a real TIOCSWINSZ always does. Used after replaying
// history to a restored attach so the tail picture converges with the
// program's true state.
func (s *Session) jitterSize() {
	s.mu.Lock()
	cols, rows := s.lastCols, s.lastRows
	s.mu.Unlock()
	if cols <= 1 || rows <= 1 {
		return
	}
	if err := s.term.Resize(cols, rows-1); err == nil {
		_ = s.term.Resize(cols, rows)
	}
}

// outputPump is the session's single PTY reader, started once at session
// creation. It feeds the output ring and delivers output to the currently
// attached client (if any), so output is never lost or stolen between
// attaches. It exits when the terminal closes.
//
// A chunk is delivered live only when its start sequence is at or beyond
// the current attach's replay boundary; a chunk that fell into the
// attach's replay snapshot is skipped (the client already got it).
func (s *Session) outputPump() {
	buffer := make([]byte, 32*1024)
	for {
		n, err := s.term.Read(buffer)
		// 先处理数据再处理错误:PTY 最后一次读可能同时返回数据与
		// EOF(进程写最后一块输出后立即退出),若先走错误分支会把
		// 这块输出丢掉——镜像里就少了最后几字节(agent wait 看不见
		// 最终画面)。
		if n > 0 {
			// 数据处理的代码内联在下方,避免函数拆分影响可读性
			s.pumpChunk(buffer[:n])
		}
		if err != nil {
			select {
			case <-s.termExited:
			default:
				close(s.termExited)
			}
			return
		}
		if n == 0 {
			continue
		}
	}
}

// pumpChunk feeds one output chunk into the ring, mirror and client.
func (s *Session) pumpChunk(chunk []byte) {
	n := len(chunk)
	var deliverTo io.ReadWriter
	s.outMu.Lock()
	chunkStart := s.total
	s.total += int64(n)
	s.out.Write(chunk)
	if chunkStart >= s.replaySeq {
		s.mu.Lock()
		deliverTo = s.conn
		s.mu.Unlock()
	}
	// Fan the chunk out to read-only viewers registered before it started.
	// Sends are non-blocking: a viewer that falls too far behind is dropped
	// (it reconnects and gets a fresh replay snapshot) rather than stalling
	// the single PTY pump that the attached client also depends on.
	if len(s.viewers) > 0 {
		// Viewers get fully encoded frames (not raw chunks): the same queue
		// also carries out-of-band ViewerGeometry updates from resizes, so a
		// viewer that connects mid-session still renders the current size.
		var frame []byte
		for v := range s.viewers {
			if chunkStart < v.startSeq {
				continue
			}
			if frame == nil {
				frame = terminal.EncodeOutput(chunk)
			}
			select {
			case v.ch <- frame:
			default:
				delete(s.viewers, v)
				v.once.Do(func() { close(v.done) })
			}
		}
	}
	s.outMu.Unlock()

	if len(chunk) == 0 {
		return
	}

	// 镜像仿真器:输出 tee 一份进屏幕网格(agent 读屏/等待的数据源)。
	// 同时排空查询应答:无客户端附着时由我们应答(浏览器附着时 xterm
	// 会自己应答,应答被丢弃避免双答)。--answer-queries=false 关闭应答。
	var answers []byte
	s.mirrorMu.Lock()
	if s.mirror != nil {
		s.mirror.Write(chunk)
		s.mirrorVer++
		s.mirrorLast = time.Now()
		answers = s.mirror.DrainAnswers()
	}
	s.mirrorMu.Unlock()
	if len(answers) > 0 && deliverTo == nil && s.answerQueries {
		_, _ = s.term.Write(answers)
	}

	if deliverTo == nil {
		return
	}
	if _, err := deliverTo.Write(terminal.EncodeOutput(chunk)); err != nil {
		// Client is gone; the next attach replays the ring tail.
		return
	}
}

// frameReader yields one complete client message (one frame) per call.
// wsConn(WebSocket 连接)实现它;io.Pipe 等测试替身不实现,走逐块读取。
type frameReader interface {
	ReadMessage() ([]byte, error)
}

// masterToSlave relays client frames to the terminal.
//
// 帧读取:WebSocket 连接的 Read 是字节流,一次 Read 并不等于一帧 ——
// 输入帧超过单次缓冲(32KB)时会被拆成多段,只有第一段带类型字节,
// 其余段会被误判为独立帧(第二个"帧"以负载字节开头,解析即错)。
// 所以支持帧读取的连接按"一条完整消息 = 一帧"解析,帧大小只受服务端
// 读限(16MB)约束;不支持者为兼容测试/内部接口退回升级前的逐块路径。
func (s *Session) masterToSlave(ctx context.Context, conn io.ReadWriter, opts AttachOptions) error {
	// 每次 attach 的第一个 resize 帧额外做一次尺寸抖动,让内核向 PTY
	// 前台进程组发 SIGWINCH,强制前台程序整帧重绘。重放结束后画面因此
	// 与程序真实状态收敛(抹掉重放残余的半帧/旧几何内容)。手动向 shell
	// 发 SIGWINCH 无效(bash 不转发),真实 TIOCSWINSZ 才保证到达前台。
	firstResize := true

	// 帧解析后的分发逻辑(两种读取路径共用)
	dispatch := func(message terminal.ClientMessage) error {
		switch message.Type {
		case terminal.Input:
			if !opts.PermitWrite || len(message.Payload) == 0 {
				return nil
			}
			if _, err := s.term.Write(message.Payload); err != nil {
				return fmt.Errorf("failed to write received data to terminal: %w", err)
			}

		case terminal.Ping:
			if _, err := conn.Write(terminal.EncodePong()); err != nil {
				return ErrClientClosed
			}

		case terminal.CaptureResult:
			// Answer to a CaptureRequest sent by Session.Capture. A malformed
			// frame is ignored rather than fatal: it must not tear down an
			// otherwise healthy attachment (the waiter times out instead).
			if frame, err := terminal.DecodeCaptureResult(message.Payload); err == nil {
				s.resolveCapture(frame)
			}

		case terminal.Theme:
			s.SetViewerTheme(string(message.Payload))

		case terminal.ResizeTerminal:
			if opts.FixedCols > 0 && opts.FixedRows > 0 {
				return nil
			}
			args, err := terminal.ParseResizeArgs(message.Payload)
			if err != nil {
				return err
			}
			// 忽略"1 行"探测尺寸(任何客户端来源):FitAddon 在隐藏容器上
			// 会钳出 rows=1,写进 PTY 会让会话永久只剩一行、无法向下。
			// 真实尺寸(表达布局)的 resize 不会被误伤。
			if args.Columns < 2 || args.Rows < 2 {
				return nil
			}
			// Out-of-range geometry is dropped like the 1-row probe above:
			// honouring it would size the mirror grid from client input.
			if err := terminal.ValidateSize(args.Columns, args.Rows); err != nil {
				return nil
			}
			if err := s.resizeTerminal(args.Columns, args.Rows); err != nil {
				return fmt.Errorf("failed to resize terminal: %w", err)
			}
			// 记录最近一次成功尺寸,供恢复会话时 jitterSize 使用。
			s.mu.Lock()
			s.lastCols, s.lastRows = args.Columns, args.Rows
			s.mu.Unlock()
			if firstResize {
				firstResize = false
				if args.Rows > 1 && args.Columns > 1 {
					// 抖动:r-1 → r 两跳,各触发一次 SIGWINCH;失败只记录,
					// 不阻断正常 resize(前台程序最终按真实尺寸重绘)。
					if err := s.term.Resize(args.Columns, args.Rows-1); err == nil {
						_ = s.term.Resize(args.Columns, args.Rows)
					}
				}
			}
		}
		return nil
	}

	// 帧读取路径(WebSocket):一次 ReadMessage = 一帧
	if fr, ok := conn.(frameReader); ok {
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			message, err := fr.ReadMessage()
			if err != nil {
				return ErrClientClosed
			}
			if len(message) == 0 {
				continue
			}
			decoded, err := terminal.DecodeClientFrame(message)
			if err != nil {
				return err
			}
			if err := dispatch(decoded); err != nil {
				return err
			}
		}
	}

	buffer := make([]byte, 32*1024)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		n, err := conn.Read(buffer)
		if err != nil {
			return ErrClientClosed
		}

		message, err := terminal.DecodeClientFrame(buffer[:n])
		if err != nil {
			return err
		}
		if err := dispatch(message); err != nil {
			return err
		}
	}
}
