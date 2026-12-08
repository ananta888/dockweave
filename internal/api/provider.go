package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/credentialbroker"
)

// openAICompatSpec describes one OpenAI-compatible provider that the broker
// exposes (a passthrough API like DeepSeek, or the translated Claude frontend).
type openAICompatSpec struct {
	brokerProvider string            // broker provider name (path segment)
	providerName   string            // opencode provider key
	displayName    string            // provider display name
	defaultCred    string            // default credential name
	defaultModel   string            // default model
	models         map[string]string // model id -> display name
}

var deepseekSpec = openAICompatSpec{
	brokerProvider: "deepseek",
	providerName:   "dockweave-deepseek",
	displayName:    "DeepSeek via DockWeave",
	defaultCred:    "deepseek-main",
	defaultModel:   "deepseek-flash",
	models: map[string]string{
		"deepseek-flash":  "DeepSeek Flash",
		"deepseek-v4-pro": "DeepSeek V4 Pro",
	},
}

var claudeOpenAISpec = openAICompatSpec{
	brokerProvider: "claude-openai",
	providerName:   "dockweave-claude",
	displayName:    "Claude (Abo) via DockWeave",
	defaultCred:    "claude-main",
	defaultModel:   "claude-sonnet-4-5",
	models: map[string]string{
		"claude-sonnet-4-5": "Claude Sonnet 4.5",
		"claude-opus-4-1":   "Claude Opus 4.1",
		"claude-haiku-4-5":  "Claude Haiku 4.5",
	},
}

// enableDeepSeek writes an OpenAI-compatible provider block into an opencode
// agent's config. The agent receives only a short-lived dws_ session token;
// the real DeepSeek key stays in the vault.
func (s *Server) enableDeepSeek(w http.ResponseWriter, r *http.Request) {
	s.enableOpenAICompatProvider(w, r, deepseekSpec)
}

// enableClaudeOpenAI writes the translated Claude frontend into an opencode
// agent's config (the broker translates chat completions to Anthropic).
func (s *Server) enableClaudeOpenAI(w http.ResponseWriter, r *http.Request) {
	s.enableOpenAICompatProvider(w, r, claudeOpenAISpec)
}

// enableOpenAICompatProvider is the shared implementation of enableDeepSeek and
// enableClaudeOpenAI: grant + mint a session + write the opencode provider block.
func (s *Server) enableOpenAICompatProvider(w http.ResponseWriter, r *http.Request, spec openAICompatSpec) {
	a, err := s.Agents.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if a.Type != "opencode" {
		writeErr(w, http.StatusBadRequest, "invalid", errors.New("provider activation supports opencode agents"))
		return
	}
	if s.Broker == nil {
		writeErr(w, http.StatusServiceUnavailable, "broker_unavailable",
			errors.New("credential broker admin socket is not configured"))
		return
	}
	var req struct {
		Credential string `json:"credential"`
		Model      string `json:"model"`
		TTL        string `json:"ttl"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Credential == "" {
		req.Credential = spec.defaultCred
	}
	if req.Model == "" {
		req.Model = spec.defaultModel
	}
	if req.TTL == "" {
		req.TTL = "8h"
	}

	agent := a.Name
	grants, err := s.Broker.ListGrants(r.Context(), agent)
	if err != nil {
		s.fail(w, err)
		return
	}
	var grant *credentialbroker.Grant
	for i := range grants {
		if grants[i].Credential == req.Credential && grants[i].Provider == spec.brokerProvider {
			grant = &grants[i]
			break
		}
	}
	if grant == nil {
		grant, err = s.Broker.AddGrant(r.Context(), credentialbroker.Grant{
			Agent: agent, Credential: req.Credential, Provider: spec.brokerProvider,
			Models: []string{"*"}, Limits: credentialbroker.DefaultLimits(),
		})
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	mint, err := s.Broker.MintSession(r.Context(), agent, grant.ID, req.Credential, req.TTL)
	if err != nil {
		s.fail(w, err)
		return
	}

	paths, err := s.Agents.AgentPaths(r.Context(), a.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	gateway, err := s.Agents.Docker.NetworkGateway(r.Context(), "bridge")
	if err != nil || gateway == "" {
		gateway = "172.17.0.1"
	}
	baseURL := OpenCodeBaseURL(gateway, spec.brokerProvider)

	configPath := filepath.Join(paths.MemoryDir, ".config", "opencode", "opencode.json")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		s.fail(w, err)
		return
	}
	cfg := map[string]any{}
	if b, err := os.ReadFile(configPath); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	providers, _ := cfg["provider"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
	}
	models := map[string]any{}
	for id, name := range spec.models {
		models[id] = map[string]any{"name": name}
	}
	providers[spec.providerName] = map[string]any{
		"npm":  "@ai-sdk/openai-compatible",
		"name": spec.displayName,
		"options": map[string]any{
			"baseURL": baseURL,
			"apiKey":  mint.Token,
		},
		"models": models,
	}
	cfg["provider"] = providers
	cfg["model"] = spec.providerName + "/" + req.Model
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

	// Best effort: tell the running OpenCode server to reload its config.
	if cid, err := s.Agents.Docker.FindByAgent(r.Context(), a.ID); err == nil && cid != "" {
		_, _ = s.Agents.Docker.ExecOutput(r.Context(), cid, []string{
			"env", "HOME=/memory", "/memory/.local/bin/opencode", "reload",
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"provider":   spec.providerName,
		"model":      req.Model,
		"session_id": mint.Session.ID,
		"expires_at": mint.Session.ExpiresAt.Format(time.RFC3339),
		"config":     configPath,
	})
}

// OpenCodeBaseURL builds the broker gateway URL for an OpenAI-compatible
// provider. It is exported for tests/documentation.
func OpenCodeBaseURL(gateway, brokerProvider string) string {
	if strings.TrimSpace(gateway) == "" {
		gateway = "172.17.0.1"
	}
	return fmt.Sprintf("http://%s:8787/p/%s", gateway, brokerProvider)
}
