package rag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/model"
)

// AgentBridge is a per-agent, read-only HTTP endpoint exposed over a unix
// socket. It forwards only RAG read operations and pins the agent identity;
// agents never receive the daemon socket or direct Qdrant/embedding access.
type AgentBridge struct {
	AgentID string
	Service *Service
	socket  string
	dir     string
	ln      net.Listener
	server  *http.Server
}

// SocketPath returns the host unix socket path.
func (b *AgentBridge) SocketPath() string { return b.socket }

// Dir returns the per-agent bridge directory (mounted into Docker agents).
func (b *AgentBridge) Dir() string { return b.dir }

// EnsureAgentBridge starts (or returns the existing) per-agent bridge socket.
func (s *Service) EnsureAgentBridge(agentID string) (*AgentBridge, error) {
	if err := s.require(); err != nil {
		return nil, err
	}
	agentID = strings.TrimSpace(agentID)
	if err := model.ValidateName("agent", agentID); err != nil {
		return nil, err
	}
	s.bridgeMu.Lock()
	defer s.bridgeMu.Unlock()
	if s.bridges == nil {
		s.bridges = map[string]*AgentBridge{}
	}
	if b := s.bridges[agentID]; b != nil {
		if _, err := os.Stat(b.socket); err == nil {
			return b, nil
		}
		delete(s.bridges, agentID)
		_ = b.close()
	}
	dir := filepath.Join(s.cfg.Root, "bridges", agentID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create rag bridge dir: %w", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return nil, err
	}
	sock := filepath.Join(dir, "rag.sock")
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return nil, fmt.Errorf("listen rag bridge: %w", err)
	}
	// Socket is scoped to one agent and read-only; parent dir stays under the
	// daemon-owned 0700 RAG root on the host. 0660/mount-safe mode lets the
	// container UID connect through its dedicated bind mount.
	_ = os.Chmod(sock, 0o666)
	b := &AgentBridge{AgentID: agentID, Service: s, socket: sock, dir: dir, ln: ln}
	b.server = &http.Server{
		Handler:           b.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
	}
	go func() { _ = b.server.Serve(ln) }()
	s.bridges[agentID] = b
	s.logAudit("rag.bridge_started", "daemon", "agent "+agentID)
	return b, nil
}

func (b *AgentBridge) close() error {
	if b == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if b.server != nil {
		_ = b.server.Shutdown(ctx)
	}
	if b.ln != nil {
		_ = b.ln.Close()
	}
	_ = os.Remove(b.socket)
	// keep dir name/login out of error paths
	return nil
}

func (s *Service) closeBridges() {
	s.bridgeMu.Lock()
	defer s.bridgeMu.Unlock()
	for id, b := range s.bridges {
		_ = b.close()
		delete(s.bridges, id)
	}
}

// GetAgentBridge returns an existing bridge for status/diagnostics.
func (s *Service) GetAgentBridge(agentID string) *AgentBridge {
	s.bridgeMu.Lock()
	defer s.bridgeMu.Unlock()
	return s.bridges[agentID]
}

func (b *AgentBridge) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && path == "/api/v1/rag/status":
			st, err := b.Service.Status(r.Context())
			if err != nil {
				b.writeErr(w, err)
				return
			}
			// Scope counts to collections granted to this agent.
			cols, _ := b.Service.store.ListCollections(r.Context())
			var allowed []*model.RAGCollection
			for _, c := range cols {
				if ok, _ := b.Service.store.CanAccess(r.Context(), c.ID, b.AgentID, "read"); ok {
					allowed = append(allowed, c)
				}
			}
			st.Collections = len(allowed)
			st.Documents, st.Chunks = 0, 0
			for _, c := range allowed {
				d, _ := b.Service.store.CountDocuments(r.Context(), c.ID)
				ch, _ := b.Service.store.CountChunks(r.Context(), c.ID)
				st.Documents += d
				st.Chunks += ch
			}
			st.Metrics = nil
			b.writeJSON(w, http.StatusOK, st)
		case r.Method == http.MethodGet && path == "/api/v1/rag/collections":
			cols, err := b.Service.store.ListCollections(r.Context())
			if err != nil {
				b.writeErr(w, err)
				return
			}
			out := []*model.RAGCollection{}
			for _, c := range cols {
				if ok, _ := b.Service.store.CanAccess(r.Context(), c.ID, b.AgentID, "read"); ok {
					out = append(out, c)
				}
			}
			b.writeJSON(w, http.StatusOK, out)
		case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/rag/collections/"):
			rest := strings.TrimPrefix(path, "/api/v1/rag/collections/")
			parts := strings.Split(rest, "/")
			if len(parts) != 2 || (parts[1] != "search" && parts[1] != "context") {
				b.writeJSON(w, http.StatusNotFound, errorBody("not_found", "not found"))
				return
			}
			collection, err := urlUnescape(parts[0])
			if err != nil {
				b.writeJSON(w, http.StatusBadRequest, errorBody("invalid", "invalid collection"))
				return
			}
			var req struct {
				Query    string       `json:"query"`
				Top      int          `json:"top"`
				Mode     string       `json:"mode"`
				MaxChars int          `json:"max_chars"`
				Filter   SearchFilter `json:"filter"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
				b.writeJSON(w, http.StatusBadRequest, errorBody("invalid", "invalid JSON"))
				return
			}
			sr := SearchRequest{Query: req.Query, Top: req.Top, Mode: req.Mode, AgentID: b.AgentID, Filter: req.Filter}
			if parts[1] == "search" {
				res, mode, err := b.Service.SearchWithOptions(r.Context(), collection, sr)
				if err != nil {
					b.writeErr(w, err)
					return
				}
				b.Service.RecordSearchAudit("agent:"+b.AgentID, collection, req.Query, mode, len(res))
				b.writeJSON(w, http.StatusOK, map[string]any{"query": req.Query, "mode": mode, "results": res})
				return
			}
			out, err := b.Service.ContextWithOptions(r.Context(), collection, sr, req.MaxChars)
			if err != nil {
				b.writeErr(w, err)
				return
			}
			b.Service.RecordSearchAudit("agent:"+b.AgentID, collection, req.Query, out.Mode, len(out.Results))
			b.writeJSON(w, http.StatusOK, out)
		default:
			if r.Method != http.MethodGet && r.Method != http.MethodPost {
				b.writeJSON(w, http.StatusMethodNotAllowed, errorBody("forbidden", "rag bridge is read-only"))
				return
			}
			b.writeJSON(w, http.StatusNotFound, errorBody("not_found", "not found"))
		}
	})
}

func (b *AgentBridge) writeErr(w http.ResponseWriter, err error) {
	status, code := http.StatusBadGateway, "rag_error"
	switch {
	case errors.Is(err, ErrDisabled):
		status, code = http.StatusNotImplemented, "rag_disabled"
	case errors.Is(err, ErrForbidden):
		status, code = http.StatusForbidden, "forbidden"
	case errors.Is(err, ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrRateLimited):
		status, code = http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, ErrBusy):
		status, code = http.StatusConflict, "busy"
	case strings.Contains(strings.ToLower(err.Error()), "invalid"):
		status, code = http.StatusBadRequest, "invalid"
	}
	b.writeJSON(w, status, errorBody(code, err.Error()))
}

func (b *AgentBridge) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func errorBody(code, msg string) map[string]any {
	return map[string]any{"error": map[string]string{"code": code, "message": msg}}
}

func urlUnescape(s string) (string, error) {
	// path segments are simple names; support %2F-free unescape only
	if strings.ContainsAny(s, "/\\") {
		return "", errors.New("invalid")
	}
	return strings.ReplaceAll(s, "%20", " "), nil
}
