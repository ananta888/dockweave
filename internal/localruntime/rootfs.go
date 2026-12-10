package localruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// RootfsMarker is written by scripts/prepare-local-rootfs.sh and identifies
// the base rootfs.
type RootfsMarker struct {
	Image   string `json:"image"`
	Digest  string `json:"digest"`
	Created string `json:"created"`
}

// Rootfs is a prepared read-only base rootfs for local agents.
type Rootfs struct {
	Dir string
}

// Validate fails closed when the rootfs is missing or obviously incomplete.
func (r Rootfs) Validate() error {
	if r.Dir == "" || !filepath.IsAbs(r.Dir) || r.Dir == "/" {
		return fmt.Errorf("invalid rootfs path %q", r.Dir)
	}
	fi, err := os.Stat(r.Dir)
	if err != nil {
		return fmt.Errorf("rootfs %q: %w", r.Dir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("rootfs %q is not a directory", r.Dir)
	}
	for _, rel := range []string{"bin/sh", "usr/local/bin"} {
		p := filepath.Join(r.Dir, rel)
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("rootfs %q is incomplete: missing %s", r.Dir, rel)
		}
	}
	return nil
}

// Marker reads the rootfs marker. A missing marker is reported as an error
// (the rootfs was not prepared by the supported path).
func (r Rootfs) Marker() (RootfsMarker, error) {
	var m RootfsMarker
	b, err := os.ReadFile(filepath.Join(r.Dir, ".dockweave-rootfs.json"))
	if err != nil {
		return m, fmt.Errorf("read rootfs marker: %w", err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("parse rootfs marker: %w", err)
	}
	if m.Image == "" {
		return m, errors.New("rootfs marker has no image")
	}
	return m, nil
}
