package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Team provisioning from templates (web UI "Team aus Vorlage"). The DockWeave
// side (agents, grants, MCP, skills, providers) goes from the browser through
// the authorized /api proxy; the gateway only adds what needs the local
// Paperclip CLI: companies and process agents with role, title and reporting
// line.

// paperclipRoles are the agent roles Paperclip accepts.
var paperclipRoles = map[string]bool{
	"ceo": true, "cto": true, "cmo": true, "cfo": true, "security": true, "engineer": true,
	"designer": true, "pm": true, "qa": true, "devops": true, "researcher": true, "general": true,
}

var (
	dockweaveAgentNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	companyIDRe          = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	// role keys; a leading "_" marks meta entries such as _reviewer
	roleKeyRe = regexp.MustCompile(`^_?[a-z][a-z0-9_-]{0,31}$`)
)

// teamRolesPath is the roles file (role -> Paperclip agent id) of one team,
// read by the wrapper in orchestrate mode via DOCKWEAVE_PAPERCLIP_ROLES.
func teamRolesPath(companyID string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "dockweave", "teams", companyID+"-roles.json")
}

// teamEnv is the per-agent environment of a template team. Values set here win
// over ~/.config/dockweave/paperclip.env in the wrapper.
func teamEnv(companyID, teamName, hostWorkspace string, timeoutSec int) map[string]string {
	env := map[string]string{"DOCKWEAVE_PAPERCLIP_ROLES": teamRolesPath(companyID)}
	// the wrapper waits for the agent a bit less than Paperclip waits for the process
	if timeoutSec > 90 {
		env["DOCKWEAVE_TIMEOUT"] = strconv.Itoa(timeoutSec - 30)
	}
	if teamName != "" {
		env["DOCKWEAVE_PAPERCLIP_TEAM"] = teamName
	}
	if hostWorkspace != "" {
		env["DOCKWEAVE_HOST_WORKSPACE"] = hostWorkspace
	}
	return env
}

// repoDir is the DockWeave checkout the gateway runs from (wrapper scripts,
// integrations used as skill sources).
func (s *Server) repoDir() string {
	command, cwd := s.paperclipAdapter()
	if dir := filepath.Dir(filepath.Dir(filepath.Dir(command))); fileExists(filepath.Join(dir, "integrations")) {
		return dir
	}
	return cwd
}

func (s *Server) paperclipCreateCompany(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}
	payload := map[string]any{"name": strings.TrimSpace(req.Name)}
	if d := strings.TrimSpace(req.Description); d != "" {
		payload["description"] = d
	}
	raw, _ := json.Marshal(payload)
	out, err := s.runPaperclip(r.Context(), 30*time.Second, "company", "create", "--payload-json", string(raw), "--json")
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, json.RawMessage(out))
}

// teamAgentReq describes one Paperclip process agent of a team.
type teamAgentReq struct {
	CompanyID        string `json:"company_id"`
	DockweaveAgent   string `json:"dockweave_agent"`
	Name             string `json:"name"`
	Role             string `json:"role"`
	Title            string `json:"title"`
	ReportsTo        string `json:"reports_to"`
	Mode             string `json:"mode"` // "" or "orchestrate" (lead)
	TimeoutSec       int    `json:"timeout_sec"`
	HeartbeatMinutes int    `json:"heartbeat_minutes"` // 0 = no heartbeat, wake on assignment only
	Capabilities     string `json:"capabilities"`
	// Team settings handed to the wrapper through adapterConfig.env.
	TeamName      string `json:"team_name"`
	HostWorkspace string `json:"host_workspace"` // host path of the project (DONE gate)
	extraArgs     []string
}

func (q *teamAgentReq) validate() string {
	q.Name = strings.TrimSpace(q.Name)
	switch {
	case q.CompanyID == "":
		return "company_id is required"
	case !dockweaveAgentNameRe.MatchString(q.DockweaveAgent):
		return "dockweave_agent must be a DockWeave agent name"
	case q.Name == "" || len(q.Name) > 80:
		return "name is required (max 80 characters)"
	case !paperclipRoles[q.Role]:
		return "role must be one of ceo, cto, cmo, cfo, security, engineer, designer, pm, qa, devops, researcher, general"
	case q.Mode != "" && q.Mode != "orchestrate":
		return "mode must be empty or orchestrate"
	case q.HeartbeatMinutes < 0 || q.HeartbeatMinutes > 1440:
		return "heartbeat_minutes must be between 0 and 1440"
	case !companyIDRe.MatchString(q.CompanyID):
		return "invalid company_id"
	case q.HostWorkspace != "" && !filepath.IsAbs(q.HostWorkspace):
		return "host_workspace must be an absolute path"
	case len(q.TeamName) > 80 || strings.ContainsAny(q.TeamName, "\n\r"):
		return "team_name must be one line (max 80 characters)"
	}
	if q.TimeoutSec <= 0 {
		q.TimeoutSec = 300
	}
	if q.TimeoutSec > 3600 {
		q.TimeoutSec = 3600
	}
	if q.Mode == "orchestrate" {
		q.extraArgs = []string{"orchestrate"}
	}
	return ""
}

// ensureTeamAgent creates or updates (matched by name within the company) a
// Paperclip process agent that delegates to a DockWeave agent.
func (s *Server) ensureTeamAgent(ctx context.Context, q *teamAgentReq) (string, []byte, error) {
	command, cwd := s.paperclipAdapter()
	adapter := map[string]any{
		"command": command, "args": append([]string{q.DockweaveAgent}, q.extraArgs...),
		"cwd": cwd, "timeoutSec": q.TimeoutSec,
		"env": teamEnv(q.CompanyID, q.TeamName, q.HostWorkspace, q.TimeoutSec),
	}
	heartbeat := map[string]any{"enabled": q.HeartbeatMinutes > 0, "maxConcurrentRuns": 1}
	if q.HeartbeatMinutes > 0 {
		heartbeat["intervalMinutes"] = q.HeartbeatMinutes
	}
	payload := map[string]any{
		"name": q.Name, "role": q.Role, "adapterType": "process", "adapterConfig": adapter,
		"runtimeConfig": map[string]any{"heartbeat": heartbeat},
	}
	if q.Title != "" {
		payload["title"] = q.Title
	}
	if q.ReportsTo != "" {
		payload["reportsTo"] = q.ReportsTo
	}
	if q.Capabilities != "" {
		payload["capabilities"] = q.Capabilities
	}
	raw, err := s.runPaperclip(ctx, 10*time.Second, "agent", "list", "--company-id", q.CompanyID, "--json")
	if err != nil {
		return "", nil, err
	}
	var list []map[string]any
	_ = json.Unmarshal(raw, &list)
	for _, a := range list {
		if a["name"] == q.Name {
			id, _ := a["id"].(string)
			delete(payload, "name")
			body, _ := json.Marshal(payload)
			out, err := s.runPaperclip(ctx, 30*time.Second, "agent", "update", id, "--payload-json", string(body), "--json")
			return "updated", out, err
		}
	}
	body, _ := json.Marshal(payload)
	out, err := s.runPaperclip(ctx, 30*time.Second,
		"agent", "create", "--company-id", q.CompanyID, "--payload-json", string(body), "--json")
	return "created", out, err
}

func (s *Server) paperclipTeamAgent(w http.ResponseWriter, r *http.Request) {
	var q teamAgentReq
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid body"})
		return
	}
	if msg := q.validate(); msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	action, out, err := s.ensureTeamAgent(r.Context(), &q)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"action": action, "agent": json.RawMessage(out)})
}

// teamSkillSources lists the skill folders shipped in the checkout that team
// templates may reference by key (absolute path for the daemon's skill copy).
func (s *Server) teamSkillSources() map[string]string {
	out := map[string]string{}
	dir := filepath.Join(s.repoDir(), "integrations", "decision-mcp")
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err == nil {
		out["decision-mcp"] = dir
	}
	return out
}

// paperclipTeamRoles writes the roles file of a team: worker role key ->
// Paperclip agent id. The lead delegates child issues by these keys.
func (s *Server) paperclipTeamRoles(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CompanyID string            `json:"company_id"`
		Roles     map[string]string `json:"roles"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !companyIDRe.MatchString(req.CompanyID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "company_id is required"})
		return
	}
	if len(req.Roles) == 0 || len(req.Roles) > 32 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "roles must have 1-32 entries"})
		return
	}
	for k, v := range req.Roles {
		if !roleKeyRe.MatchString(k) || !companyIDRe.MatchString(v) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid role entry: " + k})
			return
		}
	}
	path := teamRolesPath(req.CompanyID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	body, _ := json.MarshalIndent(req.Roles, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(body, '\n'), 0o600); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "roles": len(req.Roles)})
}
