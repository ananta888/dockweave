package agentconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteInstructions(t *testing.T) {
	agentDir, mem := t.TempDir(), t.TempDir()
	dst := filepath.Join(mem, ".config", "opencode", "AGENTS.md")
	uid, gid := os.Getuid(), os.Getgid()

	// no source: nothing happens
	if err := WriteInstructions(agentDir, mem, "opencode", uid, gid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("unexpected instructions file")
	}
	if err := os.WriteFile(filepath.Join(agentDir, "AGENTS.md"), []byte("# Reviewer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteInstructions(agentDir, mem, "opencode", uid, gid); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if !strings.HasPrefix(string(got), instructionsMarker) || !strings.HasSuffix(string(got), "# Reviewer\n") {
		t.Fatalf("content: %q", got)
	}
	// source removed: the managed copy goes too
	_ = os.Remove(filepath.Join(agentDir, "AGENTS.md"))
	if err := WriteInstructions(agentDir, mem, "opencode", uid, gid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal("managed copy not removed")
	}
	// a user's own file is never touched
	if err := os.WriteFile(dst, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(agentDir, "AGENTS.md"), []byte("# Role\n"), 0o644)
	if err := WriteInstructions(agentDir, mem, "opencode", uid, gid); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "mine\n" {
		t.Fatalf("user file overwritten: %q", got)
	}
	// claude and codex targets
	if err := WriteInstructions(agentDir, mem, "claude", uid, gid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mem, ".claude", "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if err := WriteInstructions(agentDir, mem, "codex", uid, gid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mem, ".codex", "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
}
