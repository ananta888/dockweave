package knowledge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureSeedsRAGConventions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "knowledge")
	if err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"RAG", "add-source", "untrusted data", "Löschregeln", "Secrets"} {
		if !strings.Contains(s, want) {
			t.Errorf("README missing %q", want)
		}
	}
	// Existing README (possibly operator-edited) must not be overwritten.
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("custom"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "README.md")); string(b) != "custom" {
		t.Fatal("README overwritten")
	}
}
