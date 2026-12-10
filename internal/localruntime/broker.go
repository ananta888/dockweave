package localruntime

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
)

// BrokerForwarder exposes the broker's unix socket on a loopback TCP address
// inside the agent's network namespace. The harness talks HTTP to
// 127.0.0.1:<port>; the forwarder dials the broker unix socket.
type BrokerForwarder struct {
	ln     net.Listener
	socket string
	once   sync.Once
}

// StartBrokerForwarder listens on listen (default 127.0.0.1:8787) and
// forwards to the broker unix socket.
func StartBrokerForwarder(listen, socket string) (*BrokerForwarder, error) {
	if socket == "" {
		return nil, errors.New("broker socket is required")
	}
	if _, err := os.Stat(socket); err != nil {
		return nil, fmt.Errorf("broker socket %q: %w", socket, err)
	}
	if listen == "" {
		listen = "127.0.0.1:8787"
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, fmt.Errorf("broker forwarder listen: %w", err)
	}
	f := &BrokerForwarder{ln: ln, socket: socket}
	go f.serve()
	return f, nil
}

// Addr returns the listening address.
func (f *BrokerForwarder) Addr() string { return f.ln.Addr().String() }

// Close stops the listener.
func (f *BrokerForwarder) Close() error {
	var err error
	f.once.Do(func() { err = f.ln.Close() })
	return err
}

func (f *BrokerForwarder) serve() {
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.handle(conn)
	}
}

func (f *BrokerForwarder) handle(client net.Conn) {
	defer client.Close()
	upstream, err := net.Dial("unix", f.socket)
	if err != nil {
		return
	}
	defer upstream.Close()
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, client); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); done <- struct{}{} }()
	<-done
}
