package localruntime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// ProcessSpec describes one local harness process.
type ProcessSpec struct {
	Command []string
	Env     []string
	Dir     string
	// Rootless runs in an unprivileged user namespace (uid 0 inside).
	// Rootful uses the agent's UID/GID via setuid after the clone.
	Rootless bool
	UID      int
	GID      int
	Log      io.Writer
	// Network selects the egress profile; empty means host network for the
	// direct launcher. The local-init path applies offline by default.
	Network string
	// HelperPath, when set, is executed instead of Command; HelperSpec is
	// written to its stdin. The helper sets up mounts/confinement and starts
	// the harness. In helper mode UID/GID are applied by the helper.
	HelperPath string
	HelperSpec *InitSpec
}

// Process is a started local harness.
type Process struct {
	cmd   *exec.Cmd
	pid   int
	start time.Time
	done  chan struct{}
	err   error
}

// Start launches the process in private mount/PID/UTS/IPC namespaces. The
// process is PID 1 in its PID namespace; callers that need reaping must wrap
// it (a later milestone adds a supervisor/init).
func Start(spec ProcessSpec) (*Process, error) {
	if len(spec.Command) == 0 && spec.HelperPath == "" {
		return nil, errors.New("localruntime: command is required")
	}
	var cmd *exec.Cmd
	if spec.HelperPath != "" {
		if spec.HelperSpec == nil {
			return nil, errors.New("localruntime: helper spec is required with a helper")
		}
		data, err := json.Marshal(spec.HelperSpec)
		if err != nil {
			return nil, fmt.Errorf("marshal helper spec: %w", err)
		}
		cmd = exec.Command(spec.HelperPath)
		cmd.Stdin = bytes.NewReader(data)
		// The helper sets up mounts/chroot and chdirs to spec.Dir itself; the
		// parent must not require that path to exist yet.
	} else {
		cmd = exec.Command(spec.Command[0], spec.Command[1:]...)
		cmd.Dir = spec.Dir
		cmd.Env = spec.Env
	}
	if spec.Log != nil {
		cmd.Stdout = spec.Log
		cmd.Stderr = spec.Log
	} else {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}

	attr := &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWNS | syscall.CLONE_NEWPID |
			syscall.CLONE_NEWUTS | syscall.CLONE_NEWIPC,
		Pdeathsig: syscall.SIGKILL,
		Setpgid:   true,
	}
	if UsesNetNamespace(spec.Network) {
		attr.Cloneflags |= syscall.CLONE_NEWNET
	}
	if spec.Rootless {
		attr.Cloneflags |= syscall.CLONE_NEWUSER
		attr.UidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}}
		attr.GidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}
		attr.GidMappingsEnableSetgroups = false
	} else {
		if !spec.Rootless && spec.HelperPath == "" {
			if spec.UID <= 0 || spec.GID <= 0 {
				return nil, errors.New("localruntime: rootful start requires a per-agent uid/gid")
			}
			attr.Credential = &syscall.Credential{Uid: uint32(spec.UID), Gid: uint32(spec.GID)}
		}
	}
	cmd.SysProcAttr = attr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start local process: %w", err)
	}
	p := &Process{cmd: cmd, pid: cmd.Process.Pid, start: time.Now(), done: make(chan struct{})}
	go func() { p.err = cmd.Wait(); close(p.done) }()
	return p, nil
}

// PID returns the host PID of the process (namespace PID 1).
func (p *Process) PID() int { return p.pid }

// Exited reports whether the process has already exited.
func (p *Process) Exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// Wait blocks until the process exits and returns its exit code. A signal
// termination is reported as 128+signal.
func (p *Process) Wait() int {
	<-p.done
	return exitCode(p.err)
}

// Stop sends SIGTERM to the process group, waits for grace, then sends
// SIGKILL. It is idempotent.
func (p *Process) Stop(grace time.Duration) error {
	if p.Exited() {
		return nil
	}
	_ = syscall.Kill(-p.pid, syscall.SIGTERM)
	select {
	case <-p.done:
		return nil
	case <-time.After(grace):
	}
	_ = syscall.Kill(-p.pid, syscall.SIGKILL)
	select {
	case <-p.done:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("local process %d did not exit after SIGKILL", p.pid)
	}
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
			if ws.Signaled() {
				return 128 + int(ws.Signal())
			}
			return ws.ExitStatus()
		}
	}
	return -1
}
