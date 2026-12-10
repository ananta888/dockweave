package localruntime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenBeneathRejectsEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "ok.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "esc")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !ExistsBeneath(root, "ok.txt") {
		t.Fatal("regular file not opened")
	}
	for _, bad := range []string{"../ok.txt", "/etc/passwd", "esc/secret", "."} {
		if ExistsBeneath(root, bad) {
			t.Errorf("escape %q was opened", bad)
		}
	}
}
