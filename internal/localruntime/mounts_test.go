package localruntime

import "testing"

func TestMountsLayoutAndReadonly(t *testing.T) {
	l := NewLayout("/var/lib/dockweave/local", "ag_m")
	m := Mounts(l, "/var/lib/dockweave/agents/ag_m/workspace")
	got := map[string]BindMount{}
	for _, b := range m {
		got[b.Target] = b
	}
	if b := got["/agent"]; !b.ReadOnly || b.Source != l.Agent {
		t.Fatalf("/agent mount = %+v", b)
	}
	for _, target := range []string{"/memory", "/workspace", "/notes", "/tmp"} {
		if _, ok := got[target]; !ok {
			t.Fatalf("missing mount %s", target)
		}
	}
	if got["/workspace"].Source != "/var/lib/dockweave/agents/ag_m/workspace" {
		t.Fatalf("workspace source = %q", got["/workspace"].Source)
	}
	if len(WritePaths()) != 5 {
		t.Fatalf("write paths = %v", WritePaths())
	}
}
