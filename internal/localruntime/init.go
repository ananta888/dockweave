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
	if err := setupMounts(spec.Mounts, spec.Rootless); err != nil {
		return 0, err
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
	if err := DropCapabilities(); err != nil {
		return 0, err
	}
	if !spec.Rootless {
		if spec.UID <= 0 || spec.GID <= 0 {
			return 0, errors.New("init spec: rootful mode requires uid/gid")
		}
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
	if spec.Dir != "" {
		if err := os.Chdir(spec.Dir); err != nil {
			return 0, fmt.Errorf("chdir %q: %w", spec.Dir, err)
		}
	}
	return runChild(spec)
}

func setupMounts(mounts []BindMount, rootless bool) error {
	if len(mounts) == 0 && rootless {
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
	if rootless {
		return errors.New("bind mounts require the rootful local mode")
	}
	for _, m := range mounts {
		if m.Source == "" || m.Target == "" {
			return errors.New("bind mount needs source and target")
		}
		if !filepath.IsAbs(m.Source) || !filepath.IsAbs(m.Target) {
			return fmt.Errorf("bind mount paths must be absolute: %q -> %q", m.Source, m.Target)
		}
		if strings.Contains(m.Target, "..") || m.Target == "/" {
			return fmt.Errorf("unsafe bind mount target %q", m.Target)
		}
		if err := os.MkdirAll(m.Target, 0o755); err != nil {
			return fmt.Errorf("create mount target %q: %w", m.Target, err)
		}
		if err := unix.Mount(m.Source, m.Target, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("bind %q -> %q: %w", m.Source, m.Target, err)
		}
		if m.ReadOnly {
			if err := unix.Mount("", m.Target, "",
				unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY, ""); err != nil {
				return fmt.Errorf("remount %q read-only: %w", m.Target, err)
			}
		}
	}
	return nil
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
