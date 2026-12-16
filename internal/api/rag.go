package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/model"
	"github.com/ananta888/dockweave/internal/rag"
)

const ragMaxBody = 1 << 20

func (s *Server) ragUnavailable(w http.ResponseWriter) bool {
	if s.RAG == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", errors.New("rag is not configured"))
		return true
	}
	if !s.RAG.Enabled() {
		writeErr(w, http.StatusNotImplemented, "rag_disabled", rag.ErrDisabled)
		return true
	}
	return false
}

func (s *Server) ragRequireAdmin(w http.ResponseWriter, r *http.Request) bool {
	role, _ := r.Context().Value(peerRoleKey{}).(Role)
	if role != RoleAdmin {
		writeErr(w, http.StatusForbidden, "forbidden", errors.New("forbidden: RAG mutations require admin role"))
		return false
	}
	return true
}

func (s *Server) ragFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, rag.ErrDisabled):
		writeErr(w, http.StatusNotImplemented, "rag_disabled", err)
	case errors.Is(err, rag.ErrForbidden):
		writeErr(w, http.StatusForbidden, "forbidden", err)
	case errors.Is(err, rag.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", err)
	case errors.Is(err, rag.ErrConflict):
		writeErr(w, http.StatusConflict, "conflict", err)
	case errors.Is(err, rag.ErrRateLimited):
		writeErr(w, http.StatusTooManyRequests, "rate_limited", err)
	case errors.Is(err, rag.ErrBusy):
		writeErr(w, http.StatusConflict, "busy", err)
	case strings.Contains(strings.ToLower(err.Error()), "model mismatch") || strings.Contains(strings.ToLower(err.Error()), "embedding dimension"):
		writeErr(w, http.StatusUnprocessableEntity, "model_conflict", err)
	case strings.Contains(strings.ToLower(err.Error()), "qdrant") || strings.Contains(strings.ToLower(err.Error()), "embeddings") || strings.Contains(strings.ToLower(err.Error()), "backend"):
		writeErr(w, http.StatusServiceUnavailable, "backend_unavailable", err)
	case strings.Contains(strings.ToLower(err.Error()), "invalid"):
		writeErr(w, http.StatusBadRequest, "invalid", err)
	default:
		writeErr(w, http.StatusInternalServerError, "rag_error", err)
	}
}

// ragDecode strictly decodes a bounded JSON request body.
func ragDecode(w http.ResponseWriter, r *http.Request, v any) error {
	if r.ContentLength > ragMaxBody {
		return fmt.Errorf("invalid: request body exceeds %d bytes", ragMaxBody)
	}
	if r.Body == nil {
		return errors.New("invalid: empty body")
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, ragMaxBody))
	if err != nil {
		return fmt.Errorf("invalid: request body too large or unreadable")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return errors.New("invalid: empty body")
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}

func (s *Server) resolveRAGAgentID(r *http.Request, idOrName string) string {
	idOrName = strings.TrimSpace(idOrName)
	if idOrName == "" || s.Agents == nil {
		return idOrName
	}
	if a, err := s.Agents.Get(r.Context(), idOrName); err == nil {
		return a.ID
	}
	return idOrName
}

func (s *Server) ragStatus(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	st, err := s.RAG.Status(r.Context())
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) ragMetrics(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	m, err := s.RAG.Metrics(r.Context())
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) ragListCollections(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	list, err := s.RAG.ListCollections(r.Context())
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) ragCreateCollection(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	var req rag.CreateCollectionRequest
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	c, err := s.RAG.CreateCollection(r.Context(), req, actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) ragGetCollection(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	c, err := s.RAG.GetCollection(r.Context(), r.PathValue("name"))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) ragDeleteCollection(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	if r.URL.Query().Get("confirm") != "true" && r.Header.Get("X-DockWeave-Confirm") != "true" {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("invalid: destructive RAG delete requires confirm=true"))
		return
	}
	if err := s.RAG.DeleteCollection(r.Context(), r.PathValue("name"), actor(r)); err != nil {
		s.ragFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ragReindexCollection(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	var req model.RAGReindexRequest
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	c, job, err := s.RAG.ReindexCollection(r.Context(), r.PathValue("name"), req, actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"collection": c, "job": job})
}

func (s *Server) ragListSources(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	list, err := s.RAG.ListSources(r.Context(), r.PathValue("name"))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) ragAddSource(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	var req rag.AddSourceRequest
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	src, err := s.RAG.AddSource(r.Context(), r.PathValue("name"), req, actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, src)
}

func (s *Server) ragDeleteSource(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	if r.URL.Query().Get("confirm") != "true" && r.Header.Get("X-DockWeave-Confirm") != "true" {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("invalid: destructive RAG delete requires confirm=true"))
		return
	}
	if err := s.RAG.DeleteSource(r.Context(), r.PathValue("name"), r.PathValue("source"), actor(r)); err != nil {
		s.ragFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ragListDocuments(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	list, err := s.RAG.ListDocuments(r.Context(), r.PathValue("name"))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) ragDeleteDocument(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("path query parameter is required"))
		return
	}
	if r.URL.Query().Get("confirm") != "true" && r.Header.Get("X-DockWeave-Confirm") != "true" {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("invalid: destructive RAG delete requires confirm=true"))
		return
	}
	if err := s.RAG.DeleteDocument(r.Context(), r.PathValue("name"), path, actor(r)); err != nil {
		s.ragFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ragStartIndex(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	job, err := s.RAG.StartIndexJob(r.Context(), r.PathValue("name"), actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) ragListJobs(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	list, err := s.RAG.ListJobs(r.Context(), r.URL.Query().Get("collection"), 100)
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) ragGetJob(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	j, err := s.RAG.GetJob(r.Context(), r.PathValue("id"))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, j)
}

func (s *Server) ragCancelJob(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	if err := s.RAG.CancelJob(r.Context(), r.PathValue("id"), actor(r)); err != nil {
		s.ragFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type ragQueryRequest struct {
	Query     string           `json:"query"`
	Top       int              `json:"top"`
	Mode      string           `json:"mode"`
	MaxChars  int              `json:"max_chars"`
	AgentID   string           `json:"agent_id"`
	Workspace string           `json:"workspace"`
	Filter    rag.SearchFilter `json:"filter"`
}

func (req ragQueryRequest) searchRequest(r *http.Request, s *Server) rag.SearchRequest {
	return rag.SearchRequest{
		Query: req.Query, Top: req.Top, Mode: req.Mode,
		AgentID: s.resolveRAGAgentID(r, req.AgentID), Workspace: req.Workspace, Filter: req.Filter,
	}
}

func (s *Server) ragSearch(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	var req ragQueryRequest
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	sr := req.searchRequest(r, s)
	results, mode, err := s.RAG.SearchWithOptions(r.Context(), r.PathValue("name"), sr)
	if err != nil {
		s.ragFail(w, err)
		return
	}
	s.RAG.RecordSearchAudit(actor(r), r.PathValue("name"), req.Query, mode, len(results))
	writeJSON(w, http.StatusOK, map[string]any{"query": req.Query, "mode": mode, "results": results})
}

func (s *Server) ragContext(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	var req ragQueryRequest
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	sr := req.searchRequest(r, s)
	out, err := s.RAG.ContextWithOptions(r.Context(), r.PathValue("name"), sr, req.MaxChars)
	if err != nil {
		s.ragFail(w, err)
		return
	}
	s.RAG.RecordSearchAudit(actor(r), r.PathValue("name"), req.Query, out.Mode, len(out.Results))
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) ragListGrants(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	list, err := s.RAG.ListGrants(r.Context(), r.PathValue("name"))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) ragAddGrant(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	var req rag.AddGrantRequest
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	if req.Workspace == "" {
		req.AgentID = s.resolveRAGAgentID(r, req.AgentID)
	}
	g, err := s.RAG.AddGrant(r.Context(), r.PathValue("name"), req, actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) ragRevokeGrant(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	target := s.resolveRAGAgentID(r, r.PathValue("target"))
	if strings.HasPrefix(r.PathValue("target"), "workspace:") {
		target = r.PathValue("target")
	}
	if err := s.RAG.RevokeGrant(r.Context(), r.PathValue("name"), target, actor(r)); err != nil {
		s.ragFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ragRetentionPurge(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	var req rag.RetentionRequest
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	rep, err := s.RAG.RetentionPurge(r.Context(), req, actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) ragSubjectReport(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	rep, err := s.RAG.SubjectReport(r.Context(), r.URL.Query().Get("collection"), actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) ragRotateEncryptionKey(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	var req struct {
		KeyFile string `json:"key_file"`
	}
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	if strings.TrimSpace(req.KeyFile) == "" {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("invalid: key_file is required"))
		return
	}
	if err := s.RAG.RotateEncryptionKeyFile(r.Context(), req.KeyFile, actor(r)); err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rotated": true})
}

func (s *Server) ragPruneCache(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	var req struct {
		Model         string `json:"model"`
		OlderThanDays int    `json:"older_than_days"`
	}
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	var cutoff time.Time
	if req.OlderThanDays > 0 {
		cutoff = time.Now().UTC().AddDate(0, 0, -req.OlderThanDays)
	}
	n, err := s.RAG.PruneCache(r.Context(), req.Model, cutoff, actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": n})
}

func (s *Server) ragImportJSON(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	if r.ContentLength > 64<<20 {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("invalid: import body too large"))
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("invalid: cannot read import body"))
		return
	}
	res, err := s.RAG.ImportJSON(r.Context(), r.PathValue("name"), raw, actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) ragSourceChanged(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) || !s.ragRequireAdmin(w, r) {
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := ragDecode(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	n, err := s.RAG.SourceChanged(r.Context(), req.Path, actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"marked_stale": n})
}
