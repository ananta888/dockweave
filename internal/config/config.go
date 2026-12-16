// Package config loads daemon configuration from file and environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func validateEndpointURL(raw string, allowInsecureHTTP bool) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid URL: %w", err)
	}
	switch u.Scheme {
	case "https":
		if u.Host == "" {
			return errors.New("URL missing host")
		}
		return nil
	case "http":
		if u.Host == "" {
			return errors.New("URL missing host")
		}
		h := u.Hostname()
		if allowInsecureHTTP || strings.EqualFold(h, "localhost") {
			return nil
		}
		if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
			return nil
		}
		return fmt.Errorf("insecure http URL %q (use https or RAG_ALLOW_INSECURE_HTTP=true for local tests)", u.Host)
	default:
		return fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
}

// Config holds daemon settings.
type Config struct {
	Root         string   // state root, default /var/lib/dockweave
	SocketPath   string   // unix socket, default /run/dockweave/dockweaved.sock
	DBPath       string   // sqlite path, default <root>/dockweave.db
	AllowedRoots []string // additional allowed mount source roots

	// AdminUIDs may use the full API (mounts, grants, mutations).
	// MonitorUIDs get read-only access. Unknown UIDs are denied.
	AdminUIDs   []uint32
	MonitorUIDs []uint32
	// GatewayUIDs may forward the signed-in human to the daemon (must be
	// admin peers). Ideally the gateway runs as a dedicated user.
	GatewayUIDs []uint32

	// AgentUID/AgentGID is the container identity used when an agent has
	// no explicit UID (review-005: non-root containers by default).
	AgentUID int
	AgentGID int
	// AllowRootContainer permits UID 0 containers (explicitly configured;
	// the daemon audits every root container).
	AllowRootContainer bool

	// KnowledgeDir is the shared, human-readable knowledge store mounted
	// read-write into every agent at /knowledge (review follow-up).
	KnowledgeDir string

	// SocketGroup is the group that may connect to the unix sockets
	// (mode 0660, owner root). Empty keeps root:root; "dockweave" is the
	// default so an admin group can be created without config changes.
	// Roles still apply on top of socket access.
	SocketGroup string

	// MountdSocket routes privileged mount syscalls to dockweave-mountd so
	// the daemon itself can run without CAP_SYS_ADMIN.
	MountdSocket string

	// BrokerAdminSocket is the unix socket of the credential broker's
	// operator API. Empty disables broker metadata endpoints. The daemon
	// must be in the broker's admin UID allowlist (root usually is not by
	// default; configure BROKER_ADMIN_UIDS=0 with --admin-uids).
	BrokerAdminSocket string

	// EgressNftables enables host-side nftables enforcement for broker-only
	// agents (egress-003). Disabled by default; when enabled, the daemon
	// applies a DockWeave-owned nftables table and refuses the agent start
	// (fail closed) if it cannot.
	EgressNftables bool

	// Ticketing (ADR 0003): primary provider (native|paperclip; empty =
	// ticketing off), optional mirror and Paperclip connection.
	TicketProvider     string
	TicketMirror       string
	PaperclipURL       string
	PaperclipCompany   string
	PaperclipTokenFile string
	// TicketRolesFile maps IdP groups to roles and permissions (D-6a).
	TicketRolesFile string
	// Dispatcher (D-4/D-9): gate workspace for tickets without a DockWeave
	// workspace, reviewer agents, heartbeat interval, concurrency, turn limit.
	DispatchDefaultWorkspace string
	TicketReviewers          []string
	DispatchHeartbeatSec     int
	DispatchConcurrency      int
	DispatchPromptTimeoutSec int
	// Lead mode (TK-014): planning agents, role -> agent map
	// ("backend=demo-opencode,frontend=researcher"), shared container dir.
	TicketLeads                []string
	TicketRoleAgents           map[string]string
	DispatchContainerWorkspace string
	// ChatContinuity is the default chat continuity mode for agents that did
	// not set one (daemon|harness|named|passthrough). Sessionful harnesses
	// (opencode/codex/claude) always default to "harness".
	ChatContinuity string

	// Local backend (ADR 0004). Disabled by default; enabled per host and
	// opted in per agent.
	LocalEnabled      bool
	LocalRoot         string
	LocalBaseRootfs   string
	LocalUIDStart     int
	LocalUIDEnd       int
	LocalHelperPath   string
	LocalCgroupRoot   string
	LocalBrokerSocket string
	// LocalRequireCgroup makes a local start fail when cgroup limits are
	// configured but cgroup v2 is not writable.
	LocalRequireCgroup bool

	// RAG integration (opt-in). Backend is embedded (default) or qdrant.
	RAGEnabled              bool
	RAGBackend              string
	RAGRoot                 string
	RAGChunkChars           int
	RAGOverlap              int
	RAGMaxTokens            int
	RAGMaxFileBytes         int64
	RAGMaxFiles             int
	RAGMaxChunks            int
	RAGEmbeddingsURL        string
	RAGEmbeddingsModel      string
	RAGEmbeddingsKeyFile    string
	RAGEmbeddingsTLSCAFile  string
	RAGEmbeddingsBatchSize  int
	RAGEmbeddingsRetries    int
	RAGEmbeddingsTimeoutSec int
	RAGQdrantURL            string
	RAGQdrantCollection     string
	RAGQdrantKeyFile        string
	RAGQdrantTLSCAFile      string
	RAGQdrantRetries        int
	RAGQdrantTimeoutSec     int
	RAGDefaultSearchLimit   int
	RAGAllowInsecureHTTP    bool
	RAGAllowUnencrypted     bool
	RAGEncryptionKeyFile    string
	RAGRetentionDays        int
	RAGAutoReindex          bool
	RAGOCREnabled           bool
	RAGPIIMode              string
	RAGStopwords            []string
	RAGMaxQueryChars        int
	RAGMaxContextChars      int
	RAGMaxConcurrentJobs    int
	RAGMaxJobDurationSec    int
	RAGRatelimitPerMin      int
	RAGHybridAlpha          float64
	RAGMMRLambda            float64
	RAGMinScore             float64
	RAGMaxPerSource         int
	RAGRerankerURL          string
	RAGRerankerKeyFile      string
	RAGRerankerTimeoutSec   int
	RAGRerankerFailOpen     bool
}

// Default returns the default configuration.
func Default() Config {
	return Config{
		Root:       "/var/lib/dockweave",
		SocketPath: "/run/dockweave/dockweaved.sock",
		DBPath:     "/var/lib/dockweave/dockweave.db",
		AllowedRoots: []string{
			"/srv", "/home", "/opt/projects", "/var/lib/dockweave/shared",
		},
		AdminUIDs:               []uint32{0},
		MonitorUIDs:             nil,
		AgentUID:                1000,
		AgentGID:                1000,
		AllowRootContainer:      false,
		SocketGroup:             "dockweave",
		KnowledgeDir:            "/var/lib/dockweave/knowledge",
		TicketRolesFile:         "/etc/dockweave/ticket-roles.json",
		ChatContinuity:          "daemon",
		LocalRoot:               "/var/lib/dockweave/local",
		LocalBaseRootfs:         "/var/lib/dockweave/local/rootfs",
		LocalUIDStart:           200000,
		LocalUIDEnd:             299999,
		LocalHelperPath:         "/usr/local/bin/dockweave-local-init",
		LocalCgroupRoot:         "/sys/fs/cgroup/dockweave",
		LocalBrokerSocket:       "/var/lib/dockweave/broker/broker.sock",
		LocalRequireCgroup:      true,
		RAGBackend:              "embedded",
		RAGRoot:                 "/var/lib/dockweave/rag",
		RAGChunkChars:           1200,
		RAGOverlap:              200,
		RAGMaxTokens:            2048,
		RAGMaxFileBytes:         2 << 20,
		RAGMaxFiles:             5000,
		RAGMaxChunks:            200000,
		RAGEmbeddingsBatchSize:  32,
		RAGEmbeddingsRetries:    2,
		RAGEmbeddingsTimeoutSec: 90,
		RAGQdrantCollection:     "dockweave_rag",
		RAGQdrantRetries:        2,
		RAGQdrantTimeoutSec:     60,
		RAGDefaultSearchLimit:   5,
		RAGPIIMode:              "off",
		RAGMaxQueryChars:        2000,
		RAGMaxContextChars:      200000,
		RAGMaxConcurrentJobs:    2,
		RAGMaxJobDurationSec:    600,
		RAGRatelimitPerMin:      240,
		RAGHybridAlpha:          0.55,
		RAGRerankerTimeoutSec:   15,
	}
}

// Load reads a simple KEY=VALUE config file (if it exists) and applies
// environment overrides (DOCKWEAVE_*).
func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return cfg, fmt.Errorf("read config %q: %w", path, err)
		}
		lines := strings.Split(string(b), "\n")
		applyPairs(&cfg, lines)
		if err := validateLocalKeys(lines); err != nil {
			return cfg, err
		}
		if err := validateRAGKeys(lines); err != nil {
			return cfg, err
		}
	}
	// Environment overrides.
	var env []string
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "DOCKWEAVE_") {
			env = append(env, strings.TrimPrefix(e, "DOCKWEAVE_"))
		}
	}
	if err := validateLocalKeys(env); err != nil {
		return cfg, err
	}
	if err := validateRAGKeys(env); err != nil {
		return cfg, err
	}
	applyPairs(&cfg, env)
	if cfg.DBPath == "" {
		cfg.DBPath = filepath.Join(cfg.Root, "dockweave.db")
	}
	if err := validateRAG(&cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func validateLocalKeys(lines []string) error {
	known := map[string]bool{
		"LOCAL_ENABLED": true, "LOCAL_ROOT": true, "LOCAL_BASE_ROOTFS": true,
		"LOCAL_UID_START": true, "LOCAL_UID_END": true, "LOCAL_HELPER_PATH": true,
		"LOCAL_CGROUP_ROOT": true, "LOCAL_BROKER_SOCKET": true, "LOCAL_REQUIRE_CGROUP": true,
	}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, _, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if strings.HasPrefix(k, "LOCAL_") && !known[k] {
			return fmt.Errorf("unknown local config key %q (fail closed)", k)
		}
	}
	return nil
}

func applyPairs(cfg *Config, lines []string) {
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "ROOT":
			cfg.Root = v
		case "SOCKET_PATH":
			cfg.SocketPath = v
		case "SOCKET_GROUP":
			cfg.SocketGroup = v
		case "MOUNTD_SOCKET":
			cfg.MountdSocket = v
		case "BROKER_ADMIN_SOCKET":
			cfg.BrokerAdminSocket = v
		case "DB_PATH":
			cfg.DBPath = v
		case "ALLOWED_ROOTS":
			cfg.AllowedRoots = strings.Split(v, ":")
		case "ADMIN_UIDS":
			cfg.AdminUIDs = parseUIDList(v)
		case "MONITOR_UIDS":
			cfg.MonitorUIDs = parseUIDList(v)
		case "GATEWAY_UIDS":
			cfg.GatewayUIDs = parseUIDList(v)
		case "AGENT_UID":
			fmt.Sscanf(v, "%d", &cfg.AgentUID)
		case "AGENT_GID":
			fmt.Sscanf(v, "%d", &cfg.AgentGID)
		case "ALLOW_ROOT_CONTAINER":
			cfg.AllowRootContainer = v == "true" || v == "1"
		case "KNOWLEDGE_DIR":
			cfg.KnowledgeDir = v
		case "EGRESS_NFTABLES":
			cfg.EgressNftables = v == "true" || v == "1"
		case "TICKET_PROVIDER":
			cfg.TicketProvider = strings.ToLower(v)
		case "TICKET_MIRROR":
			cfg.TicketMirror = strings.ToLower(v)
		case "PAPERCLIP_URL":
			cfg.PaperclipURL = v
		case "PAPERCLIP_COMPANY":
			cfg.PaperclipCompany = v
		case "PAPERCLIP_TOKEN_FILE":
			cfg.PaperclipTokenFile = v
		case "TICKET_ROLES_FILE":
			cfg.TicketRolesFile = v
		case "DISPATCH_DEFAULT_WORKSPACE":
			cfg.DispatchDefaultWorkspace = v
		case "TICKET_REVIEWERS":
			cfg.TicketReviewers = strings.Split(v, ",")
		case "DISPATCH_HEARTBEAT_SEC":
			fmt.Sscanf(v, "%d", &cfg.DispatchHeartbeatSec)
		case "DISPATCH_CONCURRENCY":
			fmt.Sscanf(v, "%d", &cfg.DispatchConcurrency)
		case "DISPATCH_PROMPT_TIMEOUT_SEC":
			fmt.Sscanf(v, "%d", &cfg.DispatchPromptTimeoutSec)
		case "TICKET_LEADS":
			cfg.TicketLeads = strings.Split(v, ",")
		case "TICKET_ROLE_AGENTS":
			cfg.TicketRoleAgents = map[string]string{}
			for _, pair := range strings.Split(v, ",") {
				if role, agent, ok := strings.Cut(pair, "="); ok {
					cfg.TicketRoleAgents[strings.TrimSpace(role)] = strings.TrimSpace(agent)
				}
			}
		case "DISPATCH_CONTAINER_WORKSPACE":
			cfg.DispatchContainerWorkspace = v
		case "CHAT_CONTINUITY":
			cfg.ChatContinuity = strings.ToLower(v)
		case "LOCAL_ENABLED":
			cfg.LocalEnabled = v == "true" || v == "1"
		case "LOCAL_ROOT":
			cfg.LocalRoot = v
		case "LOCAL_BASE_ROOTFS":
			cfg.LocalBaseRootfs = v
		case "LOCAL_UID_START":
			fmt.Sscanf(v, "%d", &cfg.LocalUIDStart)
		case "LOCAL_UID_END":
			fmt.Sscanf(v, "%d", &cfg.LocalUIDEnd)
		case "LOCAL_HELPER_PATH":
			cfg.LocalHelperPath = v
		case "LOCAL_CGROUP_ROOT":
			cfg.LocalCgroupRoot = v
		case "LOCAL_BROKER_SOCKET":
			cfg.LocalBrokerSocket = v
		case "LOCAL_REQUIRE_CGROUP":
			cfg.LocalRequireCgroup = v == "true" || v == "1"
		case "RAG_ENABLED":
			cfg.RAGEnabled = v == "true" || v == "1"
		case "RAG_BACKEND":
			cfg.RAGBackend = strings.ToLower(v)
		case "RAG_ROOT":
			cfg.RAGRoot = v
		case "RAG_CHUNK_CHARS":
			fmt.Sscanf(v, "%d", &cfg.RAGChunkChars)
		case "RAG_OVERLAP":
			fmt.Sscanf(v, "%d", &cfg.RAGOverlap)
		case "RAG_MAX_FILE_BYTES":
			fmt.Sscanf(v, "%d", &cfg.RAGMaxFileBytes)
		case "RAG_MAX_FILES":
			fmt.Sscanf(v, "%d", &cfg.RAGMaxFiles)
		case "RAG_MAX_CHUNKS":
			fmt.Sscanf(v, "%d", &cfg.RAGMaxChunks)
		case "RAG_EMBEDDINGS_URL":
			cfg.RAGEmbeddingsURL = v
		case "RAG_EMBEDDINGS_MODEL":
			cfg.RAGEmbeddingsModel = v
		case "RAG_EMBEDDINGS_KEY_FILE":
			cfg.RAGEmbeddingsKeyFile = v
		case "RAG_QDRANT_URL":
			cfg.RAGQdrantURL = v
		case "RAG_QDRANT_COLLECTION":
			cfg.RAGQdrantCollection = v
		case "RAG_QDRANT_KEY_FILE":
			cfg.RAGQdrantKeyFile = v
		case "RAG_DEFAULT_SEARCH_LIMIT":
			fmt.Sscanf(v, "%d", &cfg.RAGDefaultSearchLimit)
		case "RAG_MAX_TOKENS":
			fmt.Sscanf(v, "%d", &cfg.RAGMaxTokens)
		case "RAG_EMBEDDINGS_TLS_CA_FILE":
			cfg.RAGEmbeddingsTLSCAFile = v
		case "RAG_EMBEDDINGS_BATCH_SIZE":
			fmt.Sscanf(v, "%d", &cfg.RAGEmbeddingsBatchSize)
		case "RAG_EMBEDDINGS_RETRIES":
			fmt.Sscanf(v, "%d", &cfg.RAGEmbeddingsRetries)
		case "RAG_EMBEDDINGS_TIMEOUT_SEC":
			fmt.Sscanf(v, "%d", &cfg.RAGEmbeddingsTimeoutSec)
		case "RAG_QDRANT_TLS_CA_FILE":
			cfg.RAGQdrantTLSCAFile = v
		case "RAG_QDRANT_RETRIES":
			fmt.Sscanf(v, "%d", &cfg.RAGQdrantRetries)
		case "RAG_QDRANT_TIMEOUT_SEC":
			fmt.Sscanf(v, "%d", &cfg.RAGQdrantTimeoutSec)
		case "RAG_ALLOW_INSECURE_HTTP":
			cfg.RAGAllowInsecureHTTP = v == "true" || v == "1"
		case "RAG_ALLOW_UNENCRYPTED":
			cfg.RAGAllowUnencrypted = v == "true" || v == "1"
		case "RAG_ENCRYPTION_KEY_FILE":
			cfg.RAGEncryptionKeyFile = v
		case "RAG_RETENTION_DAYS":
			fmt.Sscanf(v, "%d", &cfg.RAGRetentionDays)
		case "RAG_AUTO_REINDEX":
			cfg.RAGAutoReindex = v == "true" || v == "1"
		case "RAG_OCR_ENABLED":
			cfg.RAGOCREnabled = v == "true" || v == "1"
		case "RAG_PII_MODE":
			cfg.RAGPIIMode = strings.ToLower(v)
		case "RAG_STOPWORDS":
			for _, w := range strings.Split(v, ",") {
				if w = strings.TrimSpace(w); w != "" {
					cfg.RAGStopwords = append(cfg.RAGStopwords, w)
				}
			}
		case "RAG_MAX_QUERY_CHARS":
			fmt.Sscanf(v, "%d", &cfg.RAGMaxQueryChars)
		case "RAG_MAX_CONTEXT_CHARS":
			fmt.Sscanf(v, "%d", &cfg.RAGMaxContextChars)
		case "RAG_MAX_CONCURRENT_JOBS":
			fmt.Sscanf(v, "%d", &cfg.RAGMaxConcurrentJobs)
		case "RAG_JOB_TIMEOUT_SEC":
			fmt.Sscanf(v, "%d", &cfg.RAGMaxJobDurationSec)
		case "RAG_RATE_LIMIT_PER_MIN":
			fmt.Sscanf(v, "%d", &cfg.RAGRatelimitPerMin)
		case "RAG_HYBRID_ALPHA":
			fmt.Sscanf(v, "%f", &cfg.RAGHybridAlpha)
		case "RAG_MMR_LAMBDA":
			fmt.Sscanf(v, "%f", &cfg.RAGMMRLambda)
		case "RAG_MIN_SCORE":
			fmt.Sscanf(v, "%f", &cfg.RAGMinScore)
		case "RAG_MAX_PER_SOURCE":
			fmt.Sscanf(v, "%d", &cfg.RAGMaxPerSource)
		case "RAG_RERANKER_URL":
			cfg.RAGRerankerURL = v
		case "RAG_RERANKER_KEY_FILE":
			cfg.RAGRerankerKeyFile = v
		case "RAG_RERANKER_TIMEOUT_SEC":
			fmt.Sscanf(v, "%d", &cfg.RAGRerankerTimeoutSec)
		case "RAG_RERANKER_FAIL_OPEN":
			cfg.RAGRerankerFailOpen = v == "true" || v == "1"
		}
	}
}

var knownRAGKeys = map[string]bool{
	"RAG_ENABLED": true, "RAG_BACKEND": true, "RAG_ROOT": true,
	"RAG_CHUNK_CHARS": true, "RAG_OVERLAP": true, "RAG_MAX_TOKENS": true,
	"RAG_MAX_FILE_BYTES": true, "RAG_MAX_FILES": true, "RAG_MAX_CHUNKS": true,
	"RAG_EMBEDDINGS_URL": true, "RAG_EMBEDDINGS_MODEL": true, "RAG_EMBEDDINGS_KEY_FILE": true,
	"RAG_EMBEDDINGS_TLS_CA_FILE": true, "RAG_EMBEDDINGS_BATCH_SIZE": true,
	"RAG_EMBEDDINGS_RETRIES": true, "RAG_EMBEDDINGS_TIMEOUT_SEC": true,
	"RAG_QDRANT_URL": true, "RAG_QDRANT_COLLECTION": true, "RAG_QDRANT_KEY_FILE": true,
	"RAG_QDRANT_TLS_CA_FILE": true, "RAG_QDRANT_RETRIES": true, "RAG_QDRANT_TIMEOUT_SEC": true,
	"RAG_DEFAULT_SEARCH_LIMIT": true, "RAG_ALLOW_INSECURE_HTTP": true,
	"RAG_ALLOW_UNENCRYPTED": true, "RAG_ENCRYPTION_KEY_FILE": true,
	"RAG_RETENTION_DAYS": true, "RAG_AUTO_REINDEX": true, "RAG_OCR_ENABLED": true,
	"RAG_PII_MODE": true, "RAG_STOPWORDS": true, "RAG_MAX_QUERY_CHARS": true,
	"RAG_MAX_CONTEXT_CHARS": true, "RAG_MAX_CONCURRENT_JOBS": true,
	"RAG_JOB_TIMEOUT_SEC": true, "RAG_RATE_LIMIT_PER_MIN": true,
	"RAG_HYBRID_ALPHA": true, "RAG_MMR_LAMBDA": true, "RAG_MIN_SCORE": true,
	"RAG_MAX_PER_SOURCE": true, "RAG_RERANKER_URL": true, "RAG_RERANKER_KEY_FILE": true,
	"RAG_RERANKER_TIMEOUT_SEC": true, "RAG_RERANKER_FAIL_OPEN": true,
}

func validateRAGKeys(lines []string) error {
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, _, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if strings.HasPrefix(k, "RAG_") && !knownRAGKeys[k] {
			return fmt.Errorf("unknown RAG config key %q (fail closed)", k)
		}
	}
	return nil
}

func validateRAG(cfg *Config) error {
	if cfg.RAGBackend != "embedded" && cfg.RAGBackend != "qdrant" {
		return fmt.Errorf("invalid RAG_BACKEND %q (want embedded|qdrant)", cfg.RAGBackend)
	}
	if cfg.RAGChunkChars < 100 || cfg.RAGOverlap < 0 || cfg.RAGOverlap >= cfg.RAGChunkChars {
		return fmt.Errorf("invalid RAG chunking: chunk_chars=%d overlap=%d", cfg.RAGChunkChars, cfg.RAGOverlap)
	}
	if cfg.RAGMaxTokens < 0 || (cfg.RAGMaxTokens > 0 && cfg.RAGMaxTokens < 32) {
		return fmt.Errorf("invalid RAG_MAX_TOKENS %d", cfg.RAGMaxTokens)
	}
	if cfg.RAGMaxFileBytes <= 0 || cfg.RAGMaxFiles <= 0 || cfg.RAGMaxChunks <= 0 {
		return errors.New("invalid RAG ingestion limits: values must be > 0")
	}
	if cfg.RAGRetentionDays < 0 || cfg.RAGRatelimitPerMin < 0 || cfg.RAGMaxJobDurationSec < 0 {
		return errors.New("invalid negative RAG limit")
	}
	if cfg.RAGHybridAlpha <= 0 || cfg.RAGHybridAlpha >= 1 {
		return fmt.Errorf("invalid RAG_HYBRID_ALPHA %v (want 0..1)", cfg.RAGHybridAlpha)
	}
	if cfg.RAGMMRLambda < 0 || cfg.RAGMMRLambda > 1 {
		return fmt.Errorf("invalid RAG_MMR_LAMBDA %v (want 0..1)", cfg.RAGMMRLambda)
	}
	switch cfg.RAGPIIMode {
	case "", "off", "redact", "block":
	default:
		return fmt.Errorf("invalid RAG_PII_MODE %q (want off|redact|block)", cfg.RAGPIIMode)
	}
	if cfg.RAGEnabled && cfg.RAGBackend == "qdrant" && cfg.RAGQdrantURL == "" {
		return errors.New("RAG backend qdrant requires RAG_QDRANT_URL")
	}
	if (cfg.RAGEmbeddingsURL == "") != (cfg.RAGEmbeddingsModel == "") {
		return errors.New("RAG embeddings require both RAG_EMBEDDINGS_URL and RAG_EMBEDDINGS_MODEL")
	}
	if cfg.RAGEnabled && cfg.RAGBackend == "qdrant" && cfg.RAGEmbeddingsURL == "" {
		return errors.New("RAG backend qdrant requires RAG_EMBEDDINGS_URL and RAG_EMBEDDINGS_MODEL")
	}
	for _, pair := range []struct{ key, val string }{
		{"RAG_EMBEDDINGS_URL", cfg.RAGEmbeddingsURL}, {"RAG_QDRANT_URL", cfg.RAGQdrantURL}, {"RAG_RERANKER_URL", cfg.RAGRerankerURL},
	} {
		if pair.val == "" {
			continue
		}
		if err := validateEndpointURL(pair.val, cfg.RAGAllowInsecureHTTP); err != nil {
			return fmt.Errorf("%s: %w", pair.key, err)
		}
	}
	for _, pair := range []struct{ key, val string }{
		{"RAG_EMBEDDINGS_KEY_FILE", cfg.RAGEmbeddingsKeyFile},
		{"RAG_QDRANT_KEY_FILE", cfg.RAGQdrantKeyFile},
		{"RAG_ENCRYPTION_KEY_FILE", cfg.RAGEncryptionKeyFile},
		{"RAG_RERANKER_KEY_FILE", cfg.RAGRerankerKeyFile},
	} {
		if pair.val == "" {
			continue
		}
		fi, err := os.Stat(pair.val)
		if err != nil {
			return fmt.Errorf("%s: %w", pair.key, err)
		}
		if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 != 0 {
			return fmt.Errorf("%s: insecure secret file permissions %o (want 0600)", pair.key, fi.Mode().Perm())
		}
	}
	return nil
}

// parseUIDList parses a colon-separated list of numeric UIDs.
func parseUIDList(v string) []uint32 {
	var out []uint32
	for _, p := range strings.Split(v, ":") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		var n uint32
		if _, err := fmt.Sscanf(p, "%d", &n); err == nil {
			out = append(out, n)
		}
	}
	return out
}
