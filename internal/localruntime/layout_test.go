package localruntime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLayoutEnsureAndRemove(t *testing.T) {
	root := filepath.Join(t.TempDir(), "local")
	l := NewLayout(root, "ag_test")
	if err := l.Ensure(0, 0); err != nil {
		t.Fatal(err)
	}
	for _, d := range l.Dirs() {
		fi, err := os.Stat(d)
		if err != nil {
			t.Fatalf("missing %s: %v", d, err)
		}
		if d != l.Root && fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s mode = %o, want 700", d, fi.Mode().Perm())
		}
	}
	if err := l.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.Root); !os.IsNotExist(err) {
		t.Fatalf("layout not removed: %v", err)
	}
	if err := (Layout{Root: "/"}).Remove(); err == nil {
		t.Fatal("removing / was allowed")
	}
}
