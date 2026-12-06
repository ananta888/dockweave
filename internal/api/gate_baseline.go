package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/persistence"
)

// getGateBaseline returns the pinned protected-file baseline of a workspace
// (404 when none is pinned).
func (s *Server) getGateBaseline(w http.ResponseWriter, r *http.Request) {
	if s.Gates == nil {
		writeErr(w, http.StatusNotImplemented, "unavailable", errors.New("gate runner is not configured"))
		return
	}
	ws, err := s.Gates.ValidateWorkspace(strings.TrimSpace(r.URL.Query().Get("workspace")))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	b, err := s.Store.GetGateBaseline(r.Context(), ws)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

// pinGateBaseline records the current protected files of a workspace as its
// baseline. Every later gate run fails as tampering when one of them differs.
func (s *Server) pinGateBaseline(w http.ResponseWriter, r *http.Request) {
	if s.Gates == nil {
		writeErr(w, http.StatusNotImplemented, "unavailable", errors.New("gate runner is not configured"))
		return
	}
	var body struct {
		Workspace string `json:"workspace"`
		Note      string `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", fmt.Errorf("decode baseline request: %w", err))
		return
	}
	if len(body.Note) > 500 {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("note is longer than 500 characters"))
		return
	}
	b, err := s.Gates.PinBaseline(r.Context(), body.Workspace, actor(r), strings.TrimSpace(body.Note))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	_ = s.Store.AppendEvent(r.Context(), &model.Event{
		ID:        fmt.Sprintf("evt-baseline-%d", time.Now().UnixNano()),
		Type:      model.EventGateBaseline,
		Actor:     b.Actor,
		Message:   fmt.Sprintf("gate baseline pinned for %s (%d files)", b.Workspace, len(b.Hashes)),
		Timestamp: b.CreatedAt,
	})
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) deleteGateBaseline(w http.ResponseWriter, r *http.Request) {
	if s.Gates == nil {
		writeErr(w, http.StatusNotImplemented, "unavailable", errors.New("gate runner is not configured"))
		return
	}
	ws, err := s.Gates.ValidateWorkspace(strings.TrimSpace(r.URL.Query().Get("workspace")))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	if err := s.Store.DeleteGateBaseline(r.Context(), ws); err != nil {
		if errors.Is(err, persistence.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", errors.New("no baseline pinned"))
			return
		}
		s.fail(w, err)
		return
	}
	_ = s.Store.AppendEvent(r.Context(), &model.Event{
		ID:        fmt.Sprintf("evt-baseline-%d", time.Now().UnixNano()),
		Type:      model.EventGateBaseline,
		Actor:     actor(r),
		Message:   "gate baseline removed for " + ws,
		Timestamp: time.Now().UTC(),
	})
	w.WriteHeader(http.StatusNoContent)
}
