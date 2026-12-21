package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/gausszhou/gotty/internal/session"
	"github.com/gausszhou/gotty/internal/terminal"
	"github.com/gausszhou/gotty/internal/utils"
)

// Rest API — session management.
// 列表由客户端清单(localStorage)驱动;服务端只按 id 提供:
// 创建(幂等/复活)、详情、状态批量查询、销毁、重命名、锁定、resize/signal。

// Limits on the per-session launch parameters (0005 §2.4). They are not a
// security boundary — being able to create a session already means running a
// process — but they keep a single request from becoming a memory amplifier.
const (
	maxSessionEnvVars = 256
	// maxSessionArgs/maxSessionArgsSize bound argv: it is copied into
	// exec.Command and fails only at the kernel ARG_MAX, so an unbounded list is
	// a per-request allocation the env caps do not cover.
	maxSessionArgs     = 256
	maxSessionArgsSize = 64 << 10
	maxSessionEnvSize  = 64 << 10
	maxEnvNameLen      = 128
	maxEnvValueLen     = 16 << 10
	maxTermLen         = 64
	// maxSessionScrollback caps a session-level history override. Unlike env
	// (a few KiB) scrollback is the real memory knob — every retained line
	// costs cols×cell bytes — so an unbounded value is a one-request memory
	// amplifier. 10000 is the x/vt default and roughly 130MB at 120 columns;
	// raising the ceiling for every session is an operator decision
	// (`serve --scrollback`).
	maxSessionScrollback = 10000
)

type createSessionRequest struct {
	ID      string   `json:"id"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Width   int      `json:"width"`
	Height  int      `json:"height"`

	// Per-session launch parameters (0005 §2.4): env overrides, working
	// directory, TERM and the history budget for this session's mirror.
	Env        []string `json:"env"`
	Cwd        string   `json:"cwd"`
	Term       string   `json:"term"`
	Scrollback *int     `json:"scrollback"`

	// InheritCwdFrom asks the server to start a new session in the live
	// working directory of another session (the active tab in the web UI).
	// Explicit Cwd wins; an unresolvable source falls back to the default.
	InheritCwdFrom string `json:"inherit_cwd_from,omitempty"`
}

// validateSessionParams rejects malformed per-session launch parameters.
func validateSessionParams(req *createSessionRequest) error {
	if req.Cwd != "" {
		info, err := os.Stat(req.Cwd)
		if err != nil {
			return fmt.Errorf("cwd does not exist: %s", req.Cwd)
		}
		if !info.IsDir() {
			return fmt.Errorf("cwd is not a directory: %s", req.Cwd)
		}
	}
	if req.InheritCwdFrom != "" && !utils.IsValidSessionID(req.InheritCwdFrom) {
		return fmt.Errorf("invalid inherit_cwd_from: must be 16 base36 characters")
	}
	if len(req.Env) > maxSessionEnvVars {
		return fmt.Errorf("too many env entries (max %d)", maxSessionEnvVars)
	}
	total := 0
	for _, kv := range req.Env {
		if err := validateEnvEntry(kv); err != nil {
			return err
		}
		total += len(kv)
	}
	if total > maxSessionEnvSize {
		return fmt.Errorf("env too large (max %d bytes)", maxSessionEnvSize)
	}
	if len(req.Args) > maxSessionArgs {
		return fmt.Errorf("too many args (max %d)", maxSessionArgs)
	}
	argsTotal := 0
	for _, a := range req.Args {
		argsTotal += len(a)
	}
	if argsTotal > maxSessionArgsSize {
		return fmt.Errorf("args too large (max %d bytes)", maxSessionArgsSize)
	}
	if req.Term != "" {
		if len(req.Term) > maxTermLen {
			return fmt.Errorf("term too long (max %d bytes)", maxTermLen)
		}
		for _, r := range req.Term {
			if r < 0x20 || r == 0x7f {
				return fmt.Errorf("term contains control characters")
			}
		}
	}
	if req.Scrollback != nil {
		if *req.Scrollback < 0 {
			return fmt.Errorf("scrollback must be >= 0")
		}
		if *req.Scrollback > maxSessionScrollback {
			return fmt.Errorf("scrollback too large (max %d)", maxSessionScrollback)
		}
	}
	// Dimensions are a memory multiplier on the per-session mirror, so they use
	// the same positive-and-bounded rule as the PTY layer. Sending one half of
	// the pair is a client bug, not "use the default".
	if req.Width != 0 || req.Height != 0 {
		if err := terminal.ValidateSize(req.Width, req.Height); err != nil {
			return err
		}
	}
	return nil
}

// validateEnvEntry requires a K=V pair with a POSIX-ish variable name.
func validateEnvEntry(kv string) error {
	i := strings.Index(kv, "=")
	if i <= 0 {
		return fmt.Errorf("invalid env entry %q: expected K=V", kv)
	}
	name := kv[:i]
	if len(name) > maxEnvNameLen {
		return fmt.Errorf("invalid env entry: variable name too long (max %d)", maxEnvNameLen)
	}
	for j, r := range name {
		ok := r == '_' ||
			(r >= 'A' && r <= 'Z') ||
			(r >= 'a' && r <= 'z') ||
			(j > 0 && r >= '0' && r <= '9')
		if !ok {
			return fmt.Errorf("invalid env entry: bad variable name %q", name)
		}
	}
	if len(kv)-i-1 > maxEnvValueLen {
		return fmt.Errorf("invalid env entry %q: value too long (max %d)", name, maxEnvValueLen)
	}
	return nil
}

type sessionStatusResponse struct {
	// Sessions keyed by id, alive ones only.
	Sessions map[string]session.StateDescription `json:"sessions"`
}

// listSessionsResponse is the device-scoped list (ADR 0003): only sessions
// created by the caller's client id, alive ones only.
type listSessionsResponse struct {
	Sessions []session.StateDescription `json:"sessions"`
}

// handleCreateSession implements POST /api/sessions.
// A client-chosen id (16 base36 chars) makes the call idempotent
// (alive → existing session) or resurrect the recorded session
// (record → rebuild with the recorded command, run_count+1).
// Without an id the server generates one (legacy clients).
// createTokenHeader carries the token an in-process helper (browser capture
// engine) presents when it creates sessions via the embedded loopback listener.
const createTokenHeader = "X-Gotty-Create-Token"

// clientIDHeader carries the creating device's id (the CLI's client id,
// ADR 0003). Optional on create (absent = no owner, e.g. the web UI) and
// required on the device-scoped list.
const clientIDHeader = "X-Gotty-Client"

func (server *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	// Session creation is the exec primitive: every created session runs a
	// caller-chosen command as this process's uid. On the embedded helper the
	// listener is loopback-only but other local principals can reach it, so a
	// create token separates the helper from the rest of the host.
	if token := server.options.SessionCreateToken; token != "" {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(createTokenHeader)), []byte(token)) != 1 {
			writeError(w, http.StatusForbidden, "session creation requires the embedded helper token")
			return
		}
	}
	var req createSessionRequest
	if err := decodeJSON(w, r, &req, maxCreateBodyBytes); err != nil && !errors.Is(err, io.EOF) {
		writeDecodeError(w, err)
		return
	}

	if req.ID != "" && !utils.IsValidSessionID(req.ID) {
		writeError(w, http.StatusBadRequest, "invalid session id: must be 16 base36 characters")
		return
	}
	if err := validateSessionParams(&req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Cwd == "" && req.InheritCwdFrom != "" {
		req.Cwd = server.resolveInheritedCwd(req.InheritCwdFrom)
	}
	clientID := strings.TrimSpace(r.Header.Get(clientIDHeader))
	if clientID != "" && !utils.IsValidSessionID(clientID) {
		writeError(w, http.StatusBadRequest, "invalid client id: must be 16 base36 characters")
		return
	}

	command := req.Command
	args := req.Args
	if command == "" {
		// 空命令统一回退到 CLI 默认命令(新建会话用)。
		// 复活会话由 CreateWithID 用记录命令重建,不受此回退影响。
		command = server.options.DefaultCommand
		args = server.options.DefaultArgs
	}

	var termOpts []terminal.Option
	if req.Width > 0 && req.Height > 0 {
		termOpts = append(termOpts, terminal.WithInitialSize(req.Width, req.Height))
	}
	if len(req.Env) > 0 {
		termOpts = append(termOpts, terminal.WithEnv(req.Env))
	}
	if req.Cwd != "" {
		termOpts = append(termOpts, terminal.WithWorkDir(req.Cwd))
	}
	if req.Term != "" {
		termOpts = append(termOpts, terminal.WithTerm(req.Term))
	}

	sess, created, err := server.manager.CreateWithID(req.ID, clientID, command, args, termOpts...)
	if err != nil {
		switch err {
		case session.ErrTooManySessions:
			writeError(w, http.StatusServiceUnavailable, "too many sessions")
		case session.ErrNoCommand:
			writeError(w, http.StatusBadRequest, "no command given")
		default:
			log.Printf("Failed to create session: %s", err)
			writeError(w, http.StatusInternalServerError, "failed to create session")
		}
		return
	}

	// Session-level history budget (0005 §2.4) overrides the serve default.
	if req.Scrollback != nil {
		sess.SetScrollbackLines(*req.Scrollback)
	}

	status := http.StatusCreated
	if !created {
		// 幂等命中已有会话
		status = http.StatusOK
	}
	log.Printf("Session created: %s (%s %v)", sess.ID(), sess.Command(), sess.Args())
	writeJSON(w, status, sess.StateDescription())
}

// resolveInheritedCwd returns the live working directory of the source
// session, or "" when it cannot be resolved. Inheritance is best-effort: a
// stale tab id, an exited shell, an unsupported platform, or a deleted
// directory falls back to the normal default instead of failing creation.
func (server *Server) resolveInheritedCwd(id string) string {
	src, err := server.manager.Get(id)
	if err != nil || src.Exited() || src.State() == session.StateDestroyed {
		return ""
	}
	dir, err := src.CurrentWorkDir()
	if err != nil || dir == "" {
		return ""
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

// handleSessionStatus implements POST /api/sessions/status.
// The client manifest polls this to learn which of its ids are alive.
func (server *Server) handleSessionStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := decodeJSON(w, r, &req, maxSmallBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}

	resp := sessionStatusResponse{
		Sessions: map[string]session.StateDescription{},
	}
	for _, sess := range server.manager.Status(req.IDs) {
		resp.Sessions[sess.ID()] = sess.StateDescription()
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleListSessions implements GET /api/sessions.
//
// The list is device-scoped: it returns only the alive sessions created with
// the caller's X-Gotty-Client id. There is deliberately no all-sessions list
// (ADR 0001); a request without the header is rejected rather than falling
// back to one (ADR 0003).
func (server *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	clientID := strings.TrimSpace(r.Header.Get(clientIDHeader))
	if clientID == "" {
		writeError(w, http.StatusBadRequest, "missing "+clientIDHeader+" header: the session list is device-scoped")
		return
	}
	if !utils.IsValidSessionID(clientID) {
		writeError(w, http.StatusBadRequest, "invalid client id: must be 16 base36 characters")
		return
	}

	sessions := server.manager.ListByClient(clientID)
	resp := listSessionsResponse{Sessions: make([]session.StateDescription, 0, len(sessions))}
	for _, sess := range sessions {
		resp.Sessions = append(resp.Sessions, sess.StateDescription())
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleUpdateTitle implements PUT /api/sessions/{id}/title
// (persisted on the server; works for alive and historical sessions).
func (server *Server) handleUpdateTitle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title string `json:"title"`
	}
	if err := decodeJSON(w, r, &req, maxSmallBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}

	if err := server.manager.UpdateTitle(r.PathValue("id"), req.Title); err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"title": req.Title})
}

// handleUpdateLocked implements PUT /api/sessions/{id}/lock. A locked
// session is exempt from idle-timeout eviction until unlocked; manual
// destroy and process exit are unaffected.
func (server *Server) handleUpdateLocked(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Locked *bool `json:"locked"`
	}
	if err := decodeJSON(w, r, &req, maxSmallBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Locked == nil {
		writeError(w, http.StatusBadRequest, "locked is required")
		return
	}

	id := r.PathValue("id")
	if err := server.manager.UpdateLocked(id, *req.Locked); err != nil {
		if errors.Is(err, session.ErrNotFound) {
			writeError(w, http.StatusNotFound, "session not found")
			return
		}
		log.Printf("Failed to update session lock %s: %s", id, err)
		writeError(w, http.StatusInternalServerError, "failed to update session lock")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"locked": *req.Locked})
}

// handleGetSession implements GET /api/sessions/{id}.
func (server *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	sess, err := server.manager.Get(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, sess.StateDescription())
}

// handleDeleteSession implements DELETE /api/sessions/{id}.
func (server *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := server.manager.Destroy(id); err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	log.Printf("Session destroyed: %s", id)
	w.WriteHeader(http.StatusNoContent)
}

// handleResizeSession implements POST /api/sessions/{id}/resize.
func (server *Server) handleResizeSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	if err := decodeJSON(w, r, &req, maxSmallBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}
	if err := terminal.ValidateSize(req.Width, req.Height); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	sess, err := server.manager.Get(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err := sess.Resize(req.Width, req.Height); err != nil {
		writeError(w, http.StatusConflict, "session is not resizable")
		return
	}
	writeJSON(w, http.StatusOK, sess.StateDescription())
}

// handleSignalSession implements POST /api/sessions/{id}/signal.
func (server *Server) handleSignalSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Signal string `json:"signal"`
	}
	if err := decodeJSON(w, r, &req, maxSmallBodyBytes); err != nil {
		writeDecodeError(w, err)
		return
	}

	sig, ok := signalByName(req.Signal)
	if !ok {
		writeError(w, http.StatusBadRequest, "unknown signal: "+req.Signal)
		return
	}

	sess, err := server.manager.Get(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err := sess.Signal(sig); err != nil {
		writeError(w, http.StatusConflict, "failed to send signal")
		return
	}
	writeJSON(w, http.StatusOK, sess.StateDescription())
}

func writeJSON(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
