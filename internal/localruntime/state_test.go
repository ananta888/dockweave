package localruntime

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReconcileReportsRunningStaleAndInvalid(t *testing.T) {
	root := t.TempDir()
	// running: current process
	l1 := NewLayout(root, "ag_run")
	if err := writeRunState(l1, RunState{AgentID: "ag_run", PID: os.Getpid(), Started: time.Now(), Rootless: true}); err != nil {
		t.Fatal(err)
	}
	// stale: very unlikely pid
	l2 := NewLayout(root, "ag_dead")
	if err := writeRunState(l2, RunState{AgentID: "ag_dead", PID: 999999}); err != nil {
		t.Fatal(err)
	}
	// invalid
	l3 := NewLayout(root, "ag_bad")
	_ = os.MkdirAll(l3.Run, 0o700)
	_ = os.WriteFile(filepath.Join(l3.Run, "state.json"), []byte("{not-json"), 0o600)

	res, err := Reconcile(root)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range res {
		got[r.AgentID] = r.Status
	}
	if got["ag_run"] != "running" || got["ag_dead"] != "stale" || got["ag_bad"] != "invalid_state" {
		t.Fatalf("reconcile = %+v", got)
	}
}

func TestCgroupMetricsFromFiles(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "cpu.stat"), []byte("usage_usec 12345\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "memory.current"), []byte("4096\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "pids.current"), []byte("3\n"), 0o644)
	m, err := (&Cgroup{Path: dir}).Metrics()
	if err != nil {
		t.Fatal(err)
	}
	if m.CPUUsageUsec != 12345 || m.MemoryBytes != 4096 || m.PIDs != 3 {
		t.Fatalf("metrics = %+v", m)
	}
}
