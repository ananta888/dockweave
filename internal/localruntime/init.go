package localruntime

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// RunInit is the body of dockweave-local-init. It runs inside the namespaces
// created by the supervisor, sets up mounts and confinement, then starts the
// harness as a child and returns its exit code.
func RunInit(spec InitSpec) (int, error) {
	if len(spec.Command) == 0 {
		return 0, errors.New("init spec: command is required")
	}
	if err := setupNetwork(spec.Network); err != nil {
		return 0, err
	}
	var brokerFwd *exec.Cmd
	if spec.BrokerSocket != "" {
		// The forwarder must dial the broker socket with root privileges; the
		// main init process drops to the agent UID later. Run it as a separate
		// root helper in the same netns, before the mount/chroot changes.
		var err error
		brokerFwd, err = startForwarderChild(spec.BrokerListen, spec.BrokerSocket)
		if err != nil {
			return 0, err
		}
		defer func() {
			if brokerFwd.Process != nil {
				_ = brokerFwd.Process.Kill()
				_, _ = brokerFwd.Process.Wait()
			}
		}()
	}
	var ragFwd *exec.Cmd
	if spec.RAGBridgeSocket != "" {
		if spec.RAGBridgeListen == "" {
			return 0, errors.New("init spec: rag_bridge_listen is required with rag_bridge_socket")
		}
		var err error
		ragFwd, err = startForwarderChild(spec.RAGBridgeListen, spec.RAGBridgeSocket)
		if err != nil {
			return 0, err
		}
		defer func() {
			if ragFwd.Process != nil {
				_ = ragFwd.Process.Kill()
				_, _ = ragFwd.Process.Wait()
			}
		}()
	}
	prefix, err := setupRootfs(spec)
	if err != nil {
		return 0, err
	}
	if err := setupMounts(spec.Mounts, spec.Rootless, prefix); err != nil {
		return 0, err
	}
	if prefix != "" {
		if err := unix.Chroot(prefix); err != nil {
			return 0, fmt.Errorf("chroot %q: %w", prefix, err)
		}
		if err := unix.Chdir("/"); err != nil {
			return 0, fmt.Errorf("chdir / after chroot: %w", err)
		}
	}
	// Start filesystem forwarders after mounts/chroot: their unix sockets must
	// live in the final /memory view, not the pre-mount root.
	for _, f := range spec.Forwards {
		fwd, err := StartUnixForwarder(f.Socket, f.Target)
		if err != nil {
			return 0, err
		}
		defer fwd.Close()
	}
	if err := SetNoNewPrivs(); err != nil {
		return 0, err
	}
	if len(spec.Dirs) > 0 {
		if err := ApplyLandlock(spec.Dirs, 0); err != nil {
			return 0, err
		}
	}
	if spec.Seccomp {
		if err := InstallSeccompDenylist(); err != nil {
			return 0, err
		}
	}
	if !spec.Rootless {
		if spec.UID <= 0 || spec.GID <= 0 {
			return 0, errors.New("init spec: rootful mode requires uid/gid")
		}
		// setgroups/setgid/setuid need CAP_SETGID/CAP_SETUID, so they must run
		// before the capability drop.
		if err := unix.Setgroups(nil); err != nil {
			return 0, fmt.Errorf("setgroups: %w", err)
		}
		if err := unix.Setgid(spec.GID); err != nil {
			return 0, fmt.Errorf("setgid: %w", err)
		}
		if err := unix.Setuid(spec.UID); err != nil {
			return 0, fmt.Errorf("setuid: %w", err)
		}
	}
	if err := DropCapabilities(); err != nil {
		return 0, err
	}
	if spec.Dir != "" {
		if err := os.Chdir(spec.Dir); err != nil {
			return 0, fmt.Errorf("chdir %q: %w", spec.Dir, err)
		}
	}
	return runChild(spec)
}

func setupMounts(mounts []BindMount, rootless bool, prefix string) error {
	if rootless {
		if len(mounts) > 0 {
			return errors.New("bind mounts require the rootful local mode")
		}
		// No new mounts are created; propagation is irrelevant and the
		// unprivileged mount namespace may not allow a private remount.
		return nil
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make mounts private: %w", err)
	}
	if len(mounts) == 0 {
		return nil
	}
	for _, m := range mounts {
		target := m.Target
		if prefix != "" {
			target = filepath.Join(prefix, m.Target)
		}
		if m.Source == "" || target == "" {
			return errors.New("bind mount needs source and target")
		}
		if !filepath.IsAbs(m.Source) || !filepath.IsAbs(target) {
			return fmt.Errorf("bind mount paths must be absolute: %q -> %q", m.Source, target)
		}
		if err := checkMountTarget(target); err != nil {
			return err
		}
		if err := os.MkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("create mount target %q: %w", target, err)
		}
		if err := unix.Mount(m.Source, target, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("bind %q -> %q: %w", m.Source, target, err)
		}
		if m.ReadOnly {
			if err := unix.Mount("", target, "",
				unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY, ""); err != nil {
				return fmt.Errorf("remount %q read-only: %w", target, err)
			}
		}
	}
	return nil
}

// checkMountTarget rejects targets that are relative, root, or traversing.
func checkMountTarget(target string) error {
	if !filepath.IsAbs(target) || target == "/" || strings.Contains(target, "..") {
		return fmt.Errorf("unsafe bind mount target %q", target)
	}
	return nil
}

func startForwarderChild(listen, socket string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(),
		"DOCKWEAVE_FORWARD_LISTEN="+listen,
		"DOCKWEAVE_FORWARD_SOCKET="+socket)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start broker forwarder: %w", err)
	}
	return cmd, nil
}

// setupRootfs mounts a read-only base rootfs with a per-agent overlay and
// returns the merged directory that becomes the new root. Empty Rootfs means
// the "reduced" mode (host filesystem with bind mounts).
func setupRootfs(spec InitSpec) (string, error) {
	if spec.Rootfs == "" {
		return "", nil
	}
	if spec.Rootless {
		return "", errors.New("base rootfs requires the rootful local mode")
	}
	rf := Rootfs{Dir: spec.Rootfs}
	if err := rf.Validate(); err != nil {
		return "", err
	}
	if spec.OverlayDir == "" {
		return "", errors.New("rootfs overlay_dir is required")
	}
	if strings.ContainsAny(spec.Rootfs+spec.OverlayDir, ",\n") {
		return "", errors.New("rootfs paths must not contain commas or newlines")
	}
	upper := filepath.Join(spec.OverlayDir, "upper")
	work := filepath.Join(spec.OverlayDir, "work")
	merged := filepath.Join(spec.OverlayDir, "merged")
	// The merged root must be traversable by the agent after chroot (0755).
	// upper/work stay private to the helper.
	for _, d := range []string{upper, work, merged} {
		mode := os.FileMode(0o700)
		if d != work {
			mode = 0o755
		}
		if err := os.MkdirAll(d, mode); err != nil {
			return "", fmt.Errorf("create overlay dir %q: %w", d, err)
		}
		if err := os.Chmod(d, mode); err != nil {
			return "", fmt.Errorf("chmod overlay dir %q: %w", d, err)
		}
	}
	opts := fmt.Sprintf("lowerdir=%s,upperdir=%s,workdir=%s", spec.Rootfs, upper, work)
	if err := unix.Mount("overlay", merged, "overlay", 0, opts); err != nil {
		return "", fmt.Errorf("mount overlay: %w", err)
	}
	// A usable root needs /proc, /dev and /sys. /dev/pts is a separate
	// mount on most hosts; bind it too when present.
	for _, p := range []string{"proc", "dev", "sys", "dev/pts"} {
		dst := filepath.Join(merged, p)
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return "", fmt.Errorf("create %q: %w", dst, err)
		}
		switch p {
		case "proc":
			if err := unix.Mount("proc", dst, "proc", 0, ""); err != nil {
				return "", fmt.Errorf("mount /proc: %w", err)
			}
		default:
			src := filepath.Join("/", p)
			if _, err := os.Stat(src); err != nil {
				continue
			}
			if err := unix.Mount(src, dst, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
				return "", fmt.Errorf("bind %s: %w", src, err)
			}
		}
	}
	return merged, nil
}

func runChild(spec InitSpec) (int, error) {
	cmd := exec.Command(spec.Command[0], spec.Command[1:]...)
	cmd.Env = spec.Env
	cmd.Dir = spec.Dir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start harness: %w", err)
	}
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sigs)
	go func() {
		for sig := range sigs {
			_ = cmd.Process.Signal(sig)
		}
	}()
	err := cmd.Wait()
	reapChildren()
	return exitCode(err), nil
}

// reapChildren collects orphans that reparented to PID 1 in the PID
// namespace.
func reapChildren() {
	for {
		var ws unix.WaitStatus
		pid, err := unix.Wait4(-1, &ws, unix.WNOHANG, nil)
		if pid <= 0 || err != nil {
			return
		}
	}
}
