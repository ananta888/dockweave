package credentialbroker

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPolicyDenyByDefaultAndModelAllowlist(t *testing.T) {
	p, err := OpenPolicy(filepath.Join(t.TempDir(), "policy.json"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := p.Match("agent", "openrouter", "m", now); err != ErrDenied {
		t.Fatalf("empty policy allowed request: %v", err)
	}
	g, err := p.Add(Grant{Agent: "agent", Credential: "c", Provider: "openrouter", Models: []string{"allowed"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Match("agent", "openrouter", "allowed", now); err != nil {
		t.Fatalf("allowed model denied: %v", err)
	}
	if _, err := p.Match("agent", "openrouter", "other", now); err != ErrDenied {
		t.Fatalf("disallowed model not denied: %v", err)
	}
	if _, err := p.Match("agent", "openai", "allowed", now); err != ErrDenied {
		t.Fatalf("provider crossing not denied: %v", err)
	}
	if g.Limits.MaxRequestsPerMinute == 0 || g.Limits.MaxConcurrent == 0 {
		t.Fatalf("default limits not applied: %+v", g.Limits)
	}
}

func TestPolicyWildcardAndExpiry(t *testing.T) {
	p, _ := OpenPolicy(filepath.Join(t.TempDir(), "policy.json"))
	past := time.Now().Add(-time.Hour)
	_, err := p.Add(Grant{Agent: "a", Credential: "c", Provider: "openrouter",
		Models: []string{"*"}, ExpiresAt: &past})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Match("a", "openrouter", "anything", time.Now()); err != ErrDenied {
		t.Fatalf("expired grant allowed: %v", err)
	}
	future := time.Now().Add(time.Hour)
	_, err = p.Add(Grant{Agent: "a", Credential: "c", Provider: "openrouter",
		Models: []string{"*"}, ExpiresAt: &future})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Match("a", "openrouter", "anything", time.Now()); err != nil {
		t.Fatalf("wildcard denied: %v", err)
	}
}

func TestPolicyPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy.json")
	p, _ := OpenPolicy(path)
	g, err := p.Add(Grant{Agent: "a", Credential: "c", Provider: "openai", Models: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := OpenPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p2.Get(g.ID); !ok {
		t.Fatal("grant not persisted")
	}
	if err := p2.Remove("a", "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := p2.Match("a", "openai", "m", time.Now()); err != ErrDenied {
		t.Fatal("removed grant still matched")
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("policy mode = %v, want 0600", fi.Mode().Perm())
	}
}

func TestPolicyRequestScopeMethodsPathsRepos(t *testing.T) {
	p, _ := OpenPolicy(filepath.Join(t.TempDir(), "policy.json"))
	now := time.Now()
	if _, err := p.Add(Grant{Agent: "a", Credential: "gh", Provider: "github-api",
		Models: []string{"*"}, Methods: []string{"get"}, Repos: []string{"acme/widgets"}}); err != nil {
		t.Fatal(err)
	}

	allowed := []struct{ method, path string }{
		{"GET", "/repos/acme/widgets"},
		{"GET", "/repos/acme/widgets/pulls?state=open"},
		{"get", "/repos/ACME/Widgets/issues"},
	}
	for _, c := range allowed {
		if _, err := p.MatchRequest("a", "github-api", c.method, c.path, "", now); err != nil {
			t.Errorf("%s %s denied: %v", c.method, c.path, err)
		}
	}

	denied := []struct{ method, path string }{
		{"POST", "/repos/acme/widgets/issues"},     // method not allowed
		{"GET", "/repos/acme/other"},               // other repo
		{"GET", "/repos/acme/widgets-extra"},       // prefix must be segment-bound
		{"GET", "/graphql"},                        // repo scope cannot be bypassed
		{"GET", "/search/issues"},                  // repo scope cannot be bypassed
		{"GET", "/repos/acme/widgets/../../other"}, // traversal
	}
	for _, c := range denied {
		if _, err := p.MatchRequest("a", "github-api", c.method, c.path, "", now); err != ErrDenied {
			t.Errorf("%s %s not denied: %v", c.method, c.path, err)
		}
	}

	// Read-only is just a method allowlist.
	p2, _ := OpenPolicy(filepath.Join(t.TempDir(), "policy.json"))
	if _, err := p2.Add(Grant{Agent: "a", Credential: "gh", Provider: "github-api",
		Models: []string{"*"}, Methods: []string{"GET", "HEAD"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p2.MatchRequest("a", "github-api", "GET", "/repos/x/y", "", now); err != nil {
		t.Fatalf("read-only GET denied: %v", err)
	}
	if _, err := p2.MatchRequest("a", "github-api", "DELETE", "/repos/x/y", "", now); err != ErrDenied {
		t.Fatal("read-only grant allowed DELETE")
	}
}

func TestPolicyRejectsMalformedScope(t *testing.T) {
	p, _ := OpenPolicy(filepath.Join(t.TempDir(), "policy.json"))
	bad := []Grant{
		{Agent: "a", Credential: "c", Provider: "github-api", Paths: []string{"repos/x"}},
		{Agent: "a", Credential: "c", Provider: "github-api", Repos: []string{"only-owner"}},
		{Agent: "a", Credential: "c", Provider: "github-api", Repos: []string{"*"}},
		{Agent: "a", Credential: "c", Provider: "github-api", Methods: []string{"G ET"}},
	}
	for i, g := range bad {
		if _, err := p.Add(g); err == nil {
			t.Errorf("malformed grant %d accepted: %+v", i, g)
		}
	}
}
