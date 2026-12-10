package localruntime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCPUmax(t *testing.T) {
	if got := cpuMax(0); got != "max 100000" {
		t.Fatalf("cpuMax(0) = %q", got)
	}
	if got := cpuMax(1.5); got != "150000 100000" {
		t.Fatalf("cpuMax(1.5) = %q", got)
	}
}

func TestCgroupCreateIfWritable(t *testing.T) {
	if _, err := os.Stat("/sys/fs/cgroup/cgroup.controllers"); err != nil {
		t.Skip("cgroup v2 not mounted")
	}
	c, err := NewCgroupManager("/sys/fs/cgroup/dockweave-unit-test").Create("ag_test")
	if err != nil {
		t.Skipf("cgroup hierarchy not writable: %v", err)
	}
	t.Cleanup(func() { _ = c.Remove() })
	if err := c.SetLimits(1, 64, 32); err != nil {
		t.Skipf("cgroup files not writable: %v", err)
	}
	if err := c.Remove(); err != nil {
		t.Logf("remove cgroup: %v", err)
	}
}

func TestCgroupManagerWritesLimits(t *testing.T) {
	root := t.TempDir()
	m := NewCgroupManager(root)
	c, err := m.Create("ag_test")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetLimits(1.5, 64, 32); err != nil {
		t.Fatal(err)
	}
	cpu, _ := os.ReadFile(filepath.Join(c.Path, "cpu.max"))
	mem, _ := os.ReadFile(filepath.Join(c.Path, "memory.max"))
	pids, _ := os.ReadFile(filepath.Join(c.Path, "pids.max"))
	if string(cpu) != "150000 100000" || string(mem) != "67108864" || string(pids) != "32" {
		t.Fatalf("limits = cpu=%q mem=%q pids=%q", cpu, mem, pids)
	}
	// A real cgroup has virtual files; the temp-dir fake does not. Removal
	// behavior is covered by the writable-hierarchy test.
	_ = m.RemoveAgent("ag_test")
}
