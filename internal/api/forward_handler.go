package api

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/gausszhou/gotty/internal/forward"
)

// forwardsResponse is the wire shape shared by GET and PUT. ListenAddress /
// TargetAddress are read-only display fields: the settings dialog only edits
// the two ports, the hosts are deployment constants (docs/feat/0009 §3.3).
type forwardsResponse struct {
	ListenAddress string           `json:"listen_address"`
	TargetAddress string           `json:"target_address"`
	Forwards      []forward.Status `json:"forwards"`
}

func (server *Server) forwardsResponse(statuses []forward.Status) forwardsResponse {
	return forwardsResponse{
		ListenAddress: server.listenAddress,
		TargetAddress: server.forwards.TargetHost(),
		Forwards:      statuses,
	}
}

// handleGetForwards implements GET /api/forwards — the current list plus
// runtime status (active/error/connections).
func (server *Server) handleGetForwards(w http.ResponseWriter, r *http.Request) {
	if server.forwards == nil {
		writeError(w, http.StatusServiceUnavailable, "port forwarding is disabled")
		return
	}
	writeJSON(w, http.StatusOK, server.forwardsResponse(server.forwards.Status()))
}

// handlePutForwards replaces the whole list. Validation errors reject the
// request before anything is persisted; bind failures are reported per row
// and still persisted so a restart retries them (0009 §3.3).
func (server *Server) handlePutForwards(w http.ResponseWriter, r *http.Request) {
	if server.forwards == nil {
		writeError(w, http.StatusServiceUnavailable, "port forwarding is disabled")
		return
	}

	var req struct {
		Forwards *[]forward.Spec `json:"forwards"`
	}
	if err := decodeJSON(w, r, &req, maxSmallBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Forwards == nil {
		writeError(w, http.StatusBadRequest, "missing forwards")
		return
	}
	specs := *req.Forwards
	// Labels are display text: trim before storing so a rename through the
	// table cannot persist accidental whitespace.
	for i := range specs {
		specs[i].Name = strings.TrimSpace(specs[i].Name)
	}

	if err := server.forwards.Validate(specs); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	before := server.forwards.Status()
	statuses, err := server.forwards.Replace(specs)
	if err != nil {
		if errors.Is(err, forward.ErrClosed) {
			writeError(w, http.StatusServiceUnavailable, "port forwarding is shutting down")
			return
		}
		log.Printf("Failed to persist port forwards: %s", err)
		writeError(w, http.StatusInternalServerError, "failed to persist port forwards")
		return
	}

	// Audit trail: opening a listener changes the machine's exposure, so the
	// actor and the before/after lists belong in the log even though the API
	// is already inside the "can execute commands" trust boundary.
	log.Printf("Port forwards changed by %s: %s -> %s", r.RemoteAddr, describeForwards(before), describeForwards(statuses))
	writeJSON(w, http.StatusOK, server.forwardsResponse(statuses))
}

// handleTestForward implements POST /api/forwards/test — dial the target of
// one mapping from the server and report whether it answered.
//
// A failed dial is a normal result (200 with ok:false): the row renders the
// reason, and "target is down" is not an API malfunction.
func (server *Server) handleTestForward(w http.ResponseWriter, r *http.Request) {
	if server.forwards == nil {
		writeError(w, http.StatusServiceUnavailable, "port forwarding is disabled")
		return
	}

	var req struct {
		ListenPort int `json:"listen_port"`
	}
	if err := decodeJSON(w, r, &req, maxSmallBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.ListenPort < 1 || req.ListenPort > 65535 {
		writeError(w, http.StatusBadRequest, "listen_port out of range (1-65535)")
		return
	}

	result, err := server.forwards.Probe(req.ListenPort)
	resp := struct {
		OK         bool   `json:"ok"`
		ListenPort int    `json:"listen_port"`
		Target     string `json:"target,omitempty"`
		LatencyMS  int64  `json:"latency_ms"`
		Error      string `json:"error,omitempty"`
	}{OK: err == nil, ListenPort: req.ListenPort, Target: result.Target}
	if err == nil {
		resp.LatencyMS = result.Latency.Milliseconds()
	}
	switch {
	case err == nil:
	case errors.Is(err, forward.ErrNoMapping):
		writeError(w, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, forward.ErrClosed):
		writeError(w, http.StatusServiceUnavailable, "port forwarding is shutting down")
		return
	default:
		resp.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func describeForwards(statuses []forward.Status) string {
	if len(statuses) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(statuses))
	for _, s := range statuses {
		state := "active"
		if !s.Active {
			state = "failed: " + s.Error
		}
		label := ""
		if s.Name != "" {
			label = s.Name + " "
		}
		parts = append(parts, fmt.Sprintf("%s%d->%d(%s)", label, s.ListenPort, s.TargetPort, state))
	}
	return strings.Join(parts, ", ")
}
