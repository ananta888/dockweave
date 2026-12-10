package localruntime

import (
	"fmt"
	"os"
	"path/filepath"
)

// Layout is the per-agent directory tree for the local backend.
type Layout struct {
	Root      string
	Agent     string
	Memory    string
	Workspace string
	Notes     string
	Run       string
	Tmp       string
}

// NewLayout returns the paths for one agent below root.
func NewLayout(root, agentID string) Layout {
	base := filepath.Join(root, agentID)
	return Layout{
		Root:      base,
		Agent:     filepath.Join(base, "agent"),
		Memory:    filepath.Join(base, "memory"),
		Workspace: filepath.Join(base, "workspace"),
		Notes:     filepath.Join(base, "notes"),
		Run:       filepath.Join(base, "run"),
		Tmp:       filepath.Join(base, "tmp"),
	}
}

// Dirs returns the directories in creation order.
func (l Layout) Dirs() []string {
	return []string{l.Root, l.Agent, l.Memory, l.Workspace, l.Notes, l.Run, l.Tmp}
}

// Ensure creates the tree with 0700 and, when uid/gid are non-zero, hands it
// to the agent identity. The root itself must stay traversable by the daemon.
func (l Layout) Ensure(uid, gid int) error {
	for _, d := range l.Dirs() {
		mode := os.FileMode(0o700)
		if d == l.Root {
			mode = 0o711
		}
		if err := os.MkdirAll(d, mode); err != nil {
			return fmt.Errorf("create local dir %q: %w", d, err)
		}
		if err := os.Chmod(d, mode); err != nil {
			return fmt.Errorf("chmod local dir %q: %w", d, err)
		}
		if uid > 0 || gid > 0 {
			if err := os.Chown(d, uid, gid); err != nil {
				return fmt.Errorf("chown local dir %q to %d:%d: %w", d, uid, gid, err)
			}
		}
	}
	// Validate the tree through openat2 (no symlink escape out of the root).
	for _, rel := range []string{"agent", "memory", "workspace", "notes", "run", "tmp"} {
		if !ExistsBeneath(l.Root, rel) {
			return fmt.Errorf("local layout %q is missing %s", l.Root, rel)
		}
	}
	return nil
}

// Remove deletes the agent tree. Callers must ensure the agent is stopped.
func (l Layout) Remove() error {
	if l.Root == "" || l.Root == "/" {
		return fmt.Errorf("refusing to remove unsafe local root %q", l.Root)
	}
	return os.RemoveAll(l.Root)
}

// LogPath is where the supervisor writes harness output.
func (l Layout) LogPath() string { return filepath.Join(l.Run, "output.log") }
