package persistence

import (
	"testing"
)

func TestRAGMigrationSchema(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var version string
	if err := st.db.QueryRow(`SELECT value FROM meta WHERE key='schema_version'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != "32" {
		t.Fatalf("schema_version=%q want 32", version)
	}
	for _, table := range []string{"rag_collections", "rag_sources", "rag_grants"} {
		var name string
		if err := st.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name); err != nil {
			t.Fatalf("missing %s: %v", table, err)
		}
	}
	// Re-open must be idempotent.
	st2, err := Open(dir + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	st2.Close()
}
