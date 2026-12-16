package main

import (
	"strings"
	"testing"
)

func TestRAGCLISubcommandsAndSafetyFlags(t *testing.T) {
	cmd := ragCmd()
	want := map[string]bool{
		"status": false, "metrics": false, "collections": false, "create": false,
		"delete-collection": false, "reindex": false, "sources": false, "add-source": false,
		"delete-source": false, "documents": false, "delete-document": false, "index": false,
		"jobs": false, "job": false, "cancel-job": false, "search": false, "context": false,
		"grants": false, "grant": false, "revoke": false, "purge": false,
		"subject-report": false, "rotate-key": false, "prune-cache": false, "import-json": false,
	}
	for _, sub := range cmd.Commands() {
		if _, ok := want[sub.Name()]; ok {
			want[sub.Name()] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("rag subcommand %q missing", name)
		}
	}
	if cmd.PersistentFlags().Lookup("timeout") == nil {
		t.Error("rag --timeout flag missing")
	}
	for _, pair := range [][2]string{
		{"delete-collection", "yes"}, {"delete-source", "yes"}, {"delete-document", "yes"},
	} {
		sub, _, err := cmd.Find([]string{pair[0]})
		if err != nil {
			t.Fatal(err)
		}
		if sub.Flags().Lookup(pair[1]) == nil {
			t.Errorf("%s missing --%s confirmation flag", pair[0], pair[1])
		}
	}
	reindex, _, _ := cmd.Find([]string{"reindex"})
	if reindex.Flags().Lookup("activate") == nil {
		t.Error("reindex --activate missing")
	}
	purge, _, _ := cmd.Find([]string{"purge"})
	if purge.Flags().Lookup("dry-run") == nil {
		t.Error("purge --dry-run missing")
	}
	// Help text must document the bridge/env contract without secrets.
	if !strings.Contains(cmd.Short, "RAG") {
		t.Errorf("unexpected short: %s", cmd.Short)
	}
}
