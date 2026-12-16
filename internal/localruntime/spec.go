package localruntime

// InitSpec is the JSON contract between the supervisor and the
// dockweave-local-init helper.
type InitSpec struct {
	// Dirs are the paths writable by the agent (post-mount paths).
	Dirs []string `json:"dirs"`
	// Mounts are bind mounts performed inside the private mount namespace.
	Mounts []BindMount `json:"mounts,omitempty"`
	// Command is the harness argv.
	Command []string `json:"command"`
	Env     []string `json:"env,omitempty"`
	Dir     string   `json:"dir,omitempty"`
	// UID/GID are applied after mounts and confinement (rootful mode).
	UID int `json:"uid,omitempty"`
	GID int `json:"gid,omitempty"`
	// Rootless skips setuid (uid 0 is mapped to the host user).
	Rootless bool `json:"rootless,omitempty"`
	// Seccomp installs the defense-in-depth denylist.
	Seccomp bool `json:"seccomp,omitempty"`
	// Network is the egress profile (offline|broker-only|restricted-development|
	// unrestricted-legacy). Empty defaults to offline for local agents.
	Network string `json:"network,omitempty"`
	// BrokerSocket exposes the broker unix socket on loopback TCP inside the
	// netns (broker-only profile). BrokerListen defaults to 127.0.0.1:8787.
	BrokerSocket string `json:"broker_socket,omitempty"`
	BrokerListen string `json:"broker_listen,omitempty"`
	// Rootfs is an optional prepared base rootfs (ADR 0004). When set, the
	// helper mounts an overlay, binds the agent dirs inside it and chroots.
	Rootfs string `json:"rootfs,omitempty"`
	// OverlayDir is the host directory for upper/work/merged of the overlay.
	OverlayDir string `json:"overlay_dir,omitempty"`
	// Forwards expose TCP targets inside the netns through unix sockets.
	Forwards []ForwardSpec `json:"forwards,omitempty"`
	// RAGBridgeSocket is the per-agent daemon RAG unix socket; the init
	// starts a root forwarder child exposing it on loopback TCP inside the
	// agent netns (RAGBridgeListen).
	RAGBridgeSocket string `json:"rag_bridge_socket,omitempty"`
	RAGBridgeListen string `json:"rag_bridge_listen,omitempty"`
}

// BindMount mounts Source at Target. ReadOnly remounts it read-only.
type BindMount struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readonly,omitempty"`
}
