package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ananta888/dockweave/internal/agentconfig"
)

// localProviderName is the opencode provider key DockWeave owns for a local,
// OpenAI-compatible model server (llama-server, vLLM, Ollama, ...).
const localProviderName = "dockweave-local"

var localModelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

// validLocalBaseURL accepts an http(s) URL an agent container can reach: the
// host's loopback is the container itself there, so it is rejected.
func validLocalBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("base_url must be an http(s) URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("base_url must not contain credentials, a query or a fragment")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return errors.New("base_url points at the loopback, which is the container itself; use the Docker bridge gateway (e.g. 172.17.0.1)")
	}
	return nil
}

// enableLocalProvider points an opencode agent at a local OpenAI-compatible
// model server without credentials: it writes the provider block
// "dockweave-local" and selects the model. Other providers stay untouched.
func (s *Server) enableLocalProvider(w http.ResponseWriter, r *http.Request) {
	a, err := s.Agents.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if a.Type != "opencode" && a.Type != "hermes" {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("local provider activation supports opencode and hermes agents"))
		return
	}
	var req struct {
		BaseURL string `json:"base_url"`
		Model   string `json:"model"`
		Name    string `json:"name"`
		Tools   *bool  `json:"tools"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", fmt.Errorf("decode body: %w", err))
		return
	}
	req.BaseURL = strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	if err := validLocalBaseURL(req.BaseURL); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", err)
		return
	}
	if !localModelRe.MatchString(req.Model) {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("model is required (letters, digits, . _ : / -)"))
		return
	}
	if req.Name == "" {
		req.Name = req.Model
	}
	tools := req.Tools == nil || *req.Tools

	paths, err := s.Agents.AgentPaths(r.Context(), a.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if a.Type == "hermes" {
		if err := agentconfig.SetHermesModel(paths.MemoryDir, a.UID, a.GID, req.BaseURL, req.Model); err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "provider": "custom", "model": req.Model,
			"config": filepath.Join(paths.MemoryDir, ".hermes", "config.yaml"),
		})
		return
	}
	configPath := filepath.Join(paths.MemoryDir, ".config", "opencode", "opencode.json")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		s.fail(w, err)
		return
	}
	cfg := map[string]any{}
	if b, err := os.ReadFile(configPath); err == nil {
		if err := json.Unmarshal(b, &cfg); err != nil {
			writeErr(w, http.StatusConflict, "invalid", fmt.Errorf("existing opencode.json is not valid JSON: %w", err))
			return
		}
	}
	providers, _ := cfg["provider"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
	}
	providers[localProviderName] = map[string]any{
		"npm":     "@ai-sdk/openai-compatible",
		"name":    "Local model (DockWeave)",
		"options": map[string]any{"baseURL": req.BaseURL},
		"models":  map[string]any{req.Model: map[string]any{"name": req.Name, "tools": tools}},
	}
	cfg["provider"] = providers
	cfg["model"] = localProviderName + "/" + req.Model
	cfg["small_model"] = localProviderName + "/" + req.Model
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := os.WriteFile(configPath, append(out, '\n'), 0o644); err != nil {
		s.fail(w, err)
		return
	}
	_ = os.Chown(configPath, a.UID, a.GID)
	_ = os.Chown(filepath.Dir(configPath), a.UID, a.GID)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "provider": localProviderName, "model": req.Model, "config": configPath,
	})
}

// getInstructions returns the role instructions (/agent/AGENTS.md).
func (s *Server) getInstructions(w http.ResponseWriter, r *http.Request) {
	content, err := s.Agents.Instructions(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"content": content})
}

// putInstructions sets the role instructions; the harness gets them as its
// global instruction file (AGENTS.md / CLAUDE.md) at the next start.
func (s *Server) putInstructions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*agentconfig.MaxInstructions)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid", fmt.Errorf("decode body: %w", err))
		return
	}
	if len(req.Content) > agentconfig.MaxInstructions {
		writeErr(w, http.StatusBadRequest, "invalid", fmt.Errorf("instructions larger than %d bytes", agentconfig.MaxInstructions))
		return
	}
	if err := s.Agents.SetInstructions(r.Context(), r.PathValue("id"), req.Content, actor(r)); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bytes": len(req.Content)})
}
