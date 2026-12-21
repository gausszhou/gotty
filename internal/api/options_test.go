package api_test

import (
	"testing"

	"github.com/gausszhou/gotty/internal/api"
	"github.com/gausszhou/gotty/internal/config"
)

// The default listen address must stay on loopback: GoTTY has no
// authentication, so defaulting to every interface would expose every session
// (and process creation) to the local network. Binding 0.0.0.0 stays an
// explicit opt-in.
func TestDefaultAddressIsLoopback(t *testing.T) {
	opts := api.Options{}
	if err := config.ApplyDefaultValues(&opts); err != nil {
		t.Fatalf("ApplyDefaultValues: %v", err)
	}
	if opts.Address != "127.0.0.1" {
		t.Fatalf("default address = %q, want loopback 127.0.0.1", opts.Address)
	}
	if opts.Port != "9049" {
		t.Fatalf("default port = %q, want 9049", opts.Port)
	}
	if !opts.WSCompress {
		t.Fatal("WebSocket compression should default to enabled")
	}
}
