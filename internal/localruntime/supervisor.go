package localruntime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// StartOptions configures one supervised local agent process.
type StartOptions struct {
	Command []string
	Env     []string
	Dir     string
	// Rootless uses an unprivileged user namespace; rootful requires UID/GID.
	Rootless bool
	UID      int
	GID      int
	// HelperPath enables the local-init helper (mounts/confinement).
	HelperPath string
	HelperSpec *InitSpec
	// Limits (zero disables). RequireCgroup fails closed when cgroup v2 is not
	// writable; without it the limits are best effort.
	CPUCores      float64
	MemoryMB      int64
	Pids          int64
	CgroupRoot    string
	RequireCgroup bool
	// Network is the egress profile passed to the launcher/helper.
	Network string
	// Interactive keeps the main harness on a retained PTY (native sessions,
	// local terminal attach).
	Interactive bool
}

// Supervisor owns one local agent: layout, log file, cgroup and process.
type Supervisor struct {
	Layout Layout

	mu     sync.Mutex
	proc   *Process
	inter  *Interactive
	cgroup *Cgroup
	log    *os.File
}

// Start ensures the layout, opens the log, applies cgroup limits (when
// configured) and starts the process.
func (s *Supervisor) Start(opts StartOptions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc != nil && !s.proc.Exited() {
		return errors.New("local supervisor: already running")
	}
	if len(opts.Command) == 0 && opts.HelperPath == "" {
		return errors.New("local supervisor: command or helper is required")
	}
	if err := s.Layout.Ensure(opts.UID, opts.GID); err != nil {
		return err
	}
	if err := os.MkdirAll(s.Layout.Run, 0o700); err != nil {
		return fmt.Errorf("create run dir: %w", err)
	}
	if opts.Interactive {
		var cg *Cgroup
		if opts.CgroupRoot != "" || opts.RequireCgroup {
			var err error
			cg, err = NewCgroupManager(opts.CgroupRoot).Create(filepath.Base(s.Layout.Root))
			if err != nil {
				if opts.RequireCgroup {
					return fmt.Errorf("cgroup required but unavailable: %w", err)
				}
				cg = nil
			} else if err := cg.SetLimits(opts.CPUCores, opts.MemoryMB, opts.Pids); err != nil {
				if opts.RequireCgroup {
					_ = cg.Remove()
					return fmt.Errorf("set cgroup limits: %w", err)
				}
			}
		}
		inter, err := StartInteractive(ProcessSpec{
			Command:    opts.Command,
			Env:        opts.Env,
			Dir:        opts.Dir,
			Rootless:   opts.Rootless,
			UID:        opts.UID,
			GID:        opts.GID,
			HelperPath: opts.HelperPath,
			HelperSpec: opts.HelperSpec,
			Network:    opts.Network,
		}, s.Layout.LogPath())
		if err != nil {
			if cg != nil {
				_ = cg.Remove()
			}
			return err
		}
		if cg != nil {
			if err := cg.AddPID(inter.PID()); err != nil && opts.RequireCgroup {
				_ = inter.Stop(2 * time.Second)
				_ = cg.Remove()
				return fmt.Errorf("add agent pid to cgroup: %w", err)
			}
		}
		s.inter = inter
		s.cgroup = cg
		state := RunState{AgentID: filepath.Base(s.Layout.Root), PID: inter.PID(), Started: time.Now().UTC(), Rootless: opts.Rootless}
		if tick, ok := procStartTick(inter.PID()); ok {
			state.StartTick = tick
		}
		_ = writeRunState(s.Layout, state)
		return nil
	}
	log, err := os.OpenFile(s.Layout.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open agent log: %w", err)
	}

	if opts.CgroupRoot != "" || opts.RequireCgroup {
		cg, err := NewCgroupManager(opts.CgroupRoot).Create(filepath.Base(s.Layout.Root))
		if err != nil {
			log.Close()
			if opts.RequireCgroup {
				return fmt.Errorf("cgroup required but unavailable: %w", err)
			}
		} else {
			s.cgroup = cg
			if err := cg.SetLimits(opts.CPUCores, opts.MemoryMB, opts.Pids); err != nil {
				if opts.RequireCgroup {
					log.Close()
					_ = cg.Remove()
					return fmt.Errorf("set cgroup limits: %w", err)
				}
			}
		}
	}

	proc, err := Start(ProcessSpec{
		Command:    opts.Command,
		Env:        opts.Env,
		Dir:        opts.Dir,
		Rootless:   opts.Rootless,
		UID:        opts.UID,
		GID:        opts.GID,
		Log:        log,
		HelperPath: opts.HelperPath,
		HelperSpec: opts.HelperSpec,
		Network:    opts.Network,
	})
	if err != nil {
		log.Close()
		if s.cgroup != nil {
			_ = s.cgroup.Remove()
			s.cgroup = nil
		}
		return err
	}
	if s.cgroup != nil {
		if err := s.cgroup.AddPID(proc.PID()); err != nil && opts.RequireCgroup {
			_ = proc.Stop(2 * time.Second)
			_ = s.cgroup.Remove()
			s.cgroup = nil
			log.Close()
			return fmt.Errorf("add agent pid to cgroup: %w", err)
		}
	}
	s.proc = proc
	s.log = log
	state := RunState{
		AgentID:  filepath.Base(s.Layout.Root),
		PID:      proc.PID(),
		Started:  time.Now().UTC(),
		Rootless: opts.Rootless,
	}
	if tick, ok := procStartTick(proc.PID()); ok {
		state.StartTick = tick
	}
	_ = writeRunState(s.Layout, state)
	return nil
}

// Running reports whether the supervised process is alive.
func (s *Supervisor) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inter != nil {
		return !s.inter.Exited()
	}
	return s.proc != nil && !s.proc.Exited()
}

// PID returns the host PID (0 when not running).
func (s *Supervisor) PID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inter != nil {
		return s.inter.PID()
	}
	if s.proc == nil {
		return 0
	}
	return s.proc.PID()
}

// InteractiveSession returns the retained PTY session when started
// interactively.
func (s *Supervisor) InteractiveSession() *Interactive {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inter
}

// Wait blocks until the process exits and returns its exit code.
func (s *Supervisor) Wait() int {
	s.mu.Lock()
	p, inter := s.proc, s.inter
	s.mu.Unlock()
	if inter != nil {
		return inter.Wait()
	}
	if p == nil {
		return -1
	}
	return p.Wait()
}

// Stop terminates the process group, waits for the cgroup to drain and
// removes the cgroup. The layout and logs are kept.
func (s *Supervisor) Stop(grace time.Duration) error {
	s.mu.Lock()
	p, cg, log, inter := s.proc, s.cgroup, s.log, s.inter
	s.proc, s.cgroup, s.log, s.inter = nil, nil, nil, nil
	s.mu.Unlock()

	var errs []error
	if inter != nil {
		if err := inter.Stop(grace); err != nil {
			errs = append(errs, err)
		}
	}
	if p != nil {
		if err := p.Stop(grace); err != nil {
			errs = append(errs, err)
		}
	}
	if cg != nil {
		// Give the kernel a moment to release the last task.
		for i := 0; i < 20; i++ {
			if err := cg.Remove(); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
			if i == 19 {
				errs = append(errs, fmt.Errorf("remove cgroup %s", cg.Path))
			}
		}
	}
	if log != nil {
		_ = log.Close()
	}
	removeRunState(s.Layout)
	return errors.Join(errs...)
}

// LastLog returns the tail of the agent log (up to max bytes).
func (s *Supervisor) LastLog(max int) (string, error) {
	if max <= 0 {
		max = 64 << 10
	}
	b, err := os.ReadFile(s.Layout.LogPath())
	if err != nil {
		return "", err
	}
	if len(b) > max {
		b = b[len(b)-max:]
	}
	return string(b), nil
}
