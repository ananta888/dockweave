package localruntime

import (
	"io"
	"net"
	"path/filepath"
	"testing"
)

func TestBrokerForwarderEcho(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "broker.sock")
	unixLn, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer unixLn.Close()
	go func() {
		for {
			c, err := unixLn.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()

	fwd, err := StartBrokerForwarder("127.0.0.1:0", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer fwd.Close()
	conn, err := net.Dial("tcp", fwd.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "ping" {
		t.Fatalf("echo = %q", buf)
	}
}
