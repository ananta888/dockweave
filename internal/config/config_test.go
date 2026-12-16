package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadRolesAndContainerDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dockweaved.conf")
	body := `
# test config
ADMIN_UIDS=0:1000
MONITOR_UIDS=2000
AGENT_UID=1337
AGENT_GID=1338
ALLOW_ROOT_CONTAINER=false
`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.AdminUIDs) != 2 || cfg.AdminUIDs[0] != 0 || cfg.AdminUIDs[1] != 1000 {
		t.Fatalf("admin uids = %v", cfg.AdminUIDs)
	}
	if len(cfg.MonitorUIDs) != 1 || cfg.MonitorUIDs[0] != 2000 {
		t.Fatalf("monitor uids = %v", cfg.MonitorUIDs)
	}
	if cfg.AgentUID != 1337 || cfg.AgentGID != 1338 {
		t.Fatalf("agent identity = %d:%d", cfg.AgentUID, cfg.AgentGID)
	}
	if cfg.AllowRootContainer {
		t.Fatal("root containers must be opt-in")
	}
	if cfg.SocketGroup != "dockweave" {
		t.Fatalf("socket group = %q, want dockweave", cfg.SocketGroup)
	}
}

func TestLoadGatewayUIDs(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dockweaved.conf")
	body := "ADMIN_UIDS=0:1001\nGATEWAY_UIDS=0\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.GatewayUIDs) != 1 || cfg.GatewayUIDs[0] != 0 {
		t.Fatalf("gateway uids = %v, want [0]", cfg.GatewayUIDs)
	}
	if len(Default().GatewayUIDs) != 0 {
		t.Fatalf("gateway uids must be opt-in, got %v", Default().GatewayUIDs)
	}
}

func TestSocketGroupOverride(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dockweaved.conf")
	if err := os.WriteFile(p, []byte("SOCKET_GROUP=ops\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SocketGroup != "ops" {
		t.Fatalf("socket group = %q, want ops", cfg.SocketGroup)
	}
	// Empty keeps root:root.
	if err := os.WriteFile(p, []byte("SOCKET_GROUP=\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SocketGroup != "" {
		t.Fatalf("empty socket group must mean root:root, got %q", cfg.SocketGroup)
	}
}

func TestEnvOverrideKnowledgeDir(t *testing.T) {
	// DOCKWEAVE_KNOWLEDGE_DIR overrides the store location at runtime.
	t.Setenv("DOCKWEAVE_KNOWLEDGE_DIR", "/home/krusty/mein-wissen")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.KnowledgeDir != "/home/krusty/mein-wissen" {
		t.Fatalf("env override failed: %q", cfg.KnowledgeDir)
	}
}

func TestDefaultsAreNonRootAndAdminOnlyRoot(t *testing.T) {
	cfg := Default()
	if cfg.AgentUID != 1000 || cfg.AgentGID != 1000 {
		t.Fatalf("default identity = %d:%d, want 1000:1000", cfg.AgentUID, cfg.AgentGID)
	}
	if cfg.AllowRootContainer {
		t.Fatal("root containers must be opt-in")
	}
	if len(cfg.AdminUIDs) != 1 || cfg.AdminUIDs[0] != 0 {
		t.Fatalf("default admin uids = %v, want [0]", cfg.AdminUIDs)
	}
	if len(cfg.MonitorUIDs) != 0 {
		t.Fatalf("default monitor uids = %v, want none", cfg.MonitorUIDs)
	}
	if cfg.KnowledgeDir != "/var/lib/dockweave/knowledge" {
		t.Fatalf("default knowledge dir = %q", cfg.KnowledgeDir)
	}
}

func TestLoadTicketing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dockweaved.conf")
	body := "TICKET_PROVIDER=Native\nTICKET_MIRROR=paperclip\nPAPERCLIP_URL=http://127.0.0.1:3100\nPAPERCLIP_COMPANY=c1\nPAPERCLIP_TOKEN_FILE=/etc/dockweave/paperclip.token\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TicketProvider != "native" || cfg.TicketMirror != "paperclip" || cfg.PaperclipURL != "http://127.0.0.1:3100" ||
		cfg.PaperclipCompany != "c1" || cfg.PaperclipTokenFile != "/etc/dockweave/paperclip.token" {
		t.Fatalf("ticketing config: %+v", cfg)
	}
	if Default().TicketProvider != "" {
		t.Fatal("ticketing must be opt-in (no silent provider)")
	}
}

func TestLoadRAGConfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dockweaved.conf")
	body := "RAG_ENABLED=true\nRAG_BACKEND=qdrant\nRAG_ROOT=/tmp/rag\nRAG_CHUNK_CHARS=800\nRAG_OVERLAP=100\nRAG_EMBEDDINGS_URL=http://127.0.0.1:8080/v1\nRAG_EMBEDDINGS_MODEL=demo\nRAG_QDRANT_URL=http://127.0.0.1:6333\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.RAGEnabled || cfg.RAGBackend != "qdrant" || cfg.RAGRoot != "/tmp/rag" ||
		cfg.RAGChunkChars != 800 || cfg.RAGOverlap != 100 || cfg.RAGEmbeddingsModel != "demo" ||
		cfg.RAGQdrantURL != "http://127.0.0.1:6333" {
		t.Fatalf("rag config = %+v", cfg)
	}
	if Default().RAGEnabled || Default().RAGBackend != "embedded" {
		t.Fatal("rag must be opt-in with embedded default")
	}
}

func TestUnknownLocalConfigKeyFailsClosed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dockweaved.conf")
	if err := os.WriteFile(path, []byte("LOCAL_TYPO=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("unknown LOCAL_ key accepted")
	}
	if err := os.WriteFile(path, []byte("LOCAL_ENABLED=true\nLOCAL_ROOT=/tmp/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatalf("known LOCAL_ keys rejected: %v", err)
	}
}
