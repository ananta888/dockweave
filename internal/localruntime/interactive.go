package localruntime

import (
	"errors"
	"os"
	"sync"
	"time"
)

// Interactive keeps the agent's main harness on a retained PTY, drains the
// output into a log and a ring buffer, and accepts input for native session
// prompts.
type Interactive struct {
	pty *PTY
	log *os.File

	mu   sync.Mutex
	ring []byte
	max  int
	done chan struct{}
}

// StartInteractive starts a PTY process and begins draining its output.
func StartInteractive(spec ProcessSpec, logPath string) (*Interactive, error) {
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	spec.Log = log
	p, err := StartPTY(spec)
	if err != nil {
		log.Close()
		return nil, err
	}
	i := &Interactive{pty: p, log: log, max: 64 << 10, done: make(chan struct{})}
	go i.drain()
	return i, nil
}

func (i *Interactive) drain() {
	defer close(i.done)
	buf := make([]byte, 4096)
	for {
		n, err := i.pty.Read(buf)
		if n > 0 {
			_, _ = i.log.Write(buf[:n])
			i.append(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

func (i *Interactive) append(b []byte) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.ring = append(i.ring, b...)
	if len(i.ring) > i.max {
		i.ring = i.ring[len(i.ring)-i.max:]
	}
}

// Write sends input to the harness PTY.
func (i *Interactive) Write(b []byte) (int, error) { return i.pty.Write(b) }

// Tail returns the last n bytes of output.
func (i *Interactive) Tail(n int) string {
	i.mu.Lock()
	defer i.mu.Unlock()
	if n <= 0 || n > len(i.ring) {
		n = len(i.ring)
	}
	return string(i.ring[len(i.ring)-n:])
}

// Resize changes the PTY window size.
func (i *Interactive) Resize(rows, cols int) error { return i.pty.Resize(rows, cols) }

// PID returns the host PID.
func (i *Interactive) PID() int { return i.pty.PID() }

// Exited reports whether the process exited.
func (i *Interactive) Exited() bool { return i.pty.Exited() }

// Wait blocks until the process exits and returns its exit code.
func (i *Interactive) Wait() int { return i.pty.Wait() }

// Stop terminates the process and closes the log.
func (i *Interactive) Stop(grace time.Duration) error {
	err := i.pty.Stop(grace)
	select {
	case <-i.done:
	case <-time.After(time.Second):
	}
	if cerr := i.log.Close(); cerr != nil && err == nil {
		err = cerr
	}
	return err
}

// ErrNoInteractiveSession means the agent was not started through the
// interactive local supervisor (or the daemon restarted).
var ErrNoInteractiveSession = errors.New("local agent has no interactive session")
