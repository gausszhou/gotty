package forward

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"sync"
	"time"
)

const (
	// dialTimeout bounds how long a new forwarded connection waits for the
	// target. After the connection is established there is no deadline at
	// all: an SSH session may legitimately sit idle for hours.
	dialTimeout = 10 * time.Second
	// keepAlive lets the kernel notice dead peers without an application
	// heartbeat (SSH has its own; this is the transport-level backstop).
	keepAlive = 30 * time.Second
	// probeTimeout bounds the reachability test behind the table's "test"
	// button: it answers "is the target listening?" and must not hang the
	// dialog when a service is down or a firewall drops the SYN silently.
	probeTimeout = 3 * time.Second
	// Transient Accept errors (EMFILE/ENFILE) must not spin the accept loop.
	acceptBackoffMin = 5 * time.Millisecond
	acceptBackoffMax = time.Second
)

// ErrClosed is returned by Replace after the manager has been closed.
var ErrClosed = errors.New("port forwarding is shutting down")

type entry struct {
	spec    Spec
	ln      net.Listener
	active  bool
	errMsg  string
	removed bool
	conns   map[*connPair]struct{}
}

// connPair is one forwarded connection: the client socket and the dialed
// target. Both are closed together when the mapping is removed or the server
// shuts down.
type connPair struct {
	client net.Conn
	target net.Conn
}

// Manager owns the listeners, their accept loops and the active connections.
// It is safe for concurrent use; Start/Replace/Close are serialized.
type Manager struct {
	listenHost string
	targetHost string
	webPort    int
	store      *Store
	initial    []Spec

	ctx    context.Context
	cancel context.CancelFunc

	applyMu sync.Mutex // serializes whole Replace operations (persist + apply)
	mu      sync.Mutex // guards entries/closed/conns
	entries []*entry
	closed  bool
	wg      sync.WaitGroup
}

// NewManager builds a manager for the given listen host, target host and Web
// port (webPort == 0 means "unknown, chosen at bind time"). The target host
// normally equals the listen host (see ResolveTargetHost). initial is the
// list loaded from the store.
func NewManager(listenHost, targetHost string, webPort int, store *Store, initial []Spec) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	specs := append([]Spec(nil), initial...)
	if store == nil {
		store = NewStore("")
	}
	return &Manager{
		listenHost: listenHost,
		targetHost: targetHost,
		webPort:    webPort,
		store:      store,
		initial:    specs,
		ctx:        ctx,
		cancel:     cancel,
	}
}

// TargetHost is the address mappings dial (same host as the listen address,
// except wildcards which fall back to loopback).
func (m *Manager) TargetHost() string { return m.targetHost }

// Validate applies the same rules as Replace (the API pre-checks so it can
// answer 400 rather than persisting something invalid).
func (m *Manager) Validate(specs []Spec) error {
	return Validate(specs, m.webPort)
}

// Start binds the initial mappings. Bind failures are logged and recorded
// per entry but never returned: a busy port must not keep the web server
// down (0009 §3.4).
func (m *Manager) Start() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}

	m.entries = nil
	for _, spec := range m.initial {
		e := &entry{spec: spec, conns: make(map[*connPair]struct{})}
		m.bindLocked(e)
		m.entries = append(m.entries, e)
	}
	for _, e := range m.entries {
		m.logEntry(e)
	}
	active := 0
	for _, e := range m.entries {
		if e.active {
			active++
		}
	}
	if len(m.entries) > 0 {
		log.Printf("Port forwards: %d active, %d failed", active, len(m.entries)-active)
	}
	for _, e := range m.entries {
		m.serveLocked(e)
	}
	return m.statusLocked()
}

// Replace persists specs first, then reconciles the listeners. Persist
// failures leave both the file and the runtime untouched; bind failures keep
// the entry (so a restart retries) and only mark it inactive.
func (m *Manager) Replace(specs []Spec) ([]Status, error) {
	if err := Validate(specs, m.webPort); err != nil {
		return nil, err
	}

	m.applyMu.Lock()
	defer m.applyMu.Unlock()

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	m.mu.Unlock()

	if err := m.store.Save(specs); err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}

	current := make(map[int]*entry, len(m.entries))
	for _, e := range m.entries {
		current[e.spec.ListenPort] = e
	}

	next := make([]*entry, 0, len(specs))
	var started []*entry
	for _, spec := range specs {
		if e, ok := current[spec.ListenPort]; ok {
			delete(current, spec.ListenPort)
			// Rename in place: a label change must not drop live connections
			// (an SSH session through the mapping is the product here), so the
			// comparison covers routing only — the two ports.
			if e.spec.ListenPort == spec.ListenPort && e.spec.TargetPort == spec.TargetPort {
				e.spec.Name = spec.Name
				next = append(next, e)
				continue
			}
			// Same listen port, different target: rebinding is the only
			// honest way to make the change apply; existing connections on
			// the old target are dropped.
			m.removeEntryLocked(e)
		}
		e := &entry{spec: spec, conns: make(map[*connPair]struct{})}
		m.bindLocked(e)
		m.logEntry(e)
		next = append(next, e)
		started = append(started, e)
	}
	for _, e := range current {
		m.removeEntryLocked(e)
	}

	m.entries = next
	for _, e := range started {
		m.serveLocked(e)
	}
	return m.statusLocked(), nil
}

// ProbeResult is the outcome of a reachability test for one mapping.
type ProbeResult struct {
	ListenPort int
	Target     string
	Latency    time.Duration
}

// Probe dials the mapping's target from the server.
//
// It deliberately does not go through the forwarding listener: a bind failure
// is already reported as Status.Active/Error, while the question this answers
// is whether the service behind a working mapping is actually up.
func (m *Manager) Probe(listenPort int) (ProbeResult, error) {
	m.mu.Lock()
	target := ""
	for _, e := range m.entries {
		if e.spec.ListenPort == listenPort {
			target = net.JoinHostPort(m.targetHost, strconv.Itoa(e.spec.TargetPort))
			break
		}
	}
	m.mu.Unlock()
	if target == "" {
		return ProbeResult{}, fmt.Errorf("%w: no mapping listens on port %d", ErrNoMapping, listenPort)
	}

	start := time.Now()
	dialer := net.Dialer{Timeout: probeTimeout}
	conn, err := dialer.DialContext(m.ctx, "tcp", target)
	if err != nil {
		if m.ctx.Err() != nil {
			return ProbeResult{}, ErrClosed
		}
		return ProbeResult{ListenPort: listenPort, Target: target}, err
	}
	_ = conn.Close()
	return ProbeResult{ListenPort: listenPort, Target: target, Latency: time.Since(start)}, nil
}

// Status returns a snapshot in the user's list order.
func (m *Manager) Status() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

// Close stops accepting, drops every active connection and waits for the
// goroutines to unwind. It is idempotent.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	entries := m.entries
	m.entries = nil
	for _, e := range entries {
		m.removeEntryLocked(e)
	}
	m.mu.Unlock()

	m.cancel()
	m.wg.Wait()
}

func (m *Manager) statusLocked() []Status {
	out := make([]Status, 0, len(m.entries))
	for _, e := range m.entries {
		out = append(out, Status{
			Spec:        e.spec,
			Active:      e.active,
			Error:       e.errMsg,
			Connections: len(e.conns),
		})
	}
	return out
}

func (m *Manager) bindLocked(e *entry) {
	addr := net.JoinHostPort(m.listenHost, strconv.Itoa(e.spec.ListenPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		e.active = false
		e.errMsg = err.Error()
		return
	}
	e.ln = ln
	e.active = true
	e.errMsg = ""
}

func (m *Manager) serveLocked(e *entry) {
	if !e.active || e.ln == nil || e.removed {
		return
	}
	m.wg.Add(1)
	go m.acceptLoop(e, e.ln)
}

func (m *Manager) logEntry(e *entry) {
	listen := net.JoinHostPort(m.listenHost, strconv.Itoa(e.spec.ListenPort))
	target := net.JoinHostPort(m.targetHost, strconv.Itoa(e.spec.TargetPort))
	if e.active {
		log.Printf("Port forward: %s -> %s", listen, target)
		return
	}
	log.Printf("Port forward FAILED: %s -> %s: %s", listen, target, e.errMsg)
}

// removeEntryLocked marks an entry dead, closes its listener and drops its
// connections. The accept loop exits on net.ErrClosed; handle() notices the
// removal before registering a connection that raced with it.
func (m *Manager) removeEntryLocked(e *entry) {
	e.removed = true
	e.active = false
	if e.ln != nil {
		_ = e.ln.Close()
		e.ln = nil
	}
	for p := range e.conns {
		_ = p.client.Close()
		_ = p.target.Close()
	}
	clear(e.conns)
}

func (m *Manager) isCurrentLocked(e *entry) bool {
	if m.closed || e.removed {
		return false
	}
	for _, cur := range m.entries {
		if cur == e {
			return true
		}
	}
	return false
}

func (m *Manager) acceptLoop(e *entry, ln net.Listener) {
	defer m.wg.Done()

	var backoff time.Duration
	for {
		client, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if backoff == 0 {
				backoff = acceptBackoffMin
			} else if backoff < acceptBackoffMax {
				backoff *= 2
				if backoff > acceptBackoffMax {
					backoff = acceptBackoffMax
				}
			}
			log.Printf("Port forward %d: accept: %s (retrying in %s)", e.spec.ListenPort, err, backoff)
			select {
			case <-time.After(backoff):
			case <-m.ctx.Done():
				return
			}
			continue
		}
		backoff = 0

		m.mu.Lock()
		if !m.isCurrentLocked(e) {
			m.mu.Unlock()
			_ = client.Close()
			continue
		}
		m.wg.Add(1)
		m.mu.Unlock()
		go m.handle(e, client)
	}
}

func (m *Manager) handle(e *entry, client net.Conn) {
	defer m.wg.Done()
	defer client.Close()

	addr := net.JoinHostPort(m.targetHost, strconv.Itoa(e.spec.TargetPort))
	dialer := net.Dialer{Timeout: dialTimeout, KeepAlive: keepAlive}
	target, err := dialer.DialContext(m.ctx, "tcp", addr)
	if err != nil {
		if m.ctx.Err() == nil {
			log.Printf("Port forward %d -> %s: %s", e.spec.ListenPort, addr, err)
		}
		return
	}
	defer target.Close()

	pair := &connPair{client: client, target: target}
	m.mu.Lock()
	if !m.isCurrentLocked(e) {
		m.mu.Unlock()
		return
	}
	e.conns[pair] = struct{}{}
	m.mu.Unlock()
	defer m.removeConn(e, pair)

	proxy(client, target)
}

func (m *Manager) removeConn(e *entry, p *connPair) {
	m.mu.Lock()
	delete(e.conns, p)
	m.mu.Unlock()
}

// proxy copies both directions and propagates half-close, so a target that
// finishes (e.g. sshd after "exit") lets the client see EOF and exit instead
// of hanging until the socket times out.
func proxy(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go copyHalf(&wg, b, a)
	go copyHalf(&wg, a, b)
	wg.Wait()
}

func copyHalf(wg *sync.WaitGroup, dst, src net.Conn) {
	defer wg.Done()
	_, _ = io.Copy(dst, src)
	if tcp, ok := dst.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
	}
}
