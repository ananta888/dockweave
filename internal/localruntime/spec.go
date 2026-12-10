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
	// Rootfs is an optional prepared base rootfs (ADR 0004). When set, the
	// helper mounts an overlay, binds the agent dirs inside it and chroots.
	Rootfs string `json:"rootfs,omitempty"`
	// OverlayDir is the host directory for upper/work/merged of the overlay.
	OverlayDir string `json:"overlay_dir,omitempty"`
}

// BindMount mounts Source at Target. ReadOnly remounts it read-only.
type BindMount struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readonly,omitempty"`
}
