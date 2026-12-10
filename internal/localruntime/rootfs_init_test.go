package localruntime

import "testing"

func TestSetupRootfsEmptyAndFailClosed(t *testing.T) {
	if prefix, err := setupRootfs(InitSpec{}); err != nil || prefix != "" {
		t.Fatalf("empty rootfs = %q, %v", prefix, err)
	}
	if _, err := setupRootfs(InitSpec{Rootfs: "/nonexistent/dockweave-rootfs"}); err == nil {
		t.Fatal("missing rootfs accepted")
	}
	if _, err := setupRootfs(InitSpec{Rootfs: "/tmp", Rootless: true}); err == nil {
		t.Fatal("rootfs accepted in rootless mode")
	}
}

func TestSetupMountsRootlessRejectsBinds(t *testing.T) {
	err := setupMounts([]BindMount{{Source: "/tmp", Target: "/workspace"}}, true, "")
	if err == nil {
		t.Fatal("rootless bind mounts accepted")
	}
}
