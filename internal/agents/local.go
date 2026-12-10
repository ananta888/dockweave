package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ananta888/dockweave/internal/localruntime"
	"github.com/ananta888/dockweave/internal/model"
)

const localCIDPrefix = "local:"

// startLocal starts a local agent through the local-init helper and the
// supervisor. It is fail-closed: missing capabilities, helper or requested
// rootfs abort the start.
func (s *Service) startLocal(ctx context.Context, a *model.Agent, actor string, env []string) (*model.Agent, error) {
	if !s.LocalEnabled {
		return nil, errors.New("local execution backend is disabled (set LOCAL_ENABLED=true)")
	}
	if err := localruntime.Detect().Ready(a.Local.Isolation); err != nil {
		return nil, fmt.Errorf("local backend not ready: %w", err)
	}
	if pid := localPID(a.ContainerID); pid > 0 && syscall.Kill(pid, 0) == nil {
		a.State = model.AgentRunning
		return a, nil
	}
	rootless := a.Local.Isolation == "rootless"
	layout := localruntime.NewLayout(s.LocalRoot, a.ID)
	uid, gid := a.UID, a.GID
	if rootless {
		uid, gid = os.Getuid(), os.Getgid()
	}
	if err := layout.Ensure(uid, gid); err != nil {
		return nil, err
	}
	if err := s.Mounts.PrepareAgentTree(a.ID); err != nil {
		return nil, fmt.Errorf("prepare workspace tree: %w", err)
	}
	workspace := s.Mounts.WorkspaceTree(a.ID)

	helper := s.LocalHelperPath
	if helper == "" {
		helper = "dockweave-local-init"
	}
	if p, err := exec.LookPath(helper); err == nil {
		helper = p
	} else if _, statErr := os.Stat(helper); statErr != nil {
		return nil, fmt.Errorf("local init helper not found: %s", helper)
	}

	spec := &localruntime.InitSpec{
		Command:  a.Command,
		Env:      env,
		UID:      a.UID,
		GID:      a.GID,
		Rootless: rootless,
		Seccomp:  true,
	}
	opts := localruntime.StartOptions{
		Command:       a.Command,
		Env:           env,
		Rootless:      rootless,
		UID:           a.UID,
		GID:           a.GID,
		HelperPath:    helper,
		HelperSpec:    spec,
		CPUCores:      a.CPULimit,
		MemoryMB:      a.MemoryMB,
		CgroupRoot:    s.LocalCgroupRoot,
		RequireCgroup: s.LocalRequireCgroup,
	}
	if rootless {
		spec.Dirs = localruntime.HostWritePaths(layout, workspace)
		spec.Dir = workspace
		opts.Dir = workspace
		opts.UID, opts.GID = 0, 0
		spec.Env = appendDefaultEnv(env, "HOME", layout.Memory)
	} else {
		spec.Dirs = localruntime.WritePaths()
		spec.Dir = "/workspace"
		spec.Mounts = localruntime.Mounts(layout, workspace)
		spec.Env = appendDefaultEnv(env, "HOME", "/memory")
		opts.Dir = "/workspace"
		rootfs := a.Local.Rootfs
		if rootfs == "" {
			rootfs = s.LocalBaseRootfs
		}
		if rootfs != "" {
			if _, err := os.Stat(rootfs); err == nil {
				rf := localruntime.Rootfs{Dir: rootfs}
				if err := rf.Validate(); err != nil {
					return nil, err
				}
				spec.Rootfs = rootfs
				spec.OverlayDir = filepath.Join(layout.Run, "overlay")
			} else if a.Local.Rootfs != "" {
				return nil, fmt.Errorf("requested local rootfs %q is missing", rootfs)
			}
		}
	}

	sup := &localruntime.Supervisor{Layout: layout}
	opts.Env = spec.Env
	if err := sup.Start(opts); err != nil {
		return nil, fmt.Errorf("start local agent: %w", err)
	}
	cid := localCIDPrefix + strconv.Itoa(sup.PID())
	if err := s.Store.UpdateAgentState(ctx, a.ID, model.AgentRunning, cid); err != nil {
		_ = sup.Stop(2 * time.Second)
		return nil, err
	}
	a.State, a.ContainerID = model.AgentRunning, cid
	s.event(ctx, model.EventAgentStarted, actor, a.ID,
		fmt.Sprintf("local pid %d (rootless=%v, rootfs=%q)", sup.PID(), rootless, spec.Rootfs))
	return a, nil
}

// stopLocal terminates a locally running agent and removes its cgroup.
func (s *Service) stopLocal(ctx context.Context, a *model.Agent, actor string) error {
	if pid := localPID(a.ContainerID); pid > 0 {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	if s.LocalCgroupRoot != "" {
		_ = localruntime.NewCgroupManager(s.LocalCgroupRoot).RemoveAgent(a.ID)
	}
	if err := s.Store.UpdateAgentState(ctx, a.ID, model.AgentStopped, ""); err != nil {
		return err
	}
	s.event(ctx, model.EventAgentStopped, actor, a.ID, "local process stopped")
	return nil
}

func localPID(cid string) int {
	if !strings.HasPrefix(cid, localCIDPrefix) {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimPrefix(cid, localCIDPrefix))
	if err != nil {
		return 0
	}
	return pid
}
