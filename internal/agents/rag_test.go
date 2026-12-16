package agents

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/skillcatalog"
)

func TestEnsureRAGDefaultsAllTypesAndNoOverwrite(t *testing.T) {
	svc, _, _, _ := setup(t)
	ctx := context.Background()
	cat, err := skillcatalog.New(filepath.Join(t.TempDir(), "skills"))
	if err != nil {
		t.Fatal(err)
	}
	svc.RAGEnabled = true
	svc.Skills = cat
	existing := mkAgent(t, svc, "existing")
	// Pre-existing custom operator config must not be overwritten.
	if err := svc.Store.CreateAgentTypeSkill(ctx, &model.AgentTypeSkill{
		ID: "tskl_custom", AgentType: "custom", Name: "rag-example",
		Description: "operator custom", Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.EnsureRAGDefaults(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"opencode", "claude", "codex", "hermes", "gemini", "antigravity", "custom"} {
		mcps, err := svc.Store.ListAgentTypeMCP(ctx, typ)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, m := range mcps {
			if m.Name == "dockweave" && m.Command == "dockweave" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: type MCP dockweave missing", typ)
		}
		skills, _ := svc.Store.ListAgentTypeSkills(ctx, typ)
		found = false
		for _, sk := range skills {
			if sk.Name == "rag-example" {
				found = true
				if typ == "custom" && sk.Description != "operator custom" {
					t.Errorf("operator type skill overwritten: %+v", sk)
				}
				if typ != "custom" && sk.SourcePath == "" {
					t.Errorf("%s: bundled source path missing", typ)
				}
			}
		}
		if !found {
			t.Errorf("%s: type skill rag-example missing", typ)
		}
	}
	// Existing agent backfilled with own rows.
	own, _ := svc.Store.ListAgentSkills(ctx, existing.ID)
	found := false
	for _, sk := range own {
		if sk.Name == "rag-example" {
			found = true
		}
	}
	if !found {
		t.Fatal("existing agent not backfilled with rag-example skill")
	}
	ownMCP, _ := svc.Store.ListAgentMCP(ctx, existing.ID)
	found = false
	for _, m := range ownMCP {
		if m.Name == "dockweave" {
			found = true
		}
	}
	if !found {
		t.Fatal("existing agent not backfilled with dockweave MCP")
	}
	// EnsureRAGDefaults twice is idempotent.
	if err := svc.EnsureRAGDefaults(ctx, "test"); err != nil {
		t.Fatal(err)
	}
}

func TestRAGMaterializeSyntheticDefaults(t *testing.T) {
	svc, fm, _, _ := setup(t)
	ctx := context.Background()
	cat, err := skillcatalog.New(filepath.Join(t.TempDir(), "skills"))
	if err != nil {
		t.Fatal(err)
	}
	svc.RAGEnabled = true
	svc.Skills = cat
	a := mkAgent(t, svc, "rag-agent")
	agentDir := fm.AgentDir(a.ID)
	memDir := filepath.Join(t.TempDir(), "mem")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := svc.materializeConfigInto(ctx, a, agentDir, memDir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(memDir, ".dockweave", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		MCP map[string]any `json:"mcpServers"`
		RAG map[string]any `json:"rag"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if _, ok := manifest.MCP["dockweave"]; !ok {
		t.Fatalf("synthetic dockweave MCP not materialized: %s", raw)
	}
	if manifest.RAG == nil || manifest.RAG["endpoint_env"] != "DOCKWEAVE_RAG_URL" {
		t.Fatalf("rag metadata missing: %s", raw)
	}
	if _, err := os.Stat(filepath.Join(memDir, ".dockweave", "skills", "rag-example", "SKILL.md")); err != nil {
		t.Fatalf("rag-example skill not materialized: %v", err)
	}
	// RAG disabled: no synthetic RAG MCP/skill.
	a2 := mkAgent(t, svc, "plain-agent")
	svc.RAGEnabled = false
	mem2 := filepath.Join(t.TempDir(), "mem2")
	_ = os.MkdirAll(mem2, 0o755)
	if err := svc.materializeConfigInto(ctx, a2, fm.AgentDir(a2.ID), mem2); err != nil {
		t.Fatal(err)
	}
	raw2, _ := os.ReadFile(filepath.Join(mem2, ".dockweave", "config.json"))
	if strings.Contains(string(raw2), "dockweave.com") || strings.Contains(string(raw2), `"dockweave"`) {
		// config may mention dockweave in paths; check mcpServers specifically
		var m2 struct {
			MCP map[string]any `json:"mcpServers"`
		}
		_ = json.Unmarshal(raw2, &m2)
		if _, ok := m2.MCP["dockweave"]; ok {
			t.Fatalf("synthetic RAG MCP materialized while disabled: %s", raw2)
		}
	}
}
