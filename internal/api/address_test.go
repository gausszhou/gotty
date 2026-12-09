package api

import (
	"net"
	"testing"
)

func TestResolveListenAddress(t *testing.T) {
	cases := map[string]string{
		"localhost":        "127.0.0.1",
		"LOCALHOST":        "127.0.0.1",
		" LocalHost ":      "127.0.0.1",
		"all":              "0.0.0.0",
		" ALL ":            "0.0.0.0",
		"127.0.0.1":        "127.0.0.1",
		"192.168.4.198":    "192.168.4.198",
		"example.internal": "example.internal",
		"":                 "",
	}
	for in, want := range cases {
		got, err := resolveListenAddress(in)
		if err != nil {
			t.Errorf("resolveListenAddress(%q): %s", in, err)
			continue
		}
		if got != want {
			t.Errorf("resolveListenAddress(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveLANAddress(t *testing.T) {
	got, err := resolveListenAddress("lan")
	if err != nil {
		t.Skipf("no LAN address in this environment: %s", err)
	}
	ip := net.ParseIP(got)
	if ip == nil {
		t.Fatalf("lan resolved to non-IP %q", got)
	}
	if ip.IsLoopback() {
		t.Fatalf("lan resolved to loopback %q", got)
	}
	if ip.To4() == nil {
		t.Fatalf("lan resolved to non-IPv4 %q", got)
	}
}
