package localruntime

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
)

// ForwardSpec exposes a TCP target inside the agent netns through a unix
// socket that the daemon can reach.
type ForwardSpec struct {
	Socket string `json:"socket"`
	Target string `json:"target"`
}

// UnixForwarder listens on a unix socket and forwards each connection to a
// TCP target (e.g. the OpenCode service on 127.0.0.1:4096).
type UnixForwarder struct {
	ln     net.Listener
	target string
	once   sync.Once
}

// StartUnixForwarder starts the listener. It removes a stale socket first.
func StartUnixForwarder(socket, target string) (*UnixForwarder, error) {
	if socket == "" || target == "" {
		return nil, fmt.Errorf("forwarder needs socket and target")
	}
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		return nil, err
	}
	_ = os.Remove(socket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return nil, fmt.Errorf("listen %q: %w", socket, err)
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	f := &UnixForwarder{ln: ln, target: target}
	go f.serve()
	return f, nil
}

// Close stops the listener and removes the socket.
func (f *UnixForwarder) Close() error {
	var err error
	f.once.Do(func() {
		err = f.ln.Close()
		_ = os.Remove(f.ln.Addr().String())
	})
	return err
}

func (f *UnixForwarder) serve() {
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.handle(conn)
	}
}

func (f *UnixForwarder) handle(client net.Conn) {
	defer client.Close()
	upstream, err := net.Dial("tcp", f.target)
	if err != nil {
		return
	}
	defer upstream.Close()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, client); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); done <- struct{}{} }()
	<-done
}
