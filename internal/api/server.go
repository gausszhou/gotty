package api

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"sync"
	noesctmpl "text/template"
	"time"

	"github.com/NYTimes/gziphandler"
	"github.com/coder/websocket"

	"github.com/gausszhou/gotty/internal/forward"
	"github.com/gausszhou/gotty/internal/pasteimage"
	"github.com/gausszhou/gotty/internal/session"
	"github.com/gausszhou/gotty/internal/utils"
)

// Server provides the HTTP REST API, the WebSocket attach endpoint and
// the static terminal page.
type Server struct {
	manager *session.Manager
	options *Options

	titleTemplate *noesctmpl.Template
	titleStore    *TitleStore

	// forwards owns the deployment-level port mappings (docs/feat/0009);
	// nil when the subsystem is disabled (embedded capture servers).
	forwards *forward.Manager

	// listenAddress is options.Address with the localhost/lan/all keywords
	// resolved (docs/feat/0009 §3); the API reports this concrete value.
	listenAddress string

	// pasteImages owns the bounded temp files behind POST
	// /api/sessions/{id}/paste-image (docs/feat/0013). Its directory is
	// created lazily, so deployments that never paste an image write nothing.
	pasteImages *pasteimage.Store
	// pasteMu serializes the save → inject step of image paste. Without it a
	// concurrent request can FIFO-evict this request's freshly saved files
	// between save and Session.Paste (docs/feat/0013 §2.3).
	pasteMu sync.Mutex

	wsOriginMatcher *regexp.Regexp

	activeConns sync.Map // *websocket.Conn -> struct{}
	wsWG        sync.WaitGroup

	// keepalive overrides the WebSocket liveness thresholds (see keepalive.go).
	// Zero value = defaultKeepalive; only tests shorten it.
	keepalive keepaliveConfig

	// waitSem bounds concurrent /wait long-polls (see maxConcurrentWaits).
	waitSem chan struct{}
}

// New creates a Server. It validates the embedded index page and parses
// the window title template (sent to clients on attach).
func New(manager *session.Manager, options *Options) (*Server, error) {
	if _, err := fs.ReadFile(staticFiles, "static/index.html"); err != nil {
		return nil, fmt.Errorf("index page not found in embedded static files: %w", err)
	}

	titleTemplate, err := noesctmpl.New("title").Parse(options.TitleFormat)
	if err != nil {
		return nil, fmt.Errorf("failed to parse window title format `%s`: %w", options.TitleFormat, err)
	}

	var originMatcher *regexp.Regexp
	if options.WSOrigin != "" {
		matcher, err := regexp.Compile(options.WSOrigin)
		if err != nil {
			return nil, fmt.Errorf("failed to compile regular expression of Websocket Origin `%s`: %w", options.WSOrigin, err)
		}
		originMatcher = matcher
	}

	// Port mappings are validated up front so a malformed file fails startup
	// before any listener (HTTP or forward) is opened. Bind failures are
	// handled later, per entry, by Manager.Start.
	listenAddress, err := resolveListenAddress(options.Address)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve listen address `%s`: %w", options.Address, err)
	}
	var forwards *forward.Manager
	if options.EnableForwards {
		webPort := 0
		if p, err := strconv.Atoi(options.Port); err == nil && p > 0 {
			webPort = p
		}
		store := forward.NewStore(options.ForwardsFile)
		specs, err := store.Load()
		if err != nil {
			return nil, fmt.Errorf("failed to load port forwards: %w", err)
		}
		if err := forward.Validate(specs, webPort); err != nil {
			return nil, fmt.Errorf("invalid port forwards: %w", err)
		}
		// Listen and dial share the same host: a service bound only to
		// --address must still be reachable. Wildcards fall back to loopback.
		forwards = forward.NewManager(listenAddress, forward.ResolveTargetHost(listenAddress), webPort, store, specs)
	}

	return &Server{
		manager:         manager,
		options:         options,
		titleTemplate:   titleTemplate,
		titleStore:      NewTitleStore(options.TitleFile),
		forwards:        forwards,
		listenAddress:   listenAddress,
		pasteImages:     pasteimage.NewStore(),
		wsOriginMatcher: originMatcher,
		waitSem:         make(chan struct{}, maxConcurrentWaits),
	}, nil
}

// Run starts the HTTP server. It blocks until ctx is canceled
// (immediate shutdown) or the graceful context is done
// (drain active connections first).
func (server *Server) Run(ctx context.Context, options ...RunOption) error {
	opts := &RunOptions{gracefullCtx: context.Background()}
	for _, opt := range options {
		opt(opts)
	}

	server.manager.Start(ctx)

	// Port mappings bind before the HTTP listener: the log then reports a
	// complete picture, and an HTTP bind failure still tears them down via
	// the deferred Close.
	if server.forwards != nil {
		server.forwards.Start()
		defer server.forwards.Close()
	}

	defer func() { _ = server.pasteImages.Close() }()

	srv := &http.Server{
		Handler: server.setupHandlers(),
		// Bound how long an unauthenticated peer can hold a connection by
		// stalling headers or a body. WriteTimeout stays zero: /wait long-polls
		// for up to five minutes and WebSocket connections are hijacked, where
		// server deadlines no longer apply (liveness is the ping/pong keepalive).
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	if server.options.PermitWrite {
		log.Printf("Permitting clients to write input to the PTY.")
	}
	if server.options.Port == "0" {
		log.Printf("Port number configured to `0`, choosing a random port")
	}

	if server.listenAddress != server.options.Address {
		log.Printf("Address `%s` resolved to %s", server.options.Address, server.listenAddress)
	}
	hostPort := net.JoinHostPort(server.listenAddress, server.options.Port)
	listener, err := net.Listen("tcp", hostPort)
	if err != nil {
		return fmt.Errorf("failed to listen at `%s`: %w", hostPort, err)
	}

	scheme := "http"
	if server.options.EnableTLS {
		scheme = "https"
	}
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	log.Printf("HTTP server is listening at: %s", scheme+"://"+host+":"+port)
	if server.listenAddress == "0.0.0.0" {
		for _, address := range listAddresses() {
			log.Printf("Alternative URL: %s", scheme+"://"+address+":"+port)
		}
	}

	srvErr := make(chan error, 1)
	go func() {
		if server.options.EnableTLS {
			crtFile := utils.Expand(server.options.TLSCrtFile)
			keyFile := utils.Expand(server.options.TLSKeyFile)
			log.Printf("TLS crt file: %s", crtFile)
			log.Printf("TLS key file: %s", keyFile)
			err = srv.ServeTLS(listener, crtFile, keyFile)
		} else {
			err = srv.Serve(listener)
		}
		if err != nil {
			srvErr <- err
		}
	}()

	// Graceful shutdown: drain request handlers, then force-close
	// hijacked WebSocket connections so that attach loops unwind. Port
	// forwards are dropped first: they carry long-lived connections that
	// have nothing to drain (an SSH session lives in sshd, not here).
	go func() {
		select {
		case <-opts.gracefullCtx.Done():
			if server.forwards != nil {
				server.forwards.Close()
			}
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = srv.Shutdown(shutdownCtx)
			cancel()
			server.activeConns.Range(func(key, _ interface{}) bool {
				conn := key.(*websocket.Conn)
				_ = conn.Close(websocket.StatusGoingAway, "server shutting down")
				return true
			})
			server.wsWG.Wait()
		case <-ctx.Done():
			if server.forwards != nil {
				server.forwards.Close()
			}
			_ = srv.Close()
		}
	}()

	select {
	case err = <-srvErr:
		if err == http.ErrServerClosed { // by graceful ctx
			err = nil
		} else {
			log.Printf("HTTP server error: %s", err)
		}
	case <-ctx.Done():
		_ = srv.Close()
		err = ctx.Err()
	}

	return err
}

// setupHandlers wires the route table:
//
//	GET  /                          terminal page (vite build 产物)
//	GET  /main.js                   前端 bundle
//	GET  /favicon.png               favicon
//	POST /api/sessions              create session (client id → idempotent/resurrect)
//	POST /api/sessions/status       batch liveness of client manifest ids
//	GET  /api/sessions/{id}         session detail
//	DELETE /api/sessions/{id}       destroy session
//	POST /api/sessions/{id}/resize
//	POST /api/sessions/{id}/signal
//	POST /api/sessions/{id}/paste-image   upload images + paste their paths
//	GET  /api/title                 deployment-wide page title (browser tab)
//	PUT  /api/title                 save the page title {"title": "..."}
//	GET  /api/forwards              port mappings + runtime status
//	PUT  /api/forwards              replace the mapping list (settings dialog)
//	POST /api/forwards/test         dial one mapping's target (table "test")
//	GET  /ws                        WebSocket(单连接多路复用;?mode=mirror 为只读监视通道)
//
// 注意:没有全量会话列表(客户端 localStorage 清单是列表来源,ADR 0001)。
// GET /api/sessions 是按设备作用域的列表(ADR 0003):必须带
// X-Gotty-Client 头,只返回该设备创建且存活的会话。
// 单连接多路复用已实现(见 docs/design/ws-multiplex.md):一条 WS 承载 N 个
// 会话通道,按路由帧 [session_id 16B][type][len][payload] 分发。
func (server *Server) setupHandlers() http.Handler {
	staticFS, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic("failed to create static filesystem sub-root")
	}
	staticFileHandler := http.FileServer(http.FS(staticFS))

	apiMux := http.NewServeMux()

	// REST API — session management
	apiMux.HandleFunc("POST /api/sessions", server.handleCreateSession)
	apiMux.HandleFunc("GET /api/sessions", server.handleListSessions)
	apiMux.HandleFunc("POST /api/sessions/status", server.handleSessionStatus)
	apiMux.HandleFunc("GET /api/sessions/{id}", server.handleGetSession)
	apiMux.HandleFunc("PUT /api/sessions/{id}/title", server.handleUpdateTitle)
	apiMux.HandleFunc("PUT /api/sessions/{id}/lock", server.handleUpdateLocked)
	apiMux.HandleFunc("DELETE /api/sessions/{id}", server.handleDeleteSession)
	apiMux.HandleFunc("POST /api/sessions/{id}/resize", server.handleResizeSession)
	apiMux.HandleFunc("POST /api/sessions/{id}/signal", server.handleSignalSession)

	// REST API — agent driving (backed by the screen mirror)
	apiMux.HandleFunc("GET /api/sessions/{id}/screen", server.handleGetScreen)
	apiMux.HandleFunc("POST /api/sessions/{id}/wait", server.handleWaitSession)
	apiMux.HandleFunc("POST /api/sessions/{id}/keys", server.handleKeys)
	apiMux.HandleFunc("POST /api/sessions/{id}/paste-image", server.handlePasteImages)
	apiMux.HandleFunc("POST /api/sessions/{id}/mouse", server.handleMouse)
	apiMux.HandleFunc("GET /api/sessions/{id}/mouse", server.handleMouseState)

	// REST API — attached capture engine (M4): the browser composites, the
	// server relays the request and stores the latest result.
	apiMux.HandleFunc("POST /api/sessions/{id}/capture", server.handleCaptureSession)
	apiMux.HandleFunc("GET /api/sessions/{id}/captures/latest", server.handleLatestCapture)

	// REST API — deployment-wide page title
	apiMux.HandleFunc("GET /api/title", server.handleGetTitle)
	apiMux.HandleFunc("PUT /api/title", server.handlePutTitle)

	// REST API — deployment-level port mappings (docs/feat/0009)
	apiMux.HandleFunc("GET /api/forwards", server.handleGetForwards)
	apiMux.HandleFunc("PUT /api/forwards", server.handlePutForwards)
	apiMux.HandleFunc("POST /api/forwards/test", server.handleTestForward)

	// Site — vite build 产物(仅根路径;未知路径 404)
	apiMux.HandleFunc("GET /{$}", server.handleIndex)
	apiMux.Handle("GET /main.js", http.StripPrefix("/", staticFileHandler))
	apiMux.Handle("GET /favicon.png", http.StripPrefix("/", staticFileHandler))

	// 写路由先过来源守卫:header 与 gzip 包在外层,403/415 也带上安全头与压缩。
	var siteHandler http.Handler = server.guardWrite(apiMux)
	siteHandler = gziphandler.GzipHandler(server.wrapHeaders(siteHandler))
	siteHandler = server.wrapLogger(siteHandler)

	mux := http.NewServeMux()
	mux.Handle("/", siteHandler)
	mux.Handle("GET /ws", server.wrapLogger(http.HandlerFunc(server.handleWS)))

	return mux
}

// SetupHandlers returns the full route handler (site + REST + WS).
// Exported for embedded drivers that run a gotty server inside the same
// process but manage their own listener (e.g. the capture browser engine).
func (server *Server) SetupHandlers() http.Handler {
	return server.setupHandlers()
}

// handleIndex serves the terminal page (vite build 产物,直接透传)。
func (server *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	content, err := fs.ReadFile(staticFiles, "static/index.html")
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Write(content)
}

// attachWindowTitle renders the window title for an attached session.
func (server *Server) attachWindowTitle(sess *session.Session, remoteAddr string) []byte {
	titleVars := server.titleVariables(
		[]string{"server", "master", "session"},
		map[string]map[string]interface{}{
			"server": server.options.TitleVariables,
			"master": {
				"remote_addr": remoteAddr,
			},
			"session": {
				"id":      sess.ID(),
				"command": sess.Command(),
				"argv":    sess.Args(),
				"pid":     sess.PID(),
			},
		},
	)

	titleBuf := new(bytes.Buffer)
	if err := server.titleTemplate.Execute(titleBuf, titleVars); err != nil {
		log.Printf("Failed to fill window title template: %s", err)
		return nil
	}
	return titleBuf.Bytes()
}

// titleVariables merges maps in a specified order.
// varUnits are name-keyed maps, whose names will be iterated using order.
func (server *Server) titleVariables(order []string, varUnits map[string]map[string]interface{}) map[string]interface{} {
	titleVars := map[string]interface{}{}

	for _, name := range order {
		vars, ok := varUnits[name]
		if !ok {
			panic("title variable name error")
		}
		for key, val := range vars {
			titleVars[key] = val
		}
	}

	// safe net for conflicted keys
	for _, name := range order {
		titleVars[name] = varUnits[name]
	}

	return titleVars
}

// listAddresses enumerates the addresses of all network interfaces.
func listAddresses() (addresses []string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []string{}
	}

	addresses = make([]string, 0, len(ifaces))
	for _, iface := range ifaces {
		ifAddrs, _ := iface.Addrs()
		for _, ifAddr := range ifAddrs {
			switch v := ifAddr.(type) {
			case *net.IPNet:
				addresses = append(addresses, v.IP.String())
			case *net.IPAddr:
				addresses = append(addresses, v.IP.String())
			}
		}
	}
	return addresses
}
