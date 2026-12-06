package gateexec

import (
	"testing"

	"github.com/ananta888/dockweave/internal/gatesync"
)

func TestGateAppliesTo(t *testing.T) {
	cases := []struct {
		pattern, title string
		want, err      bool
	}{
		{"", "anything", true, false},
		{"csvline", "Bench: implementiere tasks/csvline.py", true, false},
		{"CSVLINE", "bench: csvline", true, false},
		{"^Review", "Intervals & LRU: Review und Gate", false, false},
		{"triage|klassifiz", "Bench: Bilder klassifizieren", true, false},
		{"(", "x", false, true},
	}
	for _, c := range cases {
		g := gatesync.Gate{ID: "g"}
		if c.pattern != "" {
			g.Issues = &gatesync.IssueSelector{Title: c.pattern}
		}
		got, err := gateAppliesTo(g, c.title)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("%q on %q: got %v, %v", c.pattern, c.title, got, err)
		}
	}
}
