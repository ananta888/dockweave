package localruntime

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLandlockDeniesWriteOutsideAllowed(t *testing.T) {
	if landlockABI() == 0 {
		t.Skip("landlock unavailable")
	}
	allowed := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	cmd := exec.Command(os.Args[0], "-test.run=TestLandlockHelper")
	cmd.Env = append(os.Environ(),
		"DW_LANDLOCK_HELPER=1",
		"DW_ALLOWED="+allowed,
		"DW_OUTSIDE="+outside,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("landlock helper failed: %v\n%s", err, out)
	}
}

// TestLandlockHelper runs confined in a child test process.
func TestLandlockHelper(t *testing.T) {
	if os.Getenv("DW_LANDLOCK_HELPER") != "1" {
		return
	}
	allowed := os.Getenv("DW_ALLOWED")
	outside := os.Getenv("DW_OUTSIDE")
	if err := SetNoNewPrivs(); err != nil {
		t.Fatalf("no_new_privs: %v", err)
	}
	if err := ApplyLandlock([]string{allowed}, 0); err != nil {
		t.Fatalf("apply landlock: %v", err)
	}
	if err := os.WriteFile(filepath.Join(allowed, "ok"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write inside allowed path failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(outside, "no"), []byte("x"), 0o600); err == nil {
		t.Fatal("write outside allowed path succeeded")
	}
	os.Exit(0)
}
