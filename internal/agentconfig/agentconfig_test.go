package agentconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ananta888/dockweave/internal/model"
)

func TestWriteOpenCodeAndClaude(t *testing.T) {
	dir := t.TempDir()
	mcps := []*model.AgentMCP{{Name: "fs", Transport: model.MCPStdio, Command: "npx", Args: []string{"-y", "pkg"}, Enabled: true}}
	skills := []*model.AgentSkill{{Name: "review", Description: "review code", Enabled: true, CreatedAt: time.Now()}}
	if err := Write(dir, "opencode", 0, 0, mcps, skills); err != nil {
		t.Fatal(err)
	}
	oc := filepath.Join(dir, ".config", "opencode", "opencode.json")
	if _, err := os.Stat(oc); err != nil {
		t.Fatalf("opencode config missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".config", "opencode", "skills", "review", "SKILL.md")); err != nil {
		t.Fatalf("opencode skill missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".dockweave", "opencode-native.sh")); err != nil {
		t.Fatalf("opencode native entrypoint missing: %v", err)
	}
	if err := Write(dir, "claude", 0, 0, mcps, skills); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".claude.json")); err != nil {
		t.Fatalf("claude config missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".dockweave", "claude-native.sh")); err != nil {
		t.Fatalf("claude native entrypoint missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".dockweave", "config.json")); err != nil {
		t.Fatalf("generic manifest missing: %v", err)
	}
}

// Every harness self-installs only when its binary/launcher is missing; a
// restart must not re-run the installer (network round-trip, silent upgrades).
func TestNativeScriptsInstallOnlyWhenMissing(t *testing.T) {
	for _, tc := range []struct{ typ, script string }{
		{"opencode", openCodeNativeScript},
		{"codex", codexNativeScript},
		{"claude", claudeNativeScript},
	} {
		if !strings.Contains(tc.script, `if [ ! -x "$BIN" ]`) {
			t.Errorf("%s: install is not guarded by a missing-binary check", tc.typ)
		}
		if !strings.Contains(tc.script, "npm install -g") {
			t.Errorf("%s: expected npm install", tc.typ)
		}
	}
	for _, want := range []string{`if [ -z "$BIN" ] && [ ! -x "$RUN" ]`, "run-in-hermes-env"} {
		if !strings.Contains(hermesNativeScript, want) {
			t.Errorf("hermes: script lacks %q", want)
		}
	}
}

// Every native harness must configure a deterministic git identity before the
// agent runs, otherwise the first commit blocks on a "who am I" question.
func TestNativeScriptsSetGitIdentity(t *testing.T) {
	for _, tc := range []struct{ typ, script string }{
		{"opencode", openCodeNativeScript},
		{"codex", codexNativeScript},
		{"claude", claudeNativeScript},
		{"hermes", hermesNativeScript},
	} {
		if !strings.Contains(tc.script, `git config --global user.name "DockWeave Agent"`) {
			t.Errorf("%s: script lacks a git user.name", tc.typ)
		}
		if !strings.Contains(tc.script, `git config --global user.email "agent@dockweave.local"`) {
			t.Errorf("%s: script lacks a git user.email", tc.typ)
		}
		if !strings.Contains(tc.script, "command -v git") {
			t.Errorf("%s: git identity setup is not guarded against missing git", tc.typ)
		}
	}
}

func TestWriteCopiesSkillTree(t *testing.T) {
	src := filepath.Join(t.TempDir(), "keycloak")
	if err := os.MkdirAll(filepath.Join(src, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("---\nname: keycloak\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "references", "foundations.md"), []byte("ref"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []struct{ agent, dir string }{
		{"opencode", ".config/opencode/skills"},
		{"claude", ".claude/skills"},
		{"codex", ".codex/skills"},
		{"gemini", ".gemini/skills"},
	} {
		dir := t.TempDir()
		sk := []*model.AgentSkill{{Name: "keycloak", SourcePath: src, Enabled: true}}
		if err := Write(dir, typ.agent, 0, 0, nil, sk); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, filepath.FromSlash(typ.dir), "keycloak")
		if b, err := os.ReadFile(filepath.Join(target, "references", "foundations.md")); err != nil || string(b) != "ref" {
			t.Errorf("%s: reference not copied: %v", typ.agent, err)
		}
		if b, err := os.ReadFile(filepath.Join(target, "SKILL.md")); err != nil || string(b) != "---\nname: keycloak\n---\nbody" {
			t.Errorf("%s: SKILL.md not the source file: %q %v", typ.agent, b, err)
		}
	}
}

func TestWriteRejectsUnsafeSkillName(t *testing.T) {
	dir := t.TempDir()
	sk := []*model.AgentSkill{{Name: "../escape", Description: "x", Enabled: true}}
	if err := Write(dir, "opencode", 0, 0, nil, sk); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); err == nil {
		t.Fatal("unsafe skill name escaped the skills directory")
	}
}

func TestScanFindsSkillsAndMCP(t *testing.T) {
	home := t.TempDir()
	skillDir := filepath.Join(home, ".config", "opencode", "skills", "review")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# Review\n\nFind bugs.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oc := filepath.Join(home, ".config", "opencode", "opencode.json")
	if err := os.WriteFile(oc, []byte(`{"mcp":{"fs":{"type":"local","command":["npx","-y","pkg"],"enabled":true}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(home, ".claude.json")
	if err := os.WriteFile(claude, []byte(`{"mcpServers":{"remote":{"url":"http://127.0.0.1:3001/mcp"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mcps, skills := Scan("opencode", []string{home})
	if len(mcps) != 1 {
		t.Fatalf("opencode mcps = %+v", mcps)
	}
	claudeMCP, _ := Scan("claude", []string{home})
	if len(claudeMCP) != 1 {
		t.Fatalf("claude mcps = %+v", claudeMCP)
	}
	if len(skills) != 1 || skills[0].Name != "review" {
		t.Fatalf("skills = %+v", skills)
	}
}

func TestWriteHermes(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, ".hermes", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	// Existing config from `hermes setup`: other keys and comments survive,
	// a stale managed server is replaced.
	orig := "# chosen by hermes setup\nmodel:\n  provider: openrouter # keep me\nmcp_servers:\n  stale:\n    command: old\n"
	if err := os.WriteFile(cfg, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	mcps := []*model.AgentMCP{
		{Name: "fs", Transport: model.MCPStdio, Command: "npx", Args: []string{"-y", "pkg"}, Enabled: true},
		{Name: "remote", Transport: model.MCPHTTP, URL: "https://mcp.example/mcp", Enabled: true},
		{Name: "off", Transport: model.MCPStdio, Command: "nope", Enabled: false},
	}
	skills := []*model.AgentSkill{{Name: "review", Description: "review code", Enabled: true, CreatedAt: time.Now()}}
	if err := Write(dir, "hermes", 0, 0, mcps, skills); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"# chosen by hermes setup", "provider: openrouter", "# keep me", "fs:", "command: npx", "url: https://mcp.example/mcp"} {
		if !strings.Contains(got, want) {
			t.Errorf("config.yaml lacks %q:\n%s", want, got)
		}
	}
	for _, gone := range []string{"stale", "nope"} {
		if strings.Contains(got, gone) {
			t.Errorf("config.yaml still contains %q:\n%s", gone, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".hermes", "skills", "review", "SKILL.md")); err != nil {
		t.Fatalf("hermes skill missing: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dir, ".dockweave", "hermes-native.sh")); err != nil || fi.Mode()&0o111 == 0 {
		t.Fatalf("hermes native entrypoint missing or not executable: %v", err)
	}
	// The launcher must be idempotent across restarts: it detects the current
	// "dev environment" install and launches via run-in-hermes-env instead of
	// re-running the installer every start.
	script, err := os.ReadFile(filepath.Join(dir, ".dockweave", "hermes-native.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"scripts/run-in-hermes-env", `exec "$RUN" hermes --yolo`} {
		if !strings.Contains(string(script), want) {
			t.Errorf("hermes-native.sh lacks %q:\n%s", want, script)
		}
	}

	// Round trip: the scanner reads back what was written.
	found := map[string]*model.AgentTypeMCP{}
	for _, m := range mcpFromHermesYAML(cfg) {
		found[m.Name] = m
	}
	if fs := found["fs"]; fs == nil || fs.Transport != model.MCPStdio || fs.Command != "npx" || len(fs.Args) != 2 {
		t.Fatalf("scan fs = %+v", fs)
	}
	if r := found["remote"]; r == nil || r.Transport != model.MCPHTTP || r.URL != "https://mcp.example/mcp" {
		t.Fatalf("scan remote = %+v", r)
	}
}

func TestWriteHermesWithoutMCPLeavesFirstRunAlone(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, "hermes", 0, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".hermes", "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("config.yaml must not be created without MCP servers: %v", err)
	}
}

func TestHostOnlyMCP(t *testing.T) {
	cases := []struct {
		name      string
		transport model.MCPTransport
		command   string
		args      []string
		url       string
		want      bool
	}{
		{"loopback ip", model.MCPHTTP, "", nil, "http://127.0.0.1:9876/mcp", true},
		{"localhost", model.MCPSse, "", nil, "http://localhost:8766/sse", true},
		{"ipv6 loopback", model.MCPHTTP, "", nil, "http://[::1]:1/mcp", true},
		{"bridge gateway", model.MCPHTTP, "", nil, "http://172.17.0.1:8791/mcp", false},
		{"public", model.MCPHTTP, "", nil, "https://example.com/mcp", false},
		{"host script", model.MCPStdio, "node", []string{"/home/u/tool/dist/index.js"}, "", true},
		{"host data dir", model.MCPStdio, "npx", []string{"-y", "pkg", "/home/u/docs"}, "", true},
		{"npx package", model.MCPStdio, "npx", []string{"-y", "n8n-mcp"}, "", false},
		{"memory script", model.MCPStdio, "node", []string{"/memory/.local/lib/x.mjs"}, "", false},
		{"workspace dir", model.MCPStdio, "npx", []string{"-y", "pkg", "/workspace/docs"}, "", false},
	}
	for _, c := range cases {
		if got := HostOnlyMCP(c.transport, c.command, c.args, c.url); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWriteCodexKeepsProviderAndReplacesBlock(t *testing.T) {
	mem := t.TempDir()
	path := filepath.Join(mem, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	provider := "model_provider = \"dockweave\"\nmodel = \"gpt\"\n"
	if err := os.WriteFile(path, []byte(provider), 0o644); err != nil {
		t.Fatal(err)
	}
	mcps := []*model.AgentMCP{
		{Name: "decision", Transport: model.MCPStdio, Command: "node", Args: []string{"/memory/x \"q\".mjs", "--url", "http://172.17.0.1:8085"}, Enabled: true},
		{Name: "docs", Transport: model.MCPHTTP, URL: "https://example.com/mcp", Enabled: true},
		{Name: "off", Transport: model.MCPStdio, Command: "npx", Enabled: false},
	}
	if err := Write(mem, "codex", os.Getuid(), os.Getgid(), mcps, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	got := string(raw)
	for _, want := range []string{provider, "[mcp_servers.decision]", `args = ["/memory/x \"q\".mjs", "--url", "http://172.17.0.1:8085"]`, `url = "https://example.com/mcp"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "mcp_servers.off") {
		t.Fatal("disabled server written")
	}
	// a second write with fewer servers replaces the block instead of appending
	if err := Write(mem, "codex", os.Getuid(), os.Getgid(), mcps[1:2], nil); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Count(string(raw), codexBlockStart) != 1 || strings.Contains(string(raw), "decision") || !strings.HasPrefix(string(raw), provider) {
		t.Fatalf("block not replaced:\n%s", raw)
	}
	// the provider writer (herdr prepare) keeps the block
	rest, block := SplitCodexConfig(string(raw))
	if rest != provider || block == "" {
		t.Fatalf("split: rest=%q block=%q", rest, block)
	}
	if JoinCodexConfig("model = \"new\"\n", block) != "model = \"new\"\n\n"+block {
		t.Fatal("join")
	}
	// no servers: the block disappears, the provider stays
	if err := Write(mem, "codex", os.Getuid(), os.Getgid(), nil, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != provider {
		t.Fatalf("block not removed: %q", raw)
	}
}

func TestWriteSkillsPrunesOnlyManagedFolders(t *testing.T) {
	mem := t.TempDir()
	root := filepath.Join(mem, ".config", "opencode", "skills")
	own := filepath.Join(root, "users-own")
	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}
	skills := []*model.AgentSkill{{Name: "a", Enabled: true}, {Name: "b", Enabled: true}}
	if err := Write(mem, "opencode", os.Getuid(), os.Getgid(), nil, skills); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a", "b"} {
		if _, err := os.Stat(filepath.Join(root, n, "SKILL.md")); err != nil {
			t.Fatalf("skill %s not written: %v", n, err)
		}
	}
	skills[1].Enabled = false
	if err := Write(mem, "opencode", os.Getuid(), os.Getgid(), nil, skills); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "b")); !os.IsNotExist(err) {
		t.Fatal("disabled managed skill not removed")
	}
	if _, err := os.Stat(filepath.Join(root, "a")); err != nil {
		t.Fatal("enabled skill removed")
	}
	if _, err := os.Stat(own); err != nil {
		t.Fatal("user's own skill folder removed")
	}
}

func TestSetHermesModelKeepsOtherSections(t *testing.T) {
	mem := t.TempDir()
	path := filepath.Join(mem, ".hermes", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("model:\n  default: old\n  provider: openrouter\nterminal:\n  backend: local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetHermesModel(mem, os.Getuid(), os.Getgid(), "http://172.17.0.1:8085/v1", "inkling-2-mini-agent"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	got := string(raw)
	for _, want := range []string{"provider: custom", "base_url: http://172.17.0.1:8085/v1", "default: inkling-2-mini-agent", "backend: local"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "openrouter") {
		t.Fatalf("old provider kept:\n%s", got)
	}
}
