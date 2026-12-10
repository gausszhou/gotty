// Package forward implements the deployment-level TCP port mappings that
// expose same-host services through gotty's listen address (docs/feat/0009).
//
// It is deliberately protocol-agnostic: bytes are copied in both directions
// and every application-level semantic — SSH authentication, host keys,
// sessions — belongs to the mapped service (usually sshd). The dial target is
// fixed by deployment config (the server's listen address, not a
// client-supplied host), so the mapping cannot be turned into a
// general-purpose TCP proxy.
package forward

import (
	"errors"
	"fmt"
	"strings"
)

// LoopbackHost is where a wildcard listen address forwards to: dialing
// 0.0.0.0/:: is not meaningful or portable, so wildcards (and an empty
// address) fall back to IPv4 loopback.
const LoopbackHost = "127.0.0.1"

// ResolveTargetHost maps the listen address to the address a mapping dials.
// A concrete address is used verbatim: listen and target share the same host
// (docs/feat/0009), so a service bound only to that interface is still
// reachable. Wildcards fall back to LoopbackHost.
func ResolveTargetHost(listenHost string) string {
	switch strings.TrimSpace(listenHost) {
	case "", "0.0.0.0", "::", "[::]":
		return LoopbackHost
	}
	return listenHost
}

const (
	minPort = 1
	maxPort = 65535
)

// Spec is one requested mapping: listen on Spec.ListenPort of the server's
// --address and forward to the target host (same address, see
// ResolveTargetHost) on Spec.TargetPort.
//
// Name is a human label for the settings table only. It is optional and
// carries no routing semantics: renaming a mapping must not rebind its
// listener (see Manager.Replace), which is why the manager compares the two
// ports instead of the whole struct.
type Spec struct {
	Name       string `json:"name,omitempty"`
	ListenPort int    `json:"listen_port"`
	TargetPort int    `json:"target_port"`
}

// ErrNoMapping reports a request for a mapping that is not in the list (a
// "test" press on a row that was removed by another client, for instance).
var ErrNoMapping = errors.New("no such mapping")

// MaxNameRunes bounds the label so the table stays readable and the persisted
// file cannot grow without limit.
const MaxNameRunes = 64

// validateName rejects labels that would break logging or the table layout.
// Empty is fine: an unnamed mapping is rendered from its ports.
func validateName(name string) error {
	trimmed := strings.TrimSpace(name)
	if len([]rune(trimmed)) > MaxNameRunes {
		return fmt.Errorf("name is longer than %d characters", MaxNameRunes)
	}
	if strings.ContainsAny(trimmed, "\r\n\t") {
		return fmt.Errorf("name must not contain line breaks or tabs")
	}
	return nil
}

// Status is a Spec plus its runtime state. Active/Error/Connections are
// derived and never persisted.
type Status struct {
	Spec
	Active      bool   `json:"active"`
	Error       string `json:"error,omitempty"`
	Connections int    `json:"connections"`
}

// Validate checks a complete, ordered mapping list.
//
// webPort > 0 rejects a mapping that would shadow the HTTP listener. A zero
// webPort means --port 0 (a random port is chosen at bind time), so that
// conflict is left to the listener bind, which reports it per row.
func Validate(specs []Spec, webPort int) error {
	seen := make(map[int]struct{}, len(specs))
	for i, spec := range specs {
		if err := validateName(spec.Name); err != nil {
			return fmt.Errorf("forwards[%d]: %w", i, err)
		}
		if spec.ListenPort < minPort || spec.ListenPort > maxPort {
			return fmt.Errorf("forwards[%d]: listen_port %d out of range (1-65535)", i, spec.ListenPort)
		}
		if spec.TargetPort < minPort || spec.TargetPort > maxPort {
			return fmt.Errorf("forwards[%d]: target_port %d out of range (1-65535)", i, spec.TargetPort)
		}
		if webPort > 0 && spec.ListenPort == webPort {
			return fmt.Errorf("forwards[%d]: listen_port %d is the web server port", i, spec.ListenPort)
		}
		if _, dup := seen[spec.ListenPort]; dup {
			return fmt.Errorf("forwards[%d]: duplicate listen_port %d", i, spec.ListenPort)
		}
		seen[spec.ListenPort] = struct{}{}
	}
	return nil
}
