package localruntime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CgroupManager manages cgroup v2 groups for local agents.
type CgroupManager struct {
	// Root is the cgroup directory DockWeave owns, e.g.
	// /sys/fs/cgroup/dockweave.
	Root string
}

// NewCgroupManager returns a manager rooted at root (default
// /sys/fs/cgroup/dockweave).
func NewCgroupManager(root string) *CgroupManager {
	if root == "" {
		root = "/sys/fs/cgroup/dockweave"
	}
	return &CgroupManager{Root: root}
}

// Cgroup is one agent's cgroup.
type Cgroup struct {
	Path string
}

// Create makes the agent's cgroup. It fails closed when the cgroup hierarchy
// is not writable (no delegation).
func (m *CgroupManager) Create(agentID string) (*Cgroup, error) {
	if agentID == "" {
		return nil, errors.New("agent id is required")
	}
	if err := os.MkdirAll(m.Root, 0o755); err != nil {
		return nil, fmt.Errorf("create cgroup root %q: %w", m.Root, err)
	}
	// Enable the controllers for children of the root. This is required on
	// cgroup v2 before a child can expose cpu.max/memory.max/pids.max.
	_ = os.WriteFile(filepath.Join(m.Root, "cgroup.subtree_control"),
		[]byte("+cpu +memory +pids"), 0o644)
	path := filepath.Join(m.Root, agentID)
	if err := os.Mkdir(path, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return &Cgroup{Path: path}, nil
		}
		return nil, fmt.Errorf("create cgroup %q: %w", path, err)
	}
	return &Cgroup{Path: path}, nil
}

// SetLimits applies CPU cores, memory (MiB) and PID limits. Zero disables the
// corresponding limit ("max").
func (c *Cgroup) SetLimits(cpuCores float64, memMB, pids int64) error {
	if err := os.WriteFile(filepath.Join(c.Path, "cpu.max"), []byte(cpuMax(cpuCores)), 0o644); err != nil {
		return fmt.Errorf("cpu.max: %w", err)
	}
	mem := "max"
	if memMB > 0 {
		mem = strconv.FormatInt(memMB*1024*1024, 10)
	}
	if err := os.WriteFile(filepath.Join(c.Path, "memory.max"), []byte(mem), 0o644); err != nil {
		return fmt.Errorf("memory.max: %w", err)
	}
	p := "max"
	if pids > 0 {
		p = strconv.FormatInt(pids, 10)
	}
	if err := os.WriteFile(filepath.Join(c.Path, "pids.max"), []byte(p), 0o644); err != nil {
		return fmt.Errorf("pids.max: %w", err)
	}
	return nil
}

// AddPID moves a process into the cgroup.
func (c *Cgroup) AddPID(pid int) error {
	if pid <= 0 {
		return errors.New("invalid pid")
	}
	if err := os.WriteFile(filepath.Join(c.Path, "cgroup.procs"),
		[]byte(strconv.Itoa(pid)), 0o644); err != nil {
		return fmt.Errorf("cgroup.procs: %w", err)
	}
	return nil
}

// Remove deletes the cgroup. It fails while processes are still attached.
func (c *Cgroup) Remove() error {
	if err := os.Remove(c.Path); err != nil {
		return fmt.Errorf("remove cgroup %q: %w", c.Path, err)
	}
	return nil
}

// Metrics reads the agent's cgroup counters by id.
func (m *CgroupManager) Metrics(agentID string) (Metrics, error) {
	if agentID == "" {
		return Metrics{}, errors.New("agent id is required")
	}
	return (&Cgroup{Path: filepath.Join(m.Root, agentID)}).Metrics()
}

// RemoveAgent removes an agent's cgroup by id (idempotent for missing ones).
func (m *CgroupManager) RemoveAgent(agentID string) error {
	err := os.Remove(filepath.Join(m.Root, agentID))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Metrics is a snapshot of the agent's cgroup.
type Metrics struct {
	CPUUsageUsec uint64 `json:"cpu_usage_usec"`
	MemoryBytes  int64  `json:"memory_bytes"`
	PIDs         int64  `json:"pids"`
}

// Metrics reads the cgroup counters. Missing files yield zero values.
func (c *Cgroup) Metrics() (Metrics, error) {
	var m Metrics
	if b, err := os.ReadFile(filepath.Join(c.Path, "cpu.stat")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) == 2 && f[0] == "usage_usec" {
				m.CPUUsageUsec, _ = strconv.ParseUint(f[1], 10, 64)
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(c.Path, "memory.current")); err == nil {
		m.MemoryBytes, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}
	if b, err := os.ReadFile(filepath.Join(c.Path, "pids.current")); err == nil {
		m.PIDs, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}
	return m, nil
}

// cpuMax renders a cpu.max value with a 100ms period.
func cpuMax(cores float64) string {
	if cores <= 0 {
		return "max 100000"
	}
	quota := int64(cores * 100000)
	return fmt.Sprintf("%d 100000", quota)
}
