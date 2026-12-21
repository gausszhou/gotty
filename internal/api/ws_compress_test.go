package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/gausszhou/gotty/internal/terminal"
)

// TestWebSocketCompressionNegotiation verifies the RFC 7692 option: with
// WSCompress enabled the server accepts permessage-deflate, and with it
// disabled the extension header is absent even when the client offers it.
func TestWebSocketCompressionNegotiation(t *testing.T) {
	cases := []struct {
		name     string
		compress bool
		wantExt  bool
	}{
		{name: "enabled", compress: true, wantExt: true},
		{name: "disabled", compress: false, wantExt: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts, _ := newTestServer(t, func(o *Options) {
				o.WSCompress = tc.compress
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
			conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
				Subprotocols:    terminal.Protocols,
				CompressionMode: websocket.CompressionContextTakeover,
			})
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			defer conn.CloseNow()

			ext := resp.Header.Get("Sec-WebSocket-Extensions")
			got := strings.Contains(ext, "permessage-deflate")
			if got != tc.wantExt {
				t.Fatalf("Sec-WebSocket-Extensions = %q, want permessage-deflate=%v", ext, tc.wantExt)
			}
		})
	}
}

// TestWebSocketCompressionCarriesTerminalOutput exercises the negotiated
// connection end to end: a multiplexed attach still receives output bytes
// (compression is transparent above the route-frame layer).
func TestWebSocketCompressionCarriesTerminalOutput(t *testing.T) {
	ts, _ := newTestServer(t, func(o *Options) {
		o.WSCompress = true
	})
	created := createSession(t, ts, `{"command":"cat"}`)
	id := created["id"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Subprotocols:    terminal.Protocols,
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.CloseNow()

	sendRoute(t, conn, id, terminal.Attach, nil)
	if _, msg := readRoute(t, conn); msg.Type != terminal.AttachOK {
		t.Fatalf("unexpected attach frame type `%c`", msg.Type)
	}
	readRouteUntil(t, conn, terminal.SetReplayDone)
	sendRoute(t, conn, id, terminal.Input, []byte("compressed-echo\n"))
	_, payload := readEchoRoute(t, conn, id, "compressed-echo")
	if !strings.Contains(string(payload), "compressed-echo") {
		t.Fatalf("echo payload = %q", payload)
	}
}
