// Package forward implements the deployment-level TCP port mappings that
// expose loopback services through gotty's listen address (docs/feat/0009).
//
// It is deliberately protocol-agnostic: bytes are copied in both directions
// and every application-level semantic — SSH authentication, host keys,
// sessions — belongs to the mapped service (usually sshd). The only
// hostnames ever dialed are loopback ones, so the mapping cannot be turned
// into a general-purpose TCP proxy.
package forward

import "fmt"

// LocalHost is the fixed target address of every mapping: the feature only
// exposes services running on the same machine (docs/feat/0009 §3).
const LocalHost = "127.0.0.1"

const (
	minPort = 1
	maxPort = 65535
)

// Spec is one requested mapping: listen on Spec.ListenPort of the server's
// --address and forward to LocalHost:Spec.TargetPort.
type Spec struct {
	ListenPort int `json:"listen_port"`
	TargetPort int `json:"target_port"`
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
