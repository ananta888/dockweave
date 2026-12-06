package gatesync

import "testing"

func TestApproverAllowed(t *testing.T) {
	cases := []struct {
		cfg           Approval
		via, approver string
		want          bool
	}{
		{Approval{}, "human", "", true},
		{Approval{}, "agent", "boss", false},
		{Approval{By: "agent", Agent: "boss"}, "agent", "boss", true},
		{Approval{By: "agent", Agent: "boss"}, "agent", "other", false},
		{Approval{By: "agent", Agent: "boss"}, "paperclip", "board", false},
		{Approval{By: "paperclip"}, "paperclip", "board", true},
		{Approval{By: "paperclip", Paperclip: "pc-1"}, "paperclip", "pc-1", true},
		{Approval{By: "paperclip", Paperclip: "pc-1"}, "paperclip", "board", false},
		{Approval{}, "paperclip", "board", false},
		{Approval{AcceptPaperclip: true}, "paperclip", "board", true},
		{Approval{}, "mail", "x", false},
	}
	for i, c := range cases {
		if got := c.cfg.ApproverAllowed(c.via, c.approver); got != c.want {
			t.Errorf("case %d %+v %s/%s: got %v", i, c.cfg, c.via, c.approver, got)
		}
	}
}
