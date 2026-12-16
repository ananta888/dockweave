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

func TestRAGConfigFailClosedValidation(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	bad := map[string]string{
		"unknown-key.conf":      "RAG_ENABLED=true\nRAG_TYPO=1\n",
		"qdrant-no-url.conf":    "RAG_ENABLED=true\nRAG_BACKEND=qdrant\nRAG_EMBEDDINGS_URL=http://127.0.0.1:8080/v1\nRAG_EMBEDDINGS_MODEL=m\n",
		"embeddings-half.conf":  "RAG_EMBEDDINGS_URL=http://127.0.0.1:8080/v1\n",
		"chunking.conf":         "RAG_CHUNK_CHARS=50\n",
		"pii.conf":              "RAG_PII_MODE=destroy\n",
		"alpha.conf":            "RAG_HYBRID_ALPHA=1.5\n",
		"remote-http.conf":      "RAG_ENABLED=true\nRAG_BACKEND=qdrant\nRAG_QDRANT_URL=http://qdrant.example:6333\nRAG_EMBEDDINGS_URL=http://127.0.0.1:8080/v1\nRAG_EMBEDDINGS_MODEL=m\n",
		"missing-secret.conf":   "RAG_EMBEDDINGS_KEY_FILE=" + filepath.Join(dir, "missing.key") + "\n",
		"bad-shortcut-key.conf": "RAG_TYPO=true\n",
	}
	for name, body := range bad {
		if _, err := Load(write(name, body)); err == nil {
			t.Errorf("%s: invalid RAG config accepted", name)
		}
	}
	// Insecure permissions on secret reference are rejected.
	insecure := filepath.Join(dir, "insecure.key")
	_ = os.WriteFile(insecure, []byte("secret"), 0o644)
	if _, err := Load(write("insecure-perm.conf", "RAG_EMBEDDINGS_KEY_FILE="+insecure+"\n")); err == nil {
		t.Error("insecure key file permissions accepted")
	}
}

func TestRAGExtendedConfigLoad(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "rag.key")
	if err := os.WriteFile(key, []byte("0123456789abcdef0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := "RAG_ENABLED=true\nRAG_BACKEND=embedded\nRAG_ROOT=" + filepath.Join(dir, "rag") + "\n" +
		"RAG_ENCRYPTION_KEY_FILE=" + key + "\nRAG_PII_MODE=redact\nRAG_RETENTION_DAYS=30\n" +
		"RAG_AUTO_REINDEX=true\nRAG_OCR_ENABLED=true\nRAG_MAX_TOKENS=1024\nRAG_RATE_LIMIT_PER_MIN=10\n" +
		"RAG_MAX_CONCURRENT_JOBS=3\nRAG_JOB_TIMEOUT_SEC=120\nRAG_HYBRID_ALPHA=0.6\nRAG_MMR_LAMBDA=0.7\n" +
		"RAG_MIN_SCORE=0.1\nRAG_MAX_PER_SOURCE=2\nRAG_STOPWORDS=foo,bar\nRAG_RERANKER_FAIL_OPEN=true\n"
	p := filepath.Join(dir, "dockweaved.conf")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RAGEncryptionKeyFile != key || cfg.RAGPIIMode != "redact" || cfg.RAGRetentionDays != 30 ||
		!cfg.RAGAutoReindex || !cfg.RAGOCREnabled || cfg.RAGMaxTokens != 1024 ||
		cfg.RAGRatelimitPerMin != 10 || cfg.RAGMaxConcurrentJobs != 3 || cfg.RAGMaxJobDurationSec != 120 ||
		cfg.RAGHybridAlpha != 0.6 || cfg.RAGMMRLambda != 0.7 || cfg.RAGMinScore != 0.1 ||
		cfg.RAGMaxPerSource != 2 || len(cfg.RAGStopwords) != 2 || !cfg.RAGRerankerFailOpen {
		t.Fatalf("extended rag config not applied: %+v", cfg)
	}
}
