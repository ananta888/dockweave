package localruntime

import "testing"

func TestNormalizeNetwork(t *testing.T) {
	if got := NormalizeNetwork(""); got != NetworkOffline {
		t.Fatalf("empty = %q", got)
	}
	if !UsesNetNamespace("broker-only") || !UsesNetNamespace("offline") {
		t.Fatal("offline/broker-only must use a netns")
	}
	if UsesNetNamespace("unrestricted-legacy") {
		t.Fatal("unrestricted must keep the host netns")
	}
	if err := setupNetwork("restricted-development"); err == nil {
		t.Fatal("restricted-development must fail closed")
	}
}
