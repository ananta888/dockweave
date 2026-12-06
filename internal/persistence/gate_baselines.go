package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ananta888/dockweave/internal/model"
)

// SaveGateBaseline pins (or replaces) the protected-file baseline of a workspace.
func (s *Store) SaveGateBaseline(ctx context.Context, b *model.GateBaseline) error {
	raw, err := json.Marshal(b.Hashes)
	if err != nil {
		return fmt.Errorf("encode baseline: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO gate_baselines(workspace, hashes, actor, note, created_at)
		VALUES(?,?,?,?,?) ON CONFLICT(workspace) DO UPDATE SET hashes=excluded.hashes, actor=excluded.actor,
		note=excluded.note, created_at=excluded.created_at`,
		b.Workspace, string(raw), b.Actor, b.Note, gateTS(b.CreatedAt))
	if err != nil {
		return fmt.Errorf("save gate baseline: %w", err)
	}
	return nil
}

// GetGateBaseline returns the pinned baseline of a workspace or ErrNotFound.
func (s *Store) GetGateBaseline(ctx context.Context, workspace string) (*model.GateBaseline, error) {
	var raw, created string
	b := &model.GateBaseline{Workspace: workspace}
	err := s.db.QueryRowContext(ctx, `SELECT hashes, actor, note, created_at FROM gate_baselines WHERE workspace=?`, workspace).
		Scan(&raw, &b.Actor, &b.Note, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get gate baseline: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &b.Hashes); err != nil {
		return nil, fmt.Errorf("decode gate baseline: %w", err)
	}
	if t, err := parseTS(created); err == nil {
		b.CreatedAt = t
	}
	return b, nil
}

// DeleteGateBaseline removes the pinned baseline of a workspace.
func (s *Store) DeleteGateBaseline(ctx context.Context, workspace string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM gate_baselines WHERE workspace=?`, workspace)
	if err != nil {
		return fmt.Errorf("delete gate baseline: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
