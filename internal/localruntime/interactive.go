package localruntime

import (
	"errors"
	"io"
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
	subs map[chan []byte]struct{}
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
	i := &Interactive{pty: p, log: log, max: 64 << 10, done: make(chan struct{}), subs: map[chan []byte]struct{}{}}
	go i.drain()
	return i, nil
}

func (i *Interactive) drain() {
	defer func() {
		close(i.done)
		i.closeSubs()
	}()
	buf := make([]byte, 4096)
	for {
		n, err := i.pty.Read(buf)
		if n > 0 {
			_, _ = i.log.Write(buf[:n])
			i.append(buf[:n])
			i.broadcast(buf[:n])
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

func (i *Interactive) broadcast(b []byte) {
	i.mu.Lock()
	defer i.mu.Unlock()
	for ch := range i.subs {
		cp := append([]byte(nil), b...)
		select {
		case ch <- cp:
		default:
		}
	}
}

func (i *Interactive) closeSubs() {
	i.mu.Lock()
	defer i.mu.Unlock()
	for ch := range i.subs {
		close(ch)
		delete(i.subs, ch)
	}
}

// Attach returns a live view of the retained PTY: the recent screen output is
// replayed first, then new output streams in; writes go to the harness input.
// This is what lets the Web UI/CLI show the running TUI for a local agent.
func (i *Interactive) Attach() (io.ReadWriteCloser, func(rows, cols int), error) {
	if i.Exited() {
		return nil, nil, ErrNoInteractiveSession
	}
	ch := make(chan []byte, 1024)
	i.mu.Lock()
	if i.subs == nil {
		i.subs = map[chan []byte]struct{}{}
	}
	i.subs[ch] = struct{}{}
	replay := append([]byte(nil), i.ring...)
	i.mu.Unlock()
	a := &interactiveAttachment{inter: i, ch: ch, quit: make(chan struct{}), pending: replay}
	resize := func(rows, cols int) {
		if rows > 0 && cols > 0 {
			_ = i.Resize(rows, cols)
		}
	}
	return a, resize, nil
}

type interactiveAttachment struct {
	inter     *Interactive
	ch        chan []byte
	quit      chan struct{}
	closeOnce sync.Once
	pending   []byte
}

func (a *interactiveAttachment) Read(p []byte) (int, error) {
	for len(a.pending) == 0 {
		select {
		case b, ok := <-a.ch:
			if !ok {
				return 0, io.EOF
			}
			if len(b) > 0 {
				a.pending = b
			}
		case <-a.quit:
			return 0, io.EOF
		case <-a.inter.done:
			select {
			case b, ok := <-a.ch:
				if !ok || len(b) == 0 {
					return 0, io.EOF
				}
				a.pending = b
			default:
				return 0, io.EOF
			}
		}
	}
	n := copy(p, a.pending)
	a.pending = a.pending[n:]
	return n, nil
}

func (a *interactiveAttachment) Write(p []byte) (int, error) { return a.inter.Write(p) }

func (a *interactiveAttachment) Close() error {
	a.closeOnce.Do(func() {
		a.inter.mu.Lock()
		delete(a.inter.subs, a.ch)
		a.inter.mu.Unlock()
		close(a.quit)
	})
	return nil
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
