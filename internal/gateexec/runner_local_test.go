package gateexec

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/persistence"
)

func TestRunRefusesGatesForLocalAgents(t *testing.T) {
	st, err := persistence.Open(filepath.Join(t.TempDir(), "gate-local.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := &model.Agent{ID: model.NewID("ag"), Name: "local-gate", Type: "custom", Image: "img",
		Backend: model.BackendLocal, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := st.CreateAgent(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Store: st}
	_, err = r.Run(context.Background(), Request{Workspace: t.TempDir(), UpstreamAgentID: a.ID})
	if err == nil || !strings.Contains(err.Error(), "local agents") {
		t.Fatalf("expected fail-closed error, got %v", err)
	}
}
