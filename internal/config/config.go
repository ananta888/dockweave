// Package config loads daemon configuration from file and environment.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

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
	RAGEnabled            bool
	RAGBackend            string
	RAGRoot               string
	RAGChunkChars         int
	RAGOverlap            int
	RAGMaxFileBytes       int64
	RAGMaxFiles           int
	RAGMaxChunks          int
	RAGEmbeddingsURL      string
	RAGEmbeddingsModel    string
	RAGEmbeddingsKeyFile  string
	RAGQdrantURL          string
	RAGQdrantCollection   string
	RAGQdrantKeyFile      string
	RAGDefaultSearchLimit int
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
		AdminUIDs:             []uint32{0},
		MonitorUIDs:           nil,
		AgentUID:              1000,
		AgentGID:              1000,
		AllowRootContainer:    false,
		SocketGroup:           "dockweave",
		KnowledgeDir:          "/var/lib/dockweave/knowledge",
		TicketRolesFile:       "/etc/dockweave/ticket-roles.json",
		ChatContinuity:        "daemon",
		LocalRoot:             "/var/lib/dockweave/local",
		LocalBaseRootfs:       "/var/lib/dockweave/local/rootfs",
		LocalUIDStart:         200000,
		LocalUIDEnd:           299999,
		LocalHelperPath:       "/usr/local/bin/dockweave-local-init",
		LocalCgroupRoot:       "/sys/fs/cgroup/dockweave",
		LocalBrokerSocket:     "/var/lib/dockweave/broker/broker.sock",
		LocalRequireCgroup:    true,
		RAGBackend:            "embedded",
		RAGRoot:               "/var/lib/dockweave/rag",
		RAGChunkChars:         1200,
		RAGOverlap:            200,
		RAGMaxFileBytes:       2 << 20,
		RAGMaxFiles:           5000,
		RAGMaxChunks:          200000,
		RAGQdrantCollection:   "dockweave_rag",
		RAGDefaultSearchLimit: 5,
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
		applyPairs(&cfg, strings.Split(string(b), "\n"))
		if err := validateLocalKeys(strings.Split(string(b), "\n")); err != nil {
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
	applyPairs(&cfg, env)
	if cfg.DBPath == "" {
		cfg.DBPath = filepath.Join(cfg.Root, "dockweave.db")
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
		}
	}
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
