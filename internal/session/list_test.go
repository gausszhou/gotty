package session

import (
	"testing"

	"github.com/gausszhou/gotty/internal/terminal"
)

const (
	testDevA = "aaaaaaaaaaaaaaaa"
	testDevB = "bbbbbbbbbbbbbbbb"
)

func TestListByClientScopesToDevice(t *testing.T) {
	m := NewManager(WithTerminalFactory(perCallFactory()))

	a, _, err := m.CreateWithID("a1a1a1a1a1a1a1a1", testDevA, "mock", []string{"-a"})
	if err != nil {
		t.Fatalf("create a: %s", err)
	}
	b, _, err := m.CreateWithID("b2b2b2b2b2b2b2b2", testDevB, "mock", nil)
	if err != nil {
		t.Fatalf("create b: %s", err)
	}
	web, err := m.Create("mock", nil) // no owner: web UI / curl
	if err != nil {
		t.Fatalf("create web: %s", err)
	}

	if got := m.ListByClient(testDevA); len(got) != 1 || got[0] != a {
		t.Fatalf("device A list = %v, want only a", got)
	}
	if got := m.ListByClient(testDevB); len(got) != 1 || got[0] != b {
		t.Fatalf("device B list = %v, want only b", got)
	}
	if got := m.ListByClient(""); len(got) != 0 {
		t.Fatalf("empty client id must match nothing, got %v", got)
	}
	if got := m.ListByClient("cccccccccccccccc"); len(got) != 0 {
		t.Fatalf("unknown device must see nothing, got %v", got)
	}
	_ = web // unowned sessions must never appear in any device list

	// The owner is persisted with the session record (survives restarts).
	if meta, ok := m.store.Get(a.ID()); !ok || meta.ClientID != testDevA {
		t.Fatalf("record client id = %q (ok=%v), want %q", meta.ClientID, ok, testDevA)
	}
	if meta, ok := m.store.Get(web.ID()); !ok || meta.ClientID != "" {
		t.Fatalf("unowned record must have an empty client id, got %q", meta.ClientID)
	}

	// A device sees the same session after a destroy + resurrect, and the
	// resurrecting caller cannot take ownership (ADR 0003).
	if err := m.Destroy(a.ID()); err != nil {
		t.Fatalf("destroy a: %s", err)
	}
	if got := m.ListByClient(testDevA); len(got) != 0 {
		t.Fatalf("destroyed session must not be listed, got %v", got)
	}
	again, _, err := m.CreateWithID(a.ID(), testDevB, "", nil)
	if err != nil {
		t.Fatalf("resurrect a: %s", err)
	}
	if again.ClientID() != testDevA {
		t.Fatalf("resurrected client id = %q, want %q (record wins)", again.ClientID(), testDevA)
	}
	if got := m.ListByClient(testDevA); len(got) != 1 || got[0] != again {
		t.Fatalf("device A must still own the resurrected session, got %v", got)
	}
	if got := m.ListByClient(testDevB); len(got) != 1 || got[0] != b {
		t.Fatalf("device B must not gain the resurrected session, got %v", got)
	}
}

func TestListByClientSkipsExited(t *testing.T) {
	var last *stubTerminal
	factory := func(command string, args []string, opts ...terminal.Option) (Terminal, error) {
		last = newStubTerminal(command)
		return last, nil
	}
	m := NewManager(WithTerminalFactory(factory))

	sess, _, err := m.CreateWithID("c3c3c3c3c3c3c3c3", testDevA, "mock", nil)
	if err != nil {
		t.Fatalf("create: %s", err)
	}
	if got := m.ListByClient(testDevA); len(got) != 1 {
		t.Fatalf("alive session must be listed, got %v", got)
	}

	// Exited but not yet swept: still in the registry, must not be listed.
	last.Close()
	if !sess.Exited() {
		t.Skip("stub terminal did not report exit")
	}
	if got := m.ListByClient(testDevA); len(got) != 0 {
		t.Fatalf("exited session must not be listed, got %v", got)
	}
}
