package localruntime

import (
	"strings"
	"testing"
	"time"
)

func TestPTYInteractiveEcho(t *testing.T) {
	if !Detect().UserNamespaces {
		t.Skip("user namespaces unavailable")
	}
	p, err := StartPTY(ProcessSpec{
		Command:  []string{"/bin/sh", "-c", "echo pty-ready; read x; echo got:$x"},
		Env:      []string{"PATH=/usr/bin:/bin"},
		Rootless: true,
		Network:  NetworkUnrestricted,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stop(500 * time.Millisecond)

	out := make(chan string, 1)
	go func() {
		buf := make([]byte, 4096)
		var sb strings.Builder
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			n, err := p.Read(buf)
			if n > 0 {
				sb.Write(buf[:n])
				if strings.Contains(sb.String(), "got:hello") {
					out <- sb.String()
					return
				}
			}
			if err != nil {
				out <- sb.String()
				return
			}
		}
		out <- sb.String()
	}()
	time.Sleep(300 * time.Millisecond)
	if _, err := p.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-out:
		if !strings.Contains(s, "pty-ready") || !strings.Contains(s, "got:hello") {
			t.Fatalf("pty output = %q", s)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("pty output timeout")
	}
	if err := p.Resize(40, 120); err != nil {
		t.Fatalf("resize: %v", err)
	}
}
