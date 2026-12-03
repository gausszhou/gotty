package api

import (
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// guardWrite rejects state-changing API requests that a browser made from
// another origin.
//
// The REST plane carries no authentication, so the only thing that separates
// the real page from a hostile page in the same browser is the request metadata
// a browser attaches by itself: Sec-Fetch-Site, Origin and the declared
// Content-Type. The WebSocket upgrade has checked Origin all along
// (coder/websocket plus --ws-origin); the REST plane checked nothing, so a
// preflight-free cross-site POST (text/plain body — decoded as JSON regardless)
// was indistinguishable from the real client.
//
// Only browser evidence triggers the check, so non-browser clients keep working
// unchanged: curl, scripts and the gotty CLI send neither Origin nor
// Sec-Fetch-*.
func (server *Server) guardWrite(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isWriteMethod(r.Method) {
			handler.ServeHTTP(w, r)
			return
		}

		// A browser states the relationship itself; anything but same-origin (or
		// a user-initiated navigation, "none") is a cross-site request.
		switch r.Header.Get("Sec-Fetch-Site") {
		case "", "same-origin", "none":
		default:
			writeError(w, http.StatusForbidden, "cross-site request rejected")
			return
		}

		origin := r.Header.Get("Origin")
		if origin == "" {
			// No Origin: not a browser cross-origin request (curl, CLI, scripts).
			handler.ServeHTTP(w, r)
			return
		}

		// The Origin must address this server. Scheme is ignored: behind a
		// TLS-terminating proxy the browser's https origin arrives at a plain
		// HTTP listener.
		if !sameHost(origin, r.Host) && !server.originAllowed(origin) {
			writeError(w, http.StatusForbidden, "cross-origin request rejected")
			return
		}

		// A browser-originated body must be declared JSON. This also removes the
		// simple-request class: text/plain and the form encodings are the only
		// types a cross-site fetch can send without a CORS preflight.
		if ct := r.Header.Get("Content-Type"); ct != "" {
			if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
				writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
				return
			}
		}

		handler.ServeHTTP(w, r)
	})
}

// isWriteMethod reports whether a method mutates server state.
func isWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// originAllowed lets --ws-origin double as the opt-in allowlist for REST
// origins, so a deployment that already embeds the page in a trusted origin
// does not need a second flag.
func (server *Server) originAllowed(origin string) bool {
	return server.wsOriginMatcher != nil && server.wsOriginMatcher.MatchString(origin)
}

// sameHost reports whether the Origin URL addresses the same host as the
// request's Host header. Ports are compared only when both sides name one, so a
// proxy that forwards Host unchanged keeps working.
func sameHost(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	originHost, originPort := splitHostPort(u.Host)
	reqHost, reqPort := splitHostPort(host)
	if !strings.EqualFold(originHost, reqHost) {
		return false
	}
	if originPort == "" || reqPort == "" {
		return true
	}
	return originPort == reqPort
}

// splitHostPort returns the host without brackets and the port, if any.
func splitHostPort(v string) (host, port string) {
	if h, p, err := net.SplitHostPort(v); err == nil {
		return h, p
	}
	return strings.Trim(v, "[]"), ""
}
