package localruntime

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRootlessLauncherIsPidOne(t *testing.T) {
	if !Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	var out bytes.Buffer
	p, err := Start(ProcessSpec{
		Command:  []string{"/bin/sh", "-c", "test $$ -eq 1 && echo pid-one"},
		Env:      []string{"PATH=/usr/bin:/bin"},
		Rootless: true,
		Log:      &out,
	})
	if err != nil {
		t.Fatal(err)
	}
	if code := p.Wait(); code != 0 {
		t.Fatalf("exit code %d, output %q", code, out.String())
	}
	if !strings.Contains(out.String(), "pid-one") {
		t.Fatalf("process was not PID 1 in its namespace: %q", out.String())
	}
}

func TestLauncherStopGraceful(t *testing.T) {
	if !Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	p, err := Start(ProcessSpec{
		Command:  []string{"/bin/sh", "-c", "sleep 30"},
		Env:      []string{"PATH=/usr/bin:/bin"},
		Rootless: true,
		Log:      &bytes.Buffer{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Stop(500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !p.Exited() {
		t.Fatal("process still running after Stop")
	}
}
