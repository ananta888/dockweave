package localruntime

import "testing"

func TestDetectReturnsDataAndHonoursUnknownIsolation(t *testing.T) {
	c := Detect()
	if c.Kernel == "" {
		t.Fatal("kernel release missing")
	}
	if c.Tools == nil {
		t.Fatal("tools map missing")
	}
	if err := c.Ready("bogus"); err == nil {
		t.Fatal("unknown isolation accepted")
	}
}
