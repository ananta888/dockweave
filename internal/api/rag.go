package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/ananta888/dockweave/internal/rag"
)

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

func (s *Server) ragFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, rag.ErrDisabled):
		writeErr(w, http.StatusNotImplemented, "rag_disabled", err)
	case errors.Is(err, rag.ErrForbidden):
		writeErr(w, http.StatusForbidden, "forbidden", err)
	case errors.Is(err, rag.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", err)
	case strings.Contains(strings.ToLower(err.Error()), "invalid"):
		writeErr(w, http.StatusBadRequest, "invalid", err)
	default:
		writeErr(w, http.StatusBadGateway, "rag_error", err)
	}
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
	if s.ragUnavailable(w) {
		return
	}
	var req rag.CreateCollectionRequest
	if err := jsonDecode(r, &req); err != nil {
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
	if s.ragUnavailable(w) {
		return
	}
	if err := s.RAG.DeleteCollection(r.Context(), r.PathValue("name"), actor(r)); err != nil {
		s.ragFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
	if s.ragUnavailable(w) {
		return
	}
	var req rag.AddSourceRequest
	if err := jsonDecode(r, &req); err != nil {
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
	if s.ragUnavailable(w) {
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
	if s.ragUnavailable(w) {
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("path query parameter is required"))
		return
	}
	if err := s.RAG.DeleteDocument(r.Context(), r.PathValue("name"), path, actor(r)); err != nil {
		s.ragFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ragStartIndex(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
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

type ragQueryRequest struct {
	Query    string `json:"query"`
	Top      int    `json:"top"`
	Mode     string `json:"mode"`
	MaxChars int    `json:"max_chars"`
	AgentID  string `json:"agent_id"`
}

func (s *Server) ragSearch(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	var req ragQueryRequest
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	results, mode, err := s.RAG.Search(r.Context(), r.PathValue("name"), req.Query, req.Top, req.Mode, req.AgentID)
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": req.Query, "mode": mode, "results": results})
}

func (s *Server) ragContext(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	var req ragQueryRequest
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	out, err := s.RAG.Context(r.Context(), r.PathValue("name"), req.Query, req.Top, req.MaxChars, req.Mode, req.AgentID)
	if err != nil {
		s.ragFail(w, err)
		return
	}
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
	if s.ragUnavailable(w) {
		return
	}
	var req rag.AddGrantRequest
	if err := jsonDecode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	g, err := s.RAG.AddGrant(r.Context(), r.PathValue("name"), req, actor(r))
	if err != nil {
		s.ragFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) ragRevokeGrant(w http.ResponseWriter, r *http.Request) {
	if s.ragUnavailable(w) {
		return
	}
	if err := s.RAG.RevokeGrant(r.Context(), r.PathValue("name"), r.PathValue("target"), actor(r)); err != nil {
		s.ragFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// jsonDecode is a small helper for strict-ish request bodies.
func jsonDecode(r *http.Request, v any) error {
	if r.Body == nil {
		return fmt.Errorf("invalid: empty body")
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}
