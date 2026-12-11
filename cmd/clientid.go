package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gausszhou/gotty/internal/utils"
)

// The CLI device id scopes `gotty list` to the sessions this device created
// (ADR 0003). It lives beside the server state in ~/.gotty/client-id and is
// generated on first use. GOTTY_CLIENT_ID overrides it without touching disk
// (tests, containers with a read-only $HOME).
const (
	clientIDEnv  = "GOTTY_CLIENT_ID"
	clientIDFile = "~/.gotty/client-id"

	// clientIDHeader must match internal/api's header name. It carries the
	// device id on session creation and on the device-scoped list request.
	clientIDHeader = "X-Gotty-Client"
)

// ensureClientID returns this device's client id, creating and persisting it
// on first use. A corrupt file is an error rather than a silent rotation:
// rotating the id would orphan every session created under the old one.
func ensureClientID() (string, error) {
	if v := strings.TrimSpace(os.Getenv(clientIDEnv)); v != "" {
		if !utils.IsValidSessionID(v) {
			return "", fmt.Errorf("%s must be 16 base36 characters, got %q", clientIDEnv, v)
		}
		return v, nil
	}

	path := utils.Expand(clientIDFile)
	data, err := os.ReadFile(path)
	if err == nil {
		id := strings.TrimSpace(string(data))
		if utils.IsValidSessionID(id) {
			return id, nil
		}
		return "", fmt.Errorf("client id file %s is corrupt (want 16 base36 characters); "+
			"delete it to generate a new device id, or set %s", path, clientIDEnv)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read client id: %w", err)
	}

	id := utils.RandomString(16)
	if err := writeClientID(path, id); err != nil {
		return "", err
	}
	return id, nil
}

// writeClientID persists the id atomically (temp file + rename, 0600), so a
// crash mid-write never leaves a half-written device id behind.
func writeClientID(path, id string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create client id directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".client-id-*")
	if err != nil {
		return fmt.Errorf("create client id file: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("set client id permissions: %w", err)
	}
	if _, err := tmp.WriteString(id + "\n"); err != nil {
		tmp.Close()
		return fmt.Errorf("write client id: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write client id: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("save client id: %w", err)
	}
	return nil
}
