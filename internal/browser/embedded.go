package browser

import (
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/gausszhou/gotty/internal/api"
	"github.com/gausszhou/gotty/internal/session"
	"github.com/gausszhou/gotty/internal/utils"
)

// NewEmbeddedServer boots an in-process gotty server bound to
// 127.0.0.1:0 and returns its base URL, the token required to create sessions
// through it, and a shutdown function. It is used by the browser engine and
// its e2e tests, which need a real gotty page without running the full Run
// loop — and without the manager's idle sweep, because the caller manages
// session lifetime explicitly (a browser-engine session may be attached long
// after the command exited; the sweep would remove it and the page would 404).
//
// The create token matters because this helper exposes the complete
// unauthenticated API on a loopback port: without it, any other local
// principal that discovers the ephemeral port could POST /api/sessions and
// have the server exec its command as the capture user. Only session creation
// is gated — the page itself never creates sessions (the caller does), so the
// token never reaches the browser.
func NewEmbeddedServer(opts *api.Options) (base, createToken string, shutdown func(), err error) {
	// Never mutate the caller's options: the token is per-process.
	effective := api.Options{
		Address:     "127.0.0.1",
		Port:        "0",
		PermitWrite: false,
		TitleFormat: "GoTTY",
	}
	if opts != nil {
		effective = *opts
	}
	createToken = utils.RandomString(32)
	effective.SessionCreateToken = createToken

	mgr := session.NewManager()
	srv, err := api.New(mgr, &effective)
	if err != nil {
		return "", "", nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", nil, fmt.Errorf("listen: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	// Same transport hardening as the main server: loopback or not, a local peer
	// must not be able to hold the helper open with a stalled header/body.
	httpSrv := &http.Server{
		Handler:           srv.SetupHandlers(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	go func() { _ = httpSrv.Serve(listener) }()
	return fmt.Sprintf("http://127.0.0.1:%d", port), createToken, func() {
		_ = httpSrv.Close()
		_ = listener.Close()
	}, nil
}
