package monitor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestConflictDetectorSeesLocalAgentRoots(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a", "workspace")
	b := filepath.Join(root, "b", "workspace")
	for _, d := range []string{a, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	shared := filepath.Join(a, "shared.txt")
	if err := os.WriteFile(shared, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(shared, filepath.Join(b, "shared.txt")); err != nil {
		t.Skipf("hardlink unsupported: %v", err)
	}
	// Hold a writable fd to the same inode via both agent roots.
	fa, err := os.OpenFile(shared, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer fa.Close()
	fb, err := os.OpenFile(filepath.Join(b, "shared.txt"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()

	d := &ConflictDetector{Roots: func() map[string]string {
		return map[string]string{"agent-a": a, "agent-b": b}
	}}
	conf, err := d.Conflicts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(conf) != 1 || len(conf[0].AgentIDs) != 2 || len(conf[0].Writers) == 0 {
		t.Fatalf("conflicts = %+v", conf)
	}
}
