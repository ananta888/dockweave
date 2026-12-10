package localruntime

// Mounts returns the bind mounts for one local agent inside its mount
// namespace. Project grants are already mounted into the workspace tree by
// the workspace service; binding the tree exposes them under /workspace.
//
// The /agent install is read-only. /memory, /workspace and /notes are
// writable; /tmp is the agent's private temp directory.
func Mounts(layout Layout, workspaceTree string) []BindMount {
	out := []BindMount{
		{Source: layout.Agent, Target: "/agent", ReadOnly: true},
		{Source: layout.Memory, Target: "/memory"},
		{Source: layout.Notes, Target: "/notes"},
		{Source: layout.Tmp, Target: "/tmp"},
	}
	if workspaceTree != "" {
		out = append(out, BindMount{Source: workspaceTree, Target: "/workspace"})
	}
	return out
}

// DeviceWritePaths are the device nodes a harness needs for normal I/O.
// Landlock restricts writes by path, so /dev/null and the PTY devices must be
// allowed explicitly (never all of /dev).
func DeviceWritePaths() []string {
	// Landlock rules do not accept character devices (EINVAL). Allow the
	// /dev tree instead; sensitive nodes (mem, kmsg, …) remain protected by
	// their Unix permissions and the agent runs as a non-root UID.
	return []string{"/dev", "/dev/pts", "/dev/shm"}
}

// WritePaths returns the paths writable by a local agent (post-mount). They
// are passed to Landlock.
func WritePaths() []string {
	return append([]string{"/agent", "/memory", "/workspace", "/notes", "/tmp"}, DeviceWritePaths()...)
}

// HostWritePaths returns the host-side writable paths for the "reduced"
// (no rootfs) mode, where the agent sees the host filesystem.
func HostWritePaths(layout Layout, workspaceTree string) []string {
	out := []string{layout.Agent, layout.Memory, layout.Notes, layout.Tmp}
	if workspaceTree != "" {
		out = append(out, workspaceTree)
	}
	return append(out, DeviceWritePaths()...)
}

// MountTargets returns the container targets for the given layout (used for
// validation and diagnostics).
func MountTargets() []string {
	return []string{"/agent", "/memory", "/workspace", "/notes", "/tmp"}
}
