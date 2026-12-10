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

func TestLandlockSymlinkEscapeDenied(t *testing.T) {
	if landlockABI() == 0 {
		t.Skip("landlock unavailable")
	}
	allowed := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(allowed, "esc")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=TestLandlockSymlinkHelper")
	cmd.Env = append(os.Environ(), "DW_SYMLINK_HELPER=1", "DW_ALLOWED="+allowed)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("symlink helper failed: %v\n%s", err, out)
	}
}

func TestLandlockSymlinkHelper(t *testing.T) {
	if os.Getenv("DW_SYMLINK_HELPER") != "1" {
		return
	}
	allowed := os.Getenv("DW_ALLOWED")
	if err := SetNoNewPrivs(); err != nil {
		t.Fatal(err)
	}
	if err := ApplyLandlock([]string{allowed}, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(allowed, "esc", "pwn"), []byte("x"), 0o600); err == nil {
		t.Fatal("write through symlink escape succeeded")
	}
	os.Exit(0)
}

func TestCheckMountTarget(t *testing.T) {
	for _, bad := range []string{"/", "relative", "/a/../b", "/workspace/../../etc"} {
		if err := checkMountTarget(bad); err == nil {
			t.Errorf("unsafe target %q accepted", bad)
		}
	}
	for _, ok := range []string{"/agent", "/workspace", "/members/a/memory"} {
		if err := checkMountTarget(ok); err != nil {
			t.Errorf("safe target %q rejected: %v", ok, err)
		}
	}
}
