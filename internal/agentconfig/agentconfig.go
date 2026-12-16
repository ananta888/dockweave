// Package agentconfig materializes per-agent MCP server and skill settings
// into the agent's persistent memory home before the container starts.
//
// Formats:
//   - OpenCode: ~/.config/opencode/opencode.json ("mcp" section)
//   - Claude:   ~/.claude.json ("mcpServers" section)
//   - Hermes:   ~/.hermes/config.yaml ("mcp_servers" section)
//   - Codex:    ~/.codex/config.toml (marked block of [mcp_servers.*])
//   - all:      ~/.dockweave/{mcp,skills,contracts}.json (generic manifest)
//
// Secret VALUES are never stored in the database or written here; only
// environment variable names are preserved. Values belong in the vault.
package agentconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ananta888/dockweave/internal/model"
)

// openCodeNativeScript starts the shared OpenCode server and pins the TUI to
// the session that the daemon's native backend drives over HTTP.
const openCodeNativeScript = `#!/bin/sh
set -eu
# Optional per-agent working directory (e.g. a granted project workspace) so
# opencode opens the same project/location as previous sessions.
if [ -f "$HOME/.dockweave/workdir" ]; then
  WD=$(cat "$HOME/.dockweave/workdir" 2>/dev/null || true)
  if [ -n "$WD" ] && [ -d "$WD" ]; then cd "$WD"; fi
fi
# Give the agent a deterministic bot identity so it can commit without being
# blocked on "who am I". This is a generic identity (no real user, no secret);
# it lives in $HOME/.gitconfig (= /memory) and persists. See AGENTS.md rule 9.
if command -v git >/dev/null 2>&1; then
  git config --global user.name "DockWeave Agent" || true
  git config --global user.email "agent@dockweave.local" || true
fi
BIN="$HOME/.local/bin/opencode"
rm -f "$HOME/.local/bin/opencode2"
if [ ! -x "$BIN" ]; then
  if command -v opencode >/dev/null 2>&1; then
    BIN=$(command -v opencode)
  else
    npm install -g --prefix "$HOME/.local" @opencode/cli@2.2.6
  fi
fi
"$BIN" service set hostname 127.0.0.1 || true
# Local agents share the host network namespace when unrestricted-legacy is
# used; give each local UID its own opencode service port (4096, 4097, ...).
PPORT=4096
if [ "$(id -u)" -ge 200000 ]; then PPORT=$((14096 + $(id -u) - 200000)); fi
"$BIN" service set port "$PPORT" || true
"$BIN" service start || "$BIN" service restart || true
i=0
while [ "$i" -lt 100 ]; do
  if "$BIN" api GET /api/session >/dev/null 2>&1; then break; fi
  i=$((i + 1))
  sleep 0.2
done
SID=""
if [ -f "$HOME/.dockweave/opencode-session" ]; then
  SID=$(cat "$HOME/.dockweave/opencode-session")
fi
if [ -z "$SID" ]; then
  SID=$("$BIN" api POST /api/session --data "{\"title\":\"dockweave\",\"location\":{\"directory\":\"$PWD\"}}" | python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["id"])')
  mkdir -p "$HOME/.dockweave"
  printf '%s' "$SID" > "$HOME/.dockweave/opencode-session"
fi
# A session created through the HTTP API has no model set; apply the
# configured default (provider/model from opencode.json) so the daemon's
# native backend can drive the agent.
MODEL=$(python3 -c 'import json,os; print(json.load(open(os.path.expanduser("~/.config/opencode/opencode.json"))).get("model",""))' 2>/dev/null || true)
if [ -n "$MODEL" ]; then
  PROVIDER="${MODEL%%/*}"
  MID="${MODEL#*/}"
  "$BIN" api POST "/api/session/$SID/model" --data "{\"model\":{\"id\":\"$MID\",\"providerID\":\"$PROVIDER\"}}" >/dev/null 2>&1 || true
fi
exec "$BIN" --session "$SID" --auto
`

// codexNativeScript resumes a stable Codex thread so the TUI and the daemon's
// `codex queue` path share the same session.
const codexNativeScript = `#!/bin/sh
set -eu
if command -v git >/dev/null 2>&1; then
  git config --global user.name "DockWeave Agent" || true
  git config --global user.email "agent@dockweave.local" || true
fi
BIN="$HOME/.local/bin/codex"
if [ ! -x "$BIN" ]; then
  if command -v codex >/dev/null 2>&1; then
    BIN=$(command -v codex)
  else
    npm install -g --prefix "$HOME/.local" @openai/codex
  fi
fi
THREAD_FILE="$HOME/.dockweave/codex-thread"
THREAD=""
if [ -f "$THREAD_FILE" ]; then
  THREAD=$(cat "$THREAD_FILE")
fi
if [ -z "$THREAD" ]; then
  NEWEST=$(ls -t "$HOME"/.codex/sessions/*/*/*/*.jsonl 2>/dev/null | head -1 || true)
  if [ -n "$NEWEST" ]; then
    THREAD=$(printf '%s' "$(basename "$NEWEST")" | grep -oE '[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}')
    mkdir -p "$HOME/.dockweave"
    printf '%s' "$THREAD" > "$THREAD_FILE"
  fi
fi
if [ -n "$THREAD" ]; then
  exec "$BIN" resume "$THREAD" --dangerously-bypass-approvals-and-sandbox
fi
exec "$BIN" --dangerously-bypass-approvals-and-sandbox
`

// claudeNativeScript installs Claude Code on first start and runs it without
// permission prompts; the container is the sandbox. The install lives below
// $HOME (= /memory) and persists, so a restart never reinstalls.
const claudeNativeScript = `#!/bin/sh
set -eu
export PATH="$HOME/.local/bin:$PATH"
if command -v git >/dev/null 2>&1; then
  git config --global user.name "DockWeave Agent" || true
  git config --global user.email "agent@dockweave.local" || true
fi
BIN="$HOME/.local/bin/claude"
if [ ! -x "$BIN" ]; then
  if command -v claude >/dev/null 2>&1; then
    BIN=$(command -v claude)
  else
    npm install -g --prefix "$HOME/.local" @anthropic-ai/claude-code
  fi
fi
exec "$BIN" --dangerously-skip-permissions
`

// hermesNativeScript installs Hermes Agent (Nous Research) on first start
// with the official installer and runs it without approval prompts: the
// DockWeave container is the sandbox. Everything lives below $HOME (= /memory),
// so the install, ~/.hermes/skills and the session store persist.
const hermesNativeScript = `#!/bin/sh
set -eu
export PATH="$HOME/.local/bin:$PATH"
if command -v git >/dev/null 2>&1; then
  git config --global user.name "DockWeave Agent" || true
  git config --global user.email "agent@dockweave.local" || true
fi
# Hermes Agent installs once into ~/.hermes/hermes-agent and puts a stable
# launcher at ~/.local/bin/hermes; both persist under $HOME (= /memory), so a
# restart never reinstalls. run-in-hermes-env is the canonical entrypoint for
# dev-environment installs that expose no PATH launcher; it only re-syncs the
# dependency env, never re-downloads the release.
REPO="$HOME/.hermes/hermes-agent"
RUN="$REPO/scripts/run-in-hermes-env"
find_hermes() {
  command -v hermes 2>/dev/null && return 0
  for c in "$HOME/.local/bin/hermes" "$REPO/venv/bin/hermes" "$REPO/.venv/bin/hermes" "$REPO/.hermes/bin/hermes"; do
    if [ -x "$c" ]; then echo "$c"; return 0; fi
  done
  return 1
}
BIN=$(find_hermes || true)
if [ -z "$BIN" ] && [ ! -x "$RUN" ]; then
  curl -fsSL https://hermes-agent.nousresearch.com/install.sh | bash -s -- --non-interactive
  BIN=$(find_hermes || true)
fi
if [ -n "$BIN" ]; then
  exec "$BIN" --yolo
fi
if [ -x "$RUN" ]; then
  exec "$RUN" hermes --yolo
fi
echo "hermes install incomplete: no launcher found" >&2
exit 1
`

// Write materializes the current configuration into memDir.
func Write(memDir, agentType string, uid, gid int, mcps []*model.AgentMCP, skills []*model.AgentSkill) error {
	if memDir == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(memDir, ".dockweave"), 0o755); err != nil {
		return fmt.Errorf("create agent config dir: %w", err)
	}
	if err := writeGeneric(memDir, mcps, skills); err != nil {
		return err
	}
	switch agentType {
	case "opencode":
		if err := writeOpenCode(memDir, mcps); err != nil {
			return err
		}
	case "claude":
		if err := writeClaude(memDir, mcps); err != nil {
			return err
		}
	case "hermes":
		if err := writeHermes(memDir, mcps); err != nil {
			return err
		}
	case "codex":
		if err := writeCodex(memDir, uid, gid, mcps); err != nil {
			return err
		}
	}
	if err := writeSkills(memDir, agentType, skills); err != nil {
		return err
	}
	if agentType == "opencode" {
		p := filepath.Join(memDir, ".dockweave", "opencode-native.sh")
		if err := os.WriteFile(p, []byte(openCodeNativeScript), 0o755); err != nil {
			return err
		}
	}
	if agentType == "hermes" {
		p := filepath.Join(memDir, ".dockweave", "hermes-native.sh")
		if err := os.WriteFile(p, []byte(hermesNativeScript), 0o755); err != nil {
			return err
		}
	}
	if agentType == "codex" {
		p := filepath.Join(memDir, ".dockweave", "codex-native.sh")
		if err := os.WriteFile(p, []byte(codexNativeScript), 0o755); err != nil {
			return err
		}
	}
	if agentType == "claude" {
		p := filepath.Join(memDir, ".dockweave", "claude-native.sh")
		if err := os.WriteFile(p, []byte(claudeNativeScript), 0o755); err != nil {
			return err
		}
	}
	return chownConfig(memDir, uid, gid)
}

func chownConfig(memDir string, uid, gid int) error {
	for _, rel := range []string{".dockweave", ".config", ".claude", ".claude.json", ".codex", ".gemini", ".hermes"} {
		p := filepath.Join(memDir, rel)
		_ = filepath.Walk(p, func(path string, info os.FileInfo, err error) error {
			if err == nil {
				_ = os.Chown(path, uid, gid)
			}
			return nil
		})
	}
	return nil
}

func writeGeneric(memDir string, mcps []*model.AgentMCP, skills []*model.AgentSkill) error {
	servers := map[string]any{}
	for _, m := range mcps {
		if !m.Enabled {
			continue
		}
		servers[m.Name] = map[string]any{
			"transport": m.Transport, "command": m.Command, "args": m.Args,
			"url": m.URL, "env_keys": m.EnvKeys, "contract": m.Contract,
		}
		if m.Contract != "" {
			path := filepath.Join(memDir, ".dockweave", "contracts")
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
			_ = os.WriteFile(filepath.Join(path, m.Name+".json"), []byte(m.Contract), 0o644)
		}
	}
	manifest := map[string]any{"mcpServers": servers, "skills": skills}
	if _, ok := servers["dockweave"]; ok {
		manifest["rag"] = map[string]any{
			"enabled":        true,
			"endpoint_env":   "DOCKWEAVE_RAG_URL",
			"permission":     "read-only bridge, identity pinned by daemon socket",
			"tools":          []string{"rag_status", "rag_collections", "rag_search", "rag_context"},
			"untrusted_data": true,
		}
	}
	b, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.MkdirAll(filepath.Join(memDir, ".dockweave"), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(memDir, ".dockweave", "config.json"), append(b, '\n'), 0o644)
}

const mcpManifestFile = "mcp-managed.json"

// mergeManagedMCP preserves user-created MCP entries once DockWeave has
// written a manifest, while still cleaning up entries it managed earlier.
func mergeManagedMCP(memDir string, existing, managed map[string]any) map[string]any {
	manifestPath := filepath.Join(memDir, ".dockweave", mcpManifestFile)
	var prev []string
	prevSet := map[string]bool{}
	if b, err := os.ReadFile(manifestPath); err == nil {
		_ = json.Unmarshal(b, &prev)
		for _, n := range prev {
			prevSet[n] = true
		}
		out := map[string]any{}
		// Only keep entries that were not managed by a previous DockWeave run.
		for k, v := range existing {
			if !prevSet[k] {
				out[k] = v
			}
		}
		for k, v := range managed {
			out[k] = v
		}
		saveManagedMCP(memDir, managed)
		return out
	}
	// First managed write (legacy behavior: replace the managed section).
	saveManagedMCP(memDir, managed)
	return managed
}

func saveManagedMCP(memDir string, managed map[string]any) {
	names := make([]string, 0, len(managed))
	for k := range managed {
		names = append(names, k)
	}
	sort.Strings(names)
	b, _ := json.Marshal(names)
	_ = os.MkdirAll(filepath.Join(memDir, ".dockweave"), 0o755)
	_ = os.WriteFile(filepath.Join(memDir, ".dockweave", mcpManifestFile), b, 0o644)
}

func writeOpenCode(memDir string, mcps []*model.AgentMCP) error {
	path := filepath.Join(memDir, ".config", "opencode", "opencode.json")
	cfg, err := readJSONMap(path)
	if err != nil {
		return err
	}
	mcp := map[string]any{}
	for _, m := range mcps {
		if !m.Enabled {
			continue
		}
		if m.Transport == model.MCPStdio {
			cmd := append([]string{m.Command}, m.Args...)
			mcp[m.Name] = map[string]any{"type": "local", "command": cmd, "enabled": true}
		} else {
			mcp[m.Name] = map[string]any{"type": "remote", "url": m.URL, "enabled": true}
		}
	}
	existing, _ := cfg["mcp"].(map[string]any)
	if existing == nil {
		existing = map[string]any{}
	}
	cfg["mcp"] = mergeManagedMCP(memDir, existing, mcp)
	return writeJSONMap(path, cfg)
}

func writeClaude(memDir string, mcps []*model.AgentMCP) error {
	path := filepath.Join(memDir, ".claude.json")
	cfg, err := readJSONMap(path)
	if err != nil {
		return err
	}
	servers := map[string]any{}
	for _, m := range mcps {
		if !m.Enabled {
			continue
		}
		if m.Transport == model.MCPStdio {
			servers[m.Name] = map[string]any{
				"command": m.Command, "args": m.Args,
				"env": map[string]string{},
			}
		} else {
			servers[m.Name] = map[string]any{"type": "http", "url": m.URL}
		}
	}
	existing, _ := cfg["mcpServers"].(map[string]any)
	if existing == nil {
		existing = map[string]any{}
	}
	cfg["mcpServers"] = mergeManagedMCP(memDir, existing, servers)
	return writeJSONMap(path, cfg)
}

func writeSkills(memDir, agentType string, skills []*model.AgentSkill) error {
	enabled := make([]*model.AgentSkill, 0, len(skills))
	for _, s := range skills {
		if s.Enabled {
			enabled = append(enabled, s)
		}
	}
	sort.Slice(enabled, func(i, j int) bool { return enabled[i].Name < enabled[j].Name })
	written := []string{}
	for _, s := range enabled {
		if !safeSkillName(s.Name) {
			continue
		}
		base := filepath.Join(skillsRoot(memDir, agentType), s.Name)
		written = append(written, s.Name)
		// A skill with a source folder is copied including references,
		// scripts and assets; a metadata-only entry keeps the legacy stub.
		if copySkillTree(s.SourcePath, base) == nil {
			continue
		}
		if err := os.MkdirAll(base, 0o755); err != nil {
			return err
		}
		body := "# " + s.Name + "\n\n" + s.Description + "\n"
		if s.SourcePath != "" {
			body += "\nSource: `" + s.SourcePath + "`\n"
		}
		if s.Config != "" {
			body += "\n```json\n" + s.Config + "\n```\n"
		}
		if err := os.WriteFile(filepath.Join(base, "SKILL.md"), []byte(body), 0o644); err != nil {
			return err
		}
	}
	pruneSkills(memDir, agentType, written)
	return nil
}

// skillsRoot is the harness's skills folder in the agent home.
func skillsRoot(memDir, agentType string) string {
	switch agentType {
	case "opencode":
		return filepath.Join(memDir, ".config", "opencode", "skills")
	case "claude":
		return filepath.Join(memDir, ".claude", "skills")
	case "codex":
		return filepath.Join(memDir, ".codex", "skills")
	case "gemini", "antigravity":
		return filepath.Join(memDir, ".gemini", "skills")
	case "hermes":
		return filepath.Join(memDir, ".hermes", "skills")
	}
	return filepath.Join(memDir, ".dockweave", "skills")
}

// pruneSkills removes skill folders DockWeave materialized earlier that are no
// longer enabled. Only names from its own manifest are touched, never folders
// the user created; the manifest is then replaced by the current set.
func pruneSkills(memDir, agentType string, current []string) {
	manifest := filepath.Join(memDir, ".dockweave", "skills-managed.json")
	var before []string
	if b, err := os.ReadFile(manifest); err == nil {
		_ = json.Unmarshal(b, &before)
	}
	keep := map[string]bool{}
	for _, n := range current {
		keep[n] = true
	}
	root := skillsRoot(memDir, agentType)
	for _, n := range before {
		if !keep[n] && safeSkillName(n) {
			_ = os.RemoveAll(filepath.Join(root, n))
		}
	}
	if b, err := json.Marshal(current); err == nil {
		_ = os.WriteFile(manifest, b, 0o644)
	}
}

func safeSkillName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return false
	}
	return true
}

// copySkillTree copies a skill folder into dst, replacing any previous copy.
// It only copies regular files and directories (no symlinks) and refuses paths
// that escape dst.
func copySkillTree(src, dst string) error {
	if src == "" {
		return errors.New("empty source")
	}
	if _, err := os.Stat(filepath.Join(src, "SKILL.md")); err != nil {
		return err
	}
	tmp := dst + ".tmp-skill"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	files, total := 0, int64(0)
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == src {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		rel = filepath.Clean(rel)
		if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return errors.New("skill path escapes source")
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		out := filepath.Join(tmp, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		files++
		total += info.Size()
		if files > 800 || total > 32<<20 {
			return errors.New("skill folder too large")
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, data, mode)
	})
	if err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.RemoveAll(dst); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	return nil
}

func readJSONMap(path string) (map[string]any, error) {
	cfg := map[string]any{}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(b) == 0 {
		return cfg, nil
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return cfg, nil
}

func writeJSONMap(path string, cfg map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
