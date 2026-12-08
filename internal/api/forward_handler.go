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
		ListenAddress: server.options.Address,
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
		parts = append(parts, fmt.Sprintf("%d->%d(%s)", s.ListenPort, s.TargetPort, state))
	}
	return strings.Join(parts, ", ")
}
