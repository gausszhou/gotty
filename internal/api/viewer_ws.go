package api

import (
	"context"
	"errors"
	"log"
	"net/http"

	"github.com/coder/websocket"

	"github.com/gausszhou/gotty/internal/session"
	"github.com/gausszhou/gotty/internal/terminal"
)

// Read-only live viewer channel:
// GET /ws?session_id=…&mode=viewer
//
// The mirror channel (mode=mirror) is the agent-facing view: dirty text rows,
// no colors, no scrollback. This one is the human-facing view: it streams the
// raw PTY bytes with the same replay tail as an attach, so the watch page
// renders exactly what the driver sees (colors, cursor, images). It is still
// read-only — it never writes to the PTY, never resizes the terminal and never
// preempts the attached client.

// isViewerRequest reports whether the query asks for the live viewer channel.
func isViewerRequest(q queryGetter) bool {
	return q.Get("mode") == "viewer"
}

// serveViewerConnection runs one viewer subscription until the client leaves,
// the session ends, or the viewer falls too far behind.
func (server *Server) serveViewerConnection(r *http.Request, conn *websocket.Conn, sess *session.Session) {
	server.wsWG.Add(1)
	server.activeConns.Store(conn, struct{}{})
	defer func() {
		server.activeConns.Delete(conn)
		server.wsWG.Done()
		conn.CloseNow()
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// The viewer socket is server→client only; the reader goroutine exists to
	// notice a client going away (and to answer client pings). Without it a
	// half-closed client would only surface on the next write failure, which on
	// an idle screen may never come.
	go monitorReadLoop(ctx, conn, cancel)

	// A viewer holds no PTY state, but a half-open socket still wastes a
	// goroutine; probe it with control pings like the monitor channel does.
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	go watchConnection(watchCtx, conn, server.keepaliveOrDefault(), func(misses int) {
		log.Printf("Viewer %s: no pong after %d pings, closing half-open connection", sess.ID(), misses)
		_ = conn.CloseNow()
	})

	log.Printf("Viewer attached to %s from %s", sess.ID(), r.RemoteAddr)
	err := sess.ServeViewer(ctx, &wsConn{conn: conn, ctx: ctx}, session.ViewerOptions{
		WindowTitle: server.attachWindowTitle(sess, r.RemoteAddr),
	})
	// Give the watch page a clean end signal instead of the generic abnormal
	// close, so it can show the final state without probing: destruction and a
	// process that simply exited are both terminal for a viewer.
	//
	// The exited case keys off ErrTerminalClosed rather than sess.Exited():
	// the pump sees PTY EOF before the process is reaped, so Exited() can still
	// read false at this point and the close would degrade to an abrupt EOF.
	switch {
	case sess.State() == session.StateDestroyed:
		_ = conn.Close(websocket.StatusGoingAway, "session destroyed")
	case errors.Is(err, terminal.ErrTerminalClosed):
		_ = conn.Close(websocket.StatusGoingAway, "session exited")
	}
	switch {
	case err == nil, errors.Is(err, terminal.ErrTerminalClosed),
		errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		// Normal end: session gone or client left.
	default:
		log.Printf("Viewer %s ended: %s", sess.ID(), err)
	}
	log.Printf("Viewer detached from %s", sess.ID())
}
