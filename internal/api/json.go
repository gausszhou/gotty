package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// Per-route JSON body limits. Every route reads an attacker-controlled body
// without authentication, and the caps applied after decoding (env, term,
// title, scrollback) cannot limit the read itself, so each read is bounded
// before decoding.
const (
	// maxSmallBodyBytes covers the fixed-shape routes: resize, signal, wait,
	// mouse, status, capture and the title update.
	maxSmallBodyBytes = 64 << 10
	// maxCreateBodyBytes covers env (64 KiB) + args (64 KiB) + the rest.
	maxCreateBodyBytes = 256 << 10
	// maxKeysBodyBytes allows one large pasted block; it is written to the PTY
	// in a single call, so it stays bounded too.
	maxKeysBodyBytes = 4 << 20
)

// decodeJSON decodes at most limit bytes of the request body into v.
func decodeJSON(w http.ResponseWriter, r *http.Request, v interface{}, limit int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	return json.NewDecoder(r.Body).Decode(v)
}

// writeDecodeError maps a body-read/decode failure to 413 (over the limit) or
// 400 (malformed). The size limit is reported so an agent can correct itself.
func writeDecodeError(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeError(w, http.StatusRequestEntityTooLarge,
			fmt.Sprintf("request body too large (max %d bytes)", tooBig.Limit))
		return
	}
	writeError(w, http.StatusBadRequest, "invalid request body")
}
