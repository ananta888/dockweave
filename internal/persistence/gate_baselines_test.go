package persistence

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/ananta888/dockweave/internal/model"
)

func TestGateBaselineCRUD(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if _, err := st.GetGateBaseline(ctx, "/w"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
	b := &model.GateBaseline{Workspace: "/w", Hashes: map[string]string{"tests/a.py": "abc"}, Actor: "u", CreatedAt: time.Now()}
	if err := st.SaveGateBaseline(ctx, b); err != nil {
		t.Fatal(err)
	}
	b.Hashes["tests/b.py"] = "def"
	if err := st.SaveGateBaseline(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetGateBaseline(ctx, "/w")
	if err != nil || len(got.Hashes) != 2 || got.Actor != "u" || got.CreatedAt.IsZero() {
		t.Fatalf("get: %+v %v", got, err)
	}
	if err := st.DeleteGateBaseline(ctx, "/w"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteGateBaseline(ctx, "/w"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}
