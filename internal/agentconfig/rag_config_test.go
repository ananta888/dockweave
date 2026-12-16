package agentconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ananta888/dockweave/internal/model"
)

func TestRAGMaterializationAcrossHarnesses(t *testing.T) {
	src := filepath.Join(t.TempDir(), "rag-example")
	if err := os.MkdirAll(filepath.Join(src, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte("---\nname: rag-example\ndescription: RAG\n---\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "scripts", "rag.py"), []byte("print('rag')\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mcps := []*model.AgentMCP{{
		Name: "dockweave", Transport: model.MCPStdio, Command: "dockweave", Args: []string{"mcp"},
		EnvKeys: []string{"DOCKWEAVE_RAG_URL"}, Enabled: true,
		Contract: "read-only rag tools",
	}}
	skills := []*model.AgentSkill{{Name: "rag-example", SourcePath: src, Enabled: true}}
	for _, typ := range []string{"opencode", "claude", "codex", "hermes", "gemini", "antigravity", "custom"} {
		dir := t.TempDir()
		if err := Write(dir, typ, os.Getuid(), os.Getgid(), mcps, skills); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		// Skill tree copied for every harness type.
		var skillDir string
		switch typ {
		case "opencode":
			skillDir = filepath.Join(dir, ".config", "opencode", "skills", "rag-example")
		case "claude":
			skillDir = filepath.Join(dir, ".claude", "skills", "rag-example")
		case "codex":
			skillDir = filepath.Join(dir, ".codex", "skills", "rag-example")
		case "gemini", "antigravity":
			skillDir = filepath.Join(dir, ".gemini", "skills", "rag-example")
		case "hermes":
			skillDir = filepath.Join(dir, ".hermes", "skills", "rag-example")
		default:
			skillDir = filepath.Join(dir, ".dockweave", "skills", "rag-example")
		}
		if _, err := os.Stat(filepath.Join(skillDir, "scripts", "rag.py")); err != nil {
			t.Errorf("%s: skill tree missing: %v", typ, err)
		}
		// Generic manifest always advertises the RAG MCP and metadata.
		gb, err := os.ReadFile(filepath.Join(dir, ".dockweave", "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		var manifest map[string]any
		if err := json.Unmarshal(gb, &manifest); err != nil {
			t.Fatal(err)
		}
		servers, _ := manifest["mcpServers"].(map[string]any)
		if _, ok := servers["dockweave"]; !ok {
			t.Errorf("%s: generic manifest missing dockweave MCP", typ)
		}
		if ragMeta, ok := manifest["rag"].(map[string]any); !ok || ragMeta["endpoint_env"] != "DOCKWEAVE_RAG_URL" {
			t.Errorf("%s: generic manifest missing rag metadata: %v", typ, manifest["rag"])
		}
		// Harness-specific config must contain the managed MCP server.
		var file string
		switch typ {
		case "opencode":
			file = filepath.Join(dir, ".config", "opencode", "opencode.json")
		case "claude":
			file = filepath.Join(dir, ".claude.json")
		case "codex":
			file = filepath.Join(dir, ".codex", "config.toml")
		case "hermes":
			file = filepath.Join(dir, ".hermes", "config.yaml")
		}
		if file != "" {
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("%s config missing: %v", typ, err)
			}
			if !strings.Contains(string(b), "dockweave") {
				t.Errorf("%s: harness config lacks dockweave MCP: %s", typ, b)
			}
			// No secrets or direct Qdrant credentials in materialized config.
			for _, forbidden := range []string{"RAG_QDRANT_KEY_FILE", "RAG_EMBEDDINGS_KEY_FILE", "api-key"} {
				if strings.Contains(string(b), forbidden) {
					t.Errorf("%s: config leaks %q", typ, forbidden)
				}
			}
		}
	}
}

func TestMCPConfigPreservesUserEntries(t *testing.T) {
	dir := t.TempDir()
	first := []*model.AgentMCP{{Name: "managed", Transport: model.MCPStdio, Command: "npx", Args: []string{"-y", "pkg"}, Enabled: true}}
	second := []*model.AgentMCP{{Name: "managed2", Transport: model.MCPStdio, Command: "npx", Args: []string{"-y", "pkg2"}, Enabled: true}}
	if err := Write(dir, "opencode", os.Getuid(), os.Getgid(), first, nil); err != nil {
		t.Fatal(err)
	}
	// User adds their own server and a user MCP on claude.
	ocPath := filepath.Join(dir, ".config", "opencode", "opencode.json")
	raw, _ := os.ReadFile(ocPath)
	var cfg map[string]any
	_ = json.Unmarshal(raw, &cfg)
	mcp := cfg["mcp"].(map[string]any)
	mcp["user"] = map[string]any{"type": "local", "command": []string{"my-server"}}
	cfg["model"] = "keep/model"
	b, _ := json.MarshalIndent(cfg, "", "  ")
	_ = os.WriteFile(ocPath, b, 0o644)
	if err := Write(dir, "opencode", os.Getuid(), os.Getgid(), second, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(ocPath)
	_ = json.Unmarshal(raw, &cfg)
	mcp = cfg["mcp"].(map[string]any)
	if _, ok := mcp["user"]; !ok {
		t.Fatalf("user MCP entry removed: %s", raw)
	}
	if _, ok := mcp["managed"]; ok {
		t.Fatalf("stale managed MCP entry kept: %s", raw)
	}
	if _, ok := mcp["managed2"]; !ok {
		t.Fatalf("new managed MCP entry missing: %s", raw)
	}
	if cfg["model"] != "keep/model" {
		t.Fatalf("unrelated config key lost: %v", cfg["model"])
	}

	// Claude preserves user entries too (separate home for clean manifest).
	cdir := t.TempDir()
	if err := Write(cdir, "claude", os.Getuid(), os.Getgid(), first, nil); err != nil {
		t.Fatal(err)
	}
	clPath := filepath.Join(cdir, ".claude.json")
	raw, _ = os.ReadFile(clPath)
	cfg = map[string]any{}
	_ = json.Unmarshal(raw, &cfg)
	cfg["mcpServers"].(map[string]any)["user-claude"] = map[string]any{"command": "user-tool"}
	b, _ = json.MarshalIndent(cfg, "", "  ")
	_ = os.WriteFile(clPath, b, 0o644)
	if err := Write(cdir, "claude", os.Getuid(), os.Getgid(), second, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(clPath)
	cfg = map[string]any{}
	_ = json.Unmarshal(raw, &cfg)
	servers := cfg["mcpServers"].(map[string]any)
	if _, ok := servers["user-claude"]; !ok {
		t.Fatalf("user claude MCP removed: %s", raw)
	}
	if _, ok := servers["managed"]; ok {
		t.Fatalf("stale claude managed MCP kept: %s", raw)
	}
}
