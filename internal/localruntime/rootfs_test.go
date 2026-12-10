package localruntime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRootfsValidateAndMarker(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"bin", "usr/local/bin"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "bin/sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".dockweave-rootfs.json"),
		[]byte(`{"image":"dockweave/agent-runtime:local","digest":"sha256:x","created":"now"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := Rootfs{Dir: dir}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	m, err := r.Marker()
	if err != nil || m.Image != "dockweave/agent-runtime:local" {
		t.Fatalf("marker = %+v, %v", m, err)
	}
	if err := (Rootfs{Dir: "/"}).Validate(); err == nil {
		t.Fatal("root accepted")
	}
	if err := (Rootfs{Dir: filepath.Join(dir, "missing")}).Validate(); err == nil {
		t.Fatal("missing rootfs accepted")
	}
}
