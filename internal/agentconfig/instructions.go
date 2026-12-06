package agentconfig

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Role instructions: an AGENTS.md in the agent's /agent folder (operator
// provided, read-only in the container) is copied into the harness's global
// instruction file in /memory, so every session of the agent starts with its
// role. The copy carries a marker; a file the user wrote without it is never
// overwritten or removed.
const (
	InstructionsFile   = "AGENTS.md"
	MaxInstructions    = 64 << 10
	instructionsMarker = "<!-- dockweave: role instructions from /agent/AGENTS.md, edit there -->\n"
)

// instructionsTarget is the global instruction file of a harness in its home.
func instructionsTarget(memDir, agentType string) string {
	switch agentType {
	case "opencode":
		return filepath.Join(memDir, ".config", "opencode", "AGENTS.md")
	case "claude":
		return filepath.Join(memDir, ".claude", "CLAUDE.md")
	case "codex":
		return filepath.Join(memDir, ".codex", "AGENTS.md")
	case "gemini", "antigravity":
		return filepath.Join(memDir, ".gemini", "GEMINI.md")
	case "hermes":
		return filepath.Join(memDir, ".hermes", "AGENTS.md")
	}
	return ""
}

// WriteInstructions mirrors agentDir/AGENTS.md into the harness file.
func WriteInstructions(agentDir, memDir, agentType string, uid, gid int) error {
	dst := instructionsTarget(memDir, agentType)
	if dst == "" || agentDir == "" || memDir == "" {
		return nil
	}
	cur, err := os.ReadFile(dst)
	managed := err == nil && bytes.HasPrefix(cur, []byte(instructionsMarker))
	if err == nil && !managed {
		return nil // the user's own file wins
	}
	src, err := os.ReadFile(filepath.Join(agentDir, InstructionsFile))
	if errors.Is(err, os.ErrNotExist) {
		if managed {
			_ = os.Remove(dst)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("read role instructions: %w", err)
	}
	if len(src) > MaxInstructions {
		return fmt.Errorf("role instructions larger than %d bytes", MaxInstructions)
	}
	want := append([]byte(instructionsMarker), src...)
	if bytes.Equal(cur, want) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("create instructions dir: %w", err)
	}
	if err := os.WriteFile(dst, want, 0o644); err != nil {
		return fmt.Errorf("write role instructions: %w", err)
	}
	_ = os.Chown(filepath.Dir(dst), uid, gid)
	_ = os.Chown(dst, uid, gid)
	return nil
}
