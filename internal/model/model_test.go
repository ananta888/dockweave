package model

import "testing"

func TestValidRuntime(t *testing.T) {
	cases := map[RuntimeType]bool{
		"":           true,
		"docker":     true,
		"herdr":      true,
		"paperclip":  true,
		"k8s":        false,
		"DOCKER":     false,
		"kubernetes": false,
	}
	for rt, want := range cases {
		if got := ValidRuntime(rt); got != want {
			t.Errorf("ValidRuntime(%q) = %v, want %v", rt, got, want)
		}
	}
}

func TestValidContinuity(t *testing.T) {
	cases := map[Continuity]bool{
		"":            true,
		"daemon":      true,
		"harness":     true,
		"named":       true,
		"passthrough": true,
		"bogus":       false,
	}
	for c, want := range cases {
		if got := ValidContinuity(c); got != want {
			t.Errorf("ValidContinuity(%q) = %v, want %v", c, got, want)
		}
	}
}

func TestDefaultContinuity(t *testing.T) {
	cases := []struct {
		typ           string
		daemonDefault Continuity
		want          Continuity
	}{
		{"opencode", ContinuityDaemon, ContinuityHarness},
		{"codex", "", ContinuityHarness},
		{"claude", ContinuityPassthrough, ContinuityHarness},
		{"hermes", "", ContinuityDaemon},
		{"custom", ContinuityNamed, ContinuityNamed},
		{"hermes", ContinuityPassthrough, ContinuityPassthrough},
	}
	for _, c := range cases {
		if got := DefaultContinuity(c.typ, c.daemonDefault); got != c.want {
			t.Errorf("DefaultContinuity(%q, %q) = %q, want %q", c.typ, c.daemonDefault, got, c.want)
		}
	}
}

func TestValidateRuntime(t *testing.T) {
	base := func() *Agent {
		return &Agent{Name: "a", Image: "img", NetworkMode: "bridge"}
	}
	for _, rt := range []string{"", "docker", "herdr", "paperclip"} {
		a := base()
		a.Runtime = RuntimeType(rt)
		if err := a.Validate(); err != nil {
			t.Errorf("runtime %q should validate, got error: %v", rt, err)
		}
	}
	a := base()
	a.Runtime = "k8s"
	if err := a.Validate(); err == nil {
		t.Error("unsupported runtime must be rejected by Validate")
	}
}

func TestAgentMembersValidation(t *testing.T) {
	ok := &Agent{Name: "pod", Image: "img", Members: []AgentMember{
		{Name: "claude", Type: "claude", Command: []string{"claude"}},
		{Name: "codex", Type: "codex", Command: []string{"codex"}, Env: []string{"A=1"}},
	}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid members rejected: %v", err)
	}
	bad := []*Agent{
		{Name: "pod", Image: "img", Members: []AgentMember{{Name: "a/b", Command: []string{"x"}}}},
		{Name: "pod", Image: "img", Members: []AgentMember{{Name: "same", Command: []string{"x"}}, {Name: "same", Command: []string{"y"}}}},
		{Name: "pod", Image: "img", Members: []AgentMember{{Name: "x"}}},
		{Name: "pod", Image: "img", Members: []AgentMember{{Name: "x", Command: []string{"x"}, Env: []string{"novalue"}}}},
		{Name: "pod", Image: "img", Members: []AgentMember{{Name: "x", Command: []string{"x"}, Env: []string{"BAD KEY=1"}}}},
	}
	for i, a := range bad {
		if err := a.Validate(); err == nil {
			t.Errorf("invalid member set %d accepted", i)
		}
	}
}

func TestBackendAndLocalSpecValidation(t *testing.T) {
	base := func() *Agent { return &Agent{Name: "a", Image: "img", Type: "custom"} }
	for _, b := range []BackendType{"", BackendDocker, BackendLocal} {
		a := base()
		a.Backend = b
		if err := a.Validate(); err != nil {
			t.Errorf("backend %q rejected: %v", b, err)
		}
	}
	a := base()
	a.Backend = "k8s"
	if err := a.Validate(); err == nil {
		t.Fatal("unknown backend accepted")
	}
	a = base()
	a.Backend = BackendLocal
	a.Local = LocalSpec{Isolation: "rootfull"}
	if err := a.Validate(); err == nil {
		t.Fatal("invalid isolation accepted")
	}
	a.Local = LocalSpec{Isolation: "rootless", UID: -1}
	if err := a.Validate(); err == nil {
		t.Fatal("negative uid accepted")
	}
	a.Local = LocalSpec{Isolation: "rootful", UID: 200001, GID: 200001, Rootfs: "v1"}
	if err := a.Validate(); err != nil {
		t.Fatalf("valid local spec rejected: %v", err)
	}
}

func TestLocalBackendRejectsOtherRuntimes(t *testing.T) {
	for _, rt := range []RuntimeType{RuntimeDocker, ""} {
		a := &Agent{Name: "a", Image: "img", Backend: BackendLocal, Runtime: rt}
		if err := a.Validate(); err != nil {
			t.Errorf("runtime %q rejected: %v", rt, err)
		}
	}
	for _, rt := range []RuntimeType{RuntimeHerdr, RuntimePaperclip} {
		a := &Agent{Name: "a", Image: "img", Backend: BackendLocal, Runtime: rt}
		if err := a.Validate(); err == nil {
			t.Errorf("runtime %q accepted for local backend", rt)
		}
	}
}
