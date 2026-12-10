package localruntime

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRunInitLandlockRootless(t *testing.T) {
	if landlockABI() == 0 {
		t.Skip("landlock unavailable")
	}
	allowed := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	cmd := exec.Command(os.Args[0], "-test.run=TestRunInitHelper")
	cmd.Env = append(os.Environ(),
		"DW_INIT_HELPER=1",
		"DW_ALLOWED="+allowed,
		"DW_OUTSIDE="+outside,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run init helper failed: %v\n%s", err, out)
	}
}

func TestRunInitHelper(t *testing.T) {
	if os.Getenv("DW_INIT_HELPER") != "1" {
		return
	}
	allowed := os.Getenv("DW_ALLOWED")
	outside := os.Getenv("DW_OUTSIDE")
	spec := InitSpec{
		Dirs: []string{allowed},
		Command: []string{"/bin/sh", "-c",
			`echo ok > "$DW_ALLOWED/ok"; if echo bad > "$DW_OUTSIDE/no"; then exit 9; fi`},
		Env:      []string{"PATH=/usr/bin:/bin", "DW_ALLOWED=" + allowed, "DW_OUTSIDE=" + outside},
		Rootless: true,
		Network:  NetworkUnrestricted,
	}
	code, err := RunInit(spec)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(code)
}
