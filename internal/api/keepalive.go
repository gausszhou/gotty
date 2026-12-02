package api

import (
	"context"
	"time"
)

// Server-side WebSocket liveness detection.
//
// The browser pings the server every 5s with application-level '2' frames, but
// that only proves the client→server direction is alive. Nothing makes the
// server notice a client that vanished *without* a TCP FIN (laptop lid closed,
// Wi-Fi → cellular handover, NAT silently dropping the flow): the read loop
// just blocks in Read forever, and the OS keepalive only fires after hours.
//
// That leaks sessions. A session whose attached client is dead stays in
// StateRunning, and Manager's idle expiry only reclaims StateIdle sessions
// (see DestroyExpired), so --timeout never applies to it.
//
// The probe is a WebSocket *control* ping (opPing). The browser answers it from
// its network stack even while the page's JS timers are throttled in a
// background tab — which is exactly why an "inbound frame deadline" is not
// used here: a hidden tab may legitimately go minutes without sending any
// application frame, so that would kill healthy connections. The app-level '2'
// byte cannot be used in this direction either: it means Ping C→S and Pong S→C,
// and the client correctly treats a received '2' as a Pong and never answers
// it (answering used to create an infinite reflection loop).
const (
	// wsPingInterval is the pause between two control pings.
	wsPingInterval = 10 * time.Second
	// wsPingTimeout bounds one ping→pong round trip.
	wsPingTimeout = 10 * time.Second
	// wsPingMissLimit is the number of consecutive failed round trips tolerated
	// before the peer is considered gone. One lost round trip is normal on a
	// lossy link; two in a row means it is not coming back.
	wsPingMissLimit = 2
)

// pinger is the subset of *websocket.Conn the watchdog needs. Extracted so the
// miss/reset logic is unit-testable without a real connection.
type pinger interface {
	Ping(ctx context.Context) error
}

// keepaliveConfig holds the thresholds. The zero value means "use the
// defaults"; tests inject a shortened one. There is deliberately no CLI flag:
// this is a liveness threshold, not something users should have to tune.
type keepaliveConfig struct {
	interval time.Duration
	timeout  time.Duration
	misses   int
}

var defaultKeepalive = keepaliveConfig{
	interval: wsPingInterval,
	timeout:  wsPingTimeout,
	misses:   wsPingMissLimit,
}

// keepaliveOrDefault resolves the per-server override, if any.
func (server *Server) keepaliveOrDefault() keepaliveConfig {
	if server.keepalive.interval <= 0 {
		return defaultKeepalive
	}
	return server.keepalive
}

// watchConnection pings p until cfg.misses consecutive round trips fail, then
// calls onDead once and returns. It returns quietly when ctx is done (the
// connection finished for some other reason).
//
// The caller MUST keep a Read in flight on the same connection: coder/websocket
// processes incoming control frames — and matches pongs to pings — on the read
// path, so a watchdog on a connection nobody reads would time out every ping.
// Both call sites (serveMultiplex, serveMonitorHandshake) have exactly one read
// loop, which is also why no extra reader may be started here.
//
// The loop is sequential rather than ticker-driven on purpose: a ping that
// blocks behind a backed-up write path must not pile further pings up behind
// it, and a slow-but-alive client should be measured one round trip at a time.
func watchConnection(ctx context.Context, p pinger, cfg keepaliveConfig, onDead func(misses int)) {
	timer := time.NewTimer(cfg.interval)
	defer timer.Stop()

	misses := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		pctx, cancel := context.WithTimeout(ctx, cfg.timeout)
		err := p.Ping(pctx)
		cancel()

		if err != nil {
			// ctx cancelled while ping was waiting: the connection is already
			// finished, this is not a liveness verdict.
			if ctx.Err() != nil {
				return
			}
			misses++
			if misses >= cfg.misses {
				onDead(misses)
				return
			}
		} else {
			misses = 0
		}
		timer.Reset(cfg.interval)
	}
}
