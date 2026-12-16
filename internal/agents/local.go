package agents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ananta888/dockweave/internal/knowledge"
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
	netProfile := localruntime.NormalizeNetwork(string(a.NetworkProfile))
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
	// The workspace tree root is created daemon-owned; the local agent needs
	// to create files in /workspace (project grants keep their own perms).
	_ = os.Chown(workspace, uid, gid)
	_ = os.Chmod(workspace, 0o755)
	if err := s.materializeConfigInto(ctx, a, layout.Agent, layout.Memory); err != nil {
		return nil, fmt.Errorf("materialize local config: %w", err)
	}

	homeBase := "/memory"
	scriptPath := filepath.Join(layout.Memory, ".dockweave", "local-members.sh")
	runScript := "/memory/.dockweave/local-members.sh"
	if rootless {
		homeBase = layout.Memory
		runScript = scriptPath
	}
	if len(a.Members) > 0 {
		if err := s.writeLocalLaunchScript(a, layout, workspace, homeBase, scriptPath, rootless); err != nil {
			return nil, err
		}
	}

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
		Network:  netProfile,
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
		Network:       netProfile,
	}
	if len(a.Members) > 0 {
		spec.Command = []string{"/bin/sh", runScript}
		opts.Command = spec.Command
	}
	if s.RAGEnabled {
		if s.RAGBridge == nil {
			return nil, errors.New("rag is enabled but no agent bridge is configured (fail closed)")
		}
		sock, _, err := s.RAGBridge(a.ID)
		if err != nil {
			return nil, fmt.Errorf("start rag agent bridge: %w", err)
		}
		if sock == "" {
			return nil, errors.New("rag agent bridge returned no socket (fail closed)")
		}
		port := 28787 + int(uidOffset(a.ID))%10000
		if !rootless && a.UID >= 200000 {
			port = 28787 + (a.UID-200000)%10000
		}
		listen := fmt.Sprintf("127.0.0.1:%d", port)
		spec.RAGBridgeSocket = sock
		spec.RAGBridgeListen = listen
		spec.Env = appendDefaultEnv(spec.Env, "DOCKWEAVE_RAG_URL", "http://"+listen)
		spec.Env = appendDefaultEnv(spec.Env, "DOCKWEAVE_RAG_ENABLED", "true")
		spec.Env = appendDefaultEnv(spec.Env, "DOCKWEAVE_RAG_AGENT_ID", a.ID)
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
		if s.KnowledgeDir != "" {
			if err := knowledge.Ensure(s.KnowledgeDir); err == nil {
				spec.Mounts = append(spec.Mounts, localruntime.BindMount{Source: s.KnowledgeDir, Target: "/knowledge"})
				spec.Dirs = append(spec.Dirs, "/knowledge")
				spec.Env = appendDefaultEnv(spec.Env, "DOCKWEAVE_KNOWLEDGE_DIR", "/knowledge")
			}
		}
		spec.Env = appendDefaultEnv(spec.Env, "HOME", "/memory")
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
	if netProfile == localruntime.NetworkBrokerOnly {
		if spec.Rootfs != "" {
			return nil, errors.New("broker-only with a base rootfs is not implemented yet (fail closed)")
		}
		if s.LocalBrokerSocket == "" {
			return nil, errors.New("broker-only requires LOCAL_BROKER_SOCKET")
		}
		if _, err := os.Stat(s.LocalBrokerSocket); err != nil {
			return nil, fmt.Errorf("broker-only: broker socket unavailable: %w", err)
		}
		spec.BrokerSocket = s.LocalBrokerSocket
		spec.BrokerListen = "127.0.0.1:8787"
		spec.Env = append(spec.Env, "DOCKWEAVE_BROKER_BASE_URL=http://127.0.0.1:8787")
	}
	if a.Type == "opencode" {
		hostSock := filepath.Join(layout.Memory, ".dockweave", "opencode.sock")
		if err := os.MkdirAll(filepath.Dir(hostSock), 0o755); err != nil {
			return nil, err
		}
		_ = os.Remove(hostSock)
		sock := hostSock
		if !rootless {
			sock = "/memory/.dockweave/opencode.sock"
		}
		// Each local agent has its own opencode service port (4096 + uid - 200000)
		// because agents using the unrestricted-legacy profile share the host
		// network namespace and therefore 127.0.0.1.
		ocPort := 4096
		if !rootless && a.UID >= 200000 {
			ocPort = 14096 + a.UID - 200000
		}
		spec.Forwards = append(spec.Forwards, localruntime.ForwardSpec{Socket: sock, Target: fmt.Sprintf("127.0.0.1:%d", ocPort)})
	}

	sup := &localruntime.Supervisor{Layout: layout}
	opts.Env = spec.Env
	opts.Interactive = true
	if err := sup.Start(opts); err != nil {
		return nil, fmt.Errorf("start local agent: %w", err)
	}
	s.localMu.Lock()
	if s.localSups == nil {
		s.localSups = map[string]*localruntime.Supervisor{}
		s.localSessions = map[string]*localruntime.Interactive{}
	}
	s.localSups[a.ID] = sup
	if inter := sup.InteractiveSession(); inter != nil {
		s.localSessions[a.ID] = inter
	}
	s.localMu.Unlock()
	cid := localCIDPrefix + strconv.Itoa(sup.PID())
	if err := s.Store.UpdateAgentState(ctx, a.ID, model.AgentRunning, cid); err != nil {
		_ = sup.Stop(2 * time.Second)
		return nil, err
	}
	a.State, a.ContainerID = model.AgentRunning, cid
	s.eventLocal(ctx, model.EventAgentStarted, actor, a, a.Local.Isolation,
		fmt.Sprintf("local pid %d (rootless=%v, rootfs=%q)", sup.PID(), rootless, spec.Rootfs))
	return a, nil
}

// stopLocal terminates a locally running agent and removes its cgroup.
func uidOffset(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

func (s *Service) stopLocal(ctx context.Context, a *model.Agent, actor string) error {
	s.localMu.Lock()
	sup := s.localSups[a.ID]
	delete(s.localSups, a.ID)
	delete(s.localSessions, a.ID)
	s.localMu.Unlock()

	if sup != nil {
		if err := sup.Stop(10 * time.Second); err != nil {
			return err
		}
	} else if pid := localPID(a.ContainerID); pid > 0 {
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
	s.eventLocal(ctx, model.EventAgentStopped, actor, a, a.Local.Isolation, "local process stopped")
	return nil
}

// LocalMetrics returns cgroup metrics for a local agent.
func (s *Service) LocalMetrics(ctx context.Context, idOrName string) (localruntime.Metrics, error) {
	a, err := s.Store.GetAgent(ctx, idOrName)
	if err != nil {
		return localruntime.Metrics{}, err
	}
	if a.Backend != model.BackendLocal {
		return localruntime.Metrics{}, errors.New("agent is not using the local backend")
	}
	if s.LocalCgroupRoot == "" {
		return localruntime.Metrics{}, errors.New("local cgroup root is not configured")
	}
	return localruntime.NewCgroupManager(s.LocalCgroupRoot).Metrics(a.ID)
}

// StartLocalPTY starts an interactive PTY session for a local agent. A
// command starts a new session; without a command the agent's own command runs
// in a fresh session (it does not join the already running main process).
func (s *Service) StartLocalPTY(ctx context.Context, idOrName string, command []string, rows, cols int) (io.ReadWriteCloser, func(int, int), error) {
	a, err := s.Store.GetAgent(ctx, idOrName)
	if err != nil {
		return nil, nil, err
	}
	if a.Backend != model.BackendLocal || !s.LocalEnabled {
		return nil, nil, errors.New("agent is not a local agent or local backend is disabled")
	}
	if len(command) == 0 {
		// Join the agent's running main TUI when this daemon owns the session.
		s.localMu.Lock()
		inter := s.localSessions[a.ID]
		s.localMu.Unlock()
		if inter != nil && !inter.Exited() {
			if rows > 0 && cols > 0 {
				_ = inter.Resize(rows, cols)
			}
			stream, resize, err := inter.Attach()
			if err != nil {
				return nil, nil, err
			}
			return stream, resize, nil
		}
		// No live session (e.g. daemon restarted): fall back to a shell in the
		// agent's namespaces.
		command = []string{"/bin/sh"}
	}
	rootless := a.Local.Isolation == "rootless"
	layout := localruntime.NewLayout(s.LocalRoot, a.ID)
	uid, gid := a.UID, a.GID
	if rootless {
		uid, gid = os.Getuid(), os.Getgid()
	}
	if err := layout.Ensure(uid, gid); err != nil {
		return nil, nil, err
	}
	if err := s.Mounts.PrepareAgentTree(a.ID); err != nil {
		return nil, nil, err
	}
	workspace := s.Mounts.WorkspaceTree(a.ID)
	_ = os.Chown(workspace, uid, gid)
	_ = os.Chmod(workspace, 0o755)
	if err := s.materializeConfigInto(ctx, a, layout.Agent, layout.Memory); err != nil {
		return nil, nil, err
	}
	helper := s.LocalHelperPath
	if helper == "" {
		helper = "dockweave-local-init"
	}
	if p, err := exec.LookPath(helper); err == nil {
		helper = p
	} else if _, err := os.Stat(helper); err != nil {
		return nil, nil, fmt.Errorf("local init helper not found: %s", helper)
	}
	env := appendDefaultEnv(a.Env, "TERM", "xterm-256color")
	env = appendDefaultEnv(env, "PATH", "/usr/local/bin:/usr/bin:/bin")
	netProfile := localruntime.NormalizeNetwork(string(a.NetworkProfile))
	spec := &localruntime.InitSpec{
		Command: command, Env: env, UID: a.UID, GID: a.GID,
		Rootless: rootless, Seccomp: true, Network: netProfile,
	}
	opts := localruntime.ProcessSpec{
		Command: command, Env: env, Rootless: rootless, UID: a.UID, GID: a.GID,
		HelperPath: helper, HelperSpec: spec, Network: netProfile,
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
		if s.KnowledgeDir != "" {
			if err := knowledge.Ensure(s.KnowledgeDir); err == nil {
				spec.Mounts = append(spec.Mounts, localruntime.BindMount{Source: s.KnowledgeDir, Target: "/knowledge"})
				spec.Dirs = append(spec.Dirs, "/knowledge")
				spec.Env = appendDefaultEnv(spec.Env, "DOCKWEAVE_KNOWLEDGE_DIR", "/knowledge")
			}
		}
		spec.Env = appendDefaultEnv(spec.Env, "HOME", "/memory")
		opts.Dir = "/workspace"
		rootfs := a.Local.Rootfs
		if rootfs == "" {
			rootfs = s.LocalBaseRootfs
		}
		if rootfs != "" {
			if _, err := os.Stat(rootfs); err == nil {
				rf := localruntime.Rootfs{Dir: rootfs}
				if err := rf.Validate(); err != nil {
					return nil, nil, err
				}
				spec.Rootfs = rootfs
				spec.OverlayDir = filepath.Join(layout.Run, "overlay-pty")
			} else if a.Local.Rootfs != "" {
				return nil, nil, fmt.Errorf("requested local rootfs %q is missing", rootfs)
			}
		}
	}
	p, err := localruntime.StartPTY(opts)
	if err != nil {
		return nil, nil, err
	}
	if rows > 0 && cols > 0 {
		_ = p.Resize(rows, cols)
	}
	return &localPTYSession{p: p}, func(rows, cols int) { _ = p.Resize(rows, cols) }, nil
}

type localPTYSession struct{ p *localruntime.PTY }

func (s *localPTYSession) Read(b []byte) (int, error)  { return s.p.Read(b) }
func (s *localPTYSession) Write(b []byte) (int, error) { return s.p.Write(b) }
func (s *localPTYSession) Close() error {
	_ = s.p.Stop(2 * time.Second)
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

// writeLocalLaunchScript starts the primary harness and all members in one
// helper process. Members keep separate homes below <homeBase>/members/<name>.
func (s *Service) writeLocalLaunchScript(a *model.Agent, layout localruntime.Layout, workspace, homeBase, scriptPath string, rootless bool) error {
	var b strings.Builder
	b.WriteString("#!/bin/sh\nset -u\n")
	writeMember := func(home string, command []string, env []string) {
		if len(command) == 0 {
			return
		}
		fmt.Fprintf(&b, "(\n  cd %s || exit 1\n  export HOME=%s\n", shellQuote(workspace), shellQuote(home))
		for _, e := range env {
			k, v, ok := strings.Cut(e, "=")
			if ok && k != "" {
				fmt.Fprintf(&b, "  export %s=%s\n", k, shellQuote(v))
			}
		}
		b.WriteString("  exec")
		for _, arg := range command {
			b.WriteString(" ")
			b.WriteString(shellQuote(arg))
		}
		b.WriteString("\n) &\n")
	}
	writeMember(homeBase, a.Command, nil)
	for _, m := range a.Members {
		memHome := filepath.Join(layout.Memory, "members", m.Name)
		agentHome := filepath.Join(layout.Agent, "members", m.Name)
		if err := os.MkdirAll(memHome, 0o700); err != nil {
			return fmt.Errorf("create member home %q: %w", memHome, err)
		}
		if err := os.MkdirAll(agentHome, 0o755); err != nil {
			return fmt.Errorf("create member agent dir %q: %w", agentHome, err)
		}
		containerHome := homeBase + "/members/" + m.Name
		writeMember(containerHome, m.Command, m.Env)
	}
	b.WriteString("wait\n")
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(scriptPath, []byte(b.String()), 0o755); err != nil {
		return fmt.Errorf("write local launch script: %w", err)
	}
	if rootless {
		_ = os.Chown(scriptPath, os.Getuid(), os.Getgid())
	} else {
		_ = os.Chown(scriptPath, a.UID, a.GID)
	}
	return nil
}
