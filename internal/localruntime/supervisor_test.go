package localruntime

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSupervisorStartStopAndLog(t *testing.T) {
	if !Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	root := filepath.Join(t.TempDir(), "local")
	s := &Supervisor{Layout: NewLayout(root, "ag_sup")}
	err := s.Start(StartOptions{
		Command:  []string{"/bin/sh", "-c", "echo hello-supervisor; sleep 30"},
		Env:      []string{"PATH=/usr/bin:/bin"},
		Rootless: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !s.Running() || s.PID() <= 0 {
		t.Fatal("supervisor not running")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		out, _ := s.LastLog(4096)
		if strings.Contains(out, "hello-supervisor") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	out, err := s.LastLog(4096)
	if err != nil || !strings.Contains(out, "hello-supervisor") {
		t.Fatalf("log missing output: %q, %v", out, err)
	}
	if err := s.Stop(500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if s.Running() {
		t.Fatal("supervisor still running after stop")
	}
}

func TestSupervisorRejectsDoubleStart(t *testing.T) {
	if !Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	s := &Supervisor{Layout: NewLayout(filepath.Join(t.TempDir(), "local"), "ag_sup2")}
	opts := StartOptions{Command: []string{"/bin/sh", "-c", "sleep 30"}, Env: []string{"PATH=/usr/bin:/bin"}, Rootless: true}
	if err := s.Start(opts); err != nil {
		t.Fatal(err)
	}
	defer s.Stop(500 * time.Millisecond)
	if err := s.Start(opts); err == nil {
		t.Fatal("double start accepted")
	}
}
