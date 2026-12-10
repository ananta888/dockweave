package localruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// PTY is an interactive process started on a pseudo-terminal. It implements
// io.ReadWriteCloser (the terminal stream) and exposes resize/stop.
type PTY struct {
	ptmx    *os.File
	cmd     *exec.Cmd
	pid     int
	spec    string // temporary init spec file, if any
	done    chan struct{}
	err     error
	mu      sync.Mutex
	stopped bool
}

// StartPTY starts a local process on a PTY. In helper mode the init spec is
// passed through a temporary file because stdin is the terminal.
func StartPTY(spec ProcessSpec) (*PTY, error) {
	if len(spec.Command) == 0 && spec.HelperPath == "" {
		return nil, errors.New("localruntime: command or helper is required")
	}
	ptmx, tty, err := pty.Open()
	if err != nil {
		return nil, fmt.Errorf("open pty: %w", err)
	}

	var cmd *exec.Cmd
	var specFile string
	if spec.HelperPath != "" {
		if spec.HelperSpec == nil {
			tty.Close()
			ptmx.Close()
			return nil, errors.New("localruntime: helper spec is required")
		}
		data, err := json.Marshal(spec.HelperSpec)
		if err != nil {
			tty.Close()
			ptmx.Close()
			return nil, err
		}
		f, err := os.CreateTemp("", "dockweave-init-*.json")
		if err != nil {
			tty.Close()
			ptmx.Close()
			return nil, err
		}
		if err := f.Chmod(0o600); err != nil {
			f.Close()
			os.Remove(f.Name())
			tty.Close()
			ptmx.Close()
			return nil, err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			os.Remove(f.Name())
			tty.Close()
			ptmx.Close()
			return nil, err
		}
		f.Close()
		specFile = f.Name()
		cmd = exec.Command(spec.HelperPath)
		cmd.Env = append(os.Environ(), "DOCKWEAVE_INIT_SPEC="+specFile)
		// spec.Dir is created/mounted inside the helper's namespace.
	} else {
		cmd = exec.Command(spec.Command[0], spec.Command[1:]...)
		cmd.Env = spec.Env
		cmd.Dir = spec.Dir
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty

	attr := &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWNS | syscall.CLONE_NEWPID |
			syscall.CLONE_NEWUTS | syscall.CLONE_NEWIPC,
		Pdeathsig: syscall.SIGKILL,
		Setsid:    true,
		Setctty:   true,
		Ctty:      0,
	}
	if UsesNetNamespace(spec.Network) {
		attr.Cloneflags |= syscall.CLONE_NEWNET
	}
	if spec.Rootless {
		attr.Cloneflags |= syscall.CLONE_NEWUSER
		attr.UidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}}
		attr.GidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}
		attr.GidMappingsEnableSetgroups = false
	} else if spec.HelperPath == "" {
		if spec.UID <= 0 || spec.GID <= 0 {
			tty.Close()
			ptmx.Close()
			if specFile != "" {
				os.Remove(specFile)
			}
			return nil, errors.New("localruntime: rootful start requires a per-agent uid/gid")
		}
		attr.Credential = &syscall.Credential{Uid: uint32(spec.UID), Gid: uint32(spec.GID)}
	}
	cmd.SysProcAttr = attr

	if err := cmd.Start(); err != nil {
		tty.Close()
		ptmx.Close()
		if specFile != "" {
			os.Remove(specFile)
		}
		return nil, fmt.Errorf("start pty process: %w", err)
	}
	tty.Close()
	p := &PTY{ptmx: ptmx, cmd: cmd, pid: cmd.Process.Pid, spec: specFile, done: make(chan struct{})}
	go func() { p.err = cmd.Wait(); close(p.done) }()
	return p, nil
}

// Read reads terminal output.
func (p *PTY) Read(b []byte) (int, error) { return p.ptmx.Read(b) }

// Write writes terminal input.
func (p *PTY) Write(b []byte) (int, error) { return p.ptmx.Write(b) }

// Close closes the PTY side (the process may keep running).
func (p *PTY) Close() error { return p.ptmx.Close() }

// Resize changes the terminal window size.
func (p *PTY) Resize(rows, cols int) error {
	if rows <= 0 || cols <= 0 {
		return errors.New("invalid terminal size")
	}
	return pty.Setsize(p.ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
}

// PID returns the host PID of the PTY process.
func (p *PTY) PID() int { return p.pid }

// Exited reports whether the process has exited.
func (p *PTY) Exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// Wait blocks until the process exits and returns its exit code.
func (p *PTY) Wait() int {
	<-p.done
	p.cleanup()
	return exitCode(p.err)
}

// Stop terminates the process group and closes the PTY.
func (p *PTY) Stop(grace time.Duration) error {
	p.mu.Lock()
	if p.stopped {
		p.mu.Unlock()
		return nil
	}
	p.stopped = true
	p.mu.Unlock()

	if !p.Exited() {
		_ = syscall.Kill(-p.pid, syscall.SIGTERM)
		select {
		case <-p.done:
		case <-time.After(grace):
			_ = syscall.Kill(-p.pid, syscall.SIGKILL)
			select {
			case <-p.done:
			case <-time.After(5 * time.Second):
			}
		}
	}
	_ = p.ptmx.Close()
	p.cleanup()
	return nil
}

func (p *PTY) cleanup() {
	if p.spec != "" {
		_ = os.Remove(p.spec)
		p.spec = ""
	}
}
