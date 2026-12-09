package localruntime

import (
	"path/filepath"
	"testing"
)

func TestIDAllocatorPersistentAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ids.json")
	a, err := OpenIDAllocator(path, 200000, 200001)
	if err != nil {
		t.Fatal(err)
	}
	one, err := a.Allocate("agent-a")
	if err != nil {
		t.Fatal(err)
	}
	again, err := a.Allocate("agent-a")
	if err != nil || again != one {
		t.Fatalf("idempotent allocate = %+v, %v", again, err)
	}
	two, err := a.Allocate("agent-b")
	if err != nil || two.UID == one.UID {
		t.Fatalf("collision: %+v %+v", one, two)
	}
	if _, err := a.Allocate("agent-c"); err == nil {
		t.Fatal("exhausted range accepted a third agent")
	}

	// Reload from disk: allocations survive.
	b, err := OpenIDAllocator(path, 200000, 200001)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := b.Lookup("agent-a"); !ok || got != one {
		t.Fatalf("lookup after reload = %+v, %v", got, ok)
	}
	if err := b.Release("agent-a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Lookup("agent-a"); ok {
		t.Fatal("released id still present")
	}
	three, err := b.Allocate("agent-c")
	if err != nil || three != one {
		t.Fatalf("released uid not reused: %+v, %v", three, err)
	}
}

func TestIDAllocatorRejectsBadRanges(t *testing.T) {
	if _, err := OpenIDAllocator(filepath.Join(t.TempDir(), "x"), 500, 600); err == nil {
		t.Fatal("range below 1000 accepted")
	}
	if _, err := OpenIDAllocator(filepath.Join(t.TempDir(), "x"), 200000, 199999); err == nil {
		t.Fatal("inverted range accepted")
	}
}
