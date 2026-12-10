package localruntime

import (
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkSupervisorStartStop(b *testing.B) {
	if !Detect().UserNamespaces {
		b.Skip("user namespaces unavailable")
	}
	root := b.TempDir()
	s := &Supervisor{Layout: NewLayout(root, "ag_bench")}
	opts := StartOptions{
		Command:  []string{"/bin/sh", "-c", "true"},
		Env:      []string{"PATH=/usr/bin:/bin"},
		Rootless: true,
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Start(opts); err != nil {
			b.Fatal(err)
		}
		if err := s.Stop(500 * time.Millisecond); err != nil {
			b.Fatal(err)
		}
	}
	_ = filepath.Base(root)
}
