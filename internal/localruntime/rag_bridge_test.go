package localruntime

import (
	"encoding/json"
	"net"
	"testing"
)

func TestInitSpecRAGBridgeJSON(t *testing.T) {
	in := InitSpec{
		Command: []string{"/bin/true"}, RAGBridgeSocket: "/host/rag/bridge/rag.sock",
		RAGBridgeListen: "127.0.0.1:28787",
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out InitSpec
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.RAGBridgeSocket != in.RAGBridgeSocket || out.RAGBridgeListen != in.RAGBridgeListen {
		t.Fatalf("rag bridge fields lost: %+v", out)
	}
}

func TestRAGBridgeForwarderLoopbackToUnix(t *testing.T) {
	// Same root-helper forwarder contract used for broker and per-agent RAG bridges.
	dir := t.TempDir()
	sock := dir + "/rag.sock"
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 4)
		n, _ := c.Read(buf)
		_, _ = c.Write(buf[:n])
	}()
	fwd, err := StartBrokerForwarder("127.0.0.1:0", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer fwd.Close()
	c, err := net.Dial("tcp", fwd.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	n, err := c.Read(buf)
	if err != nil || string(buf[:n]) != "ping" {
		t.Fatalf("forwarded read: %q %v", buf[:n], err)
	}
}
