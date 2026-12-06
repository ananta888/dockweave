package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTeamAgentReqValidate(t *testing.T) {
	ok := teamAgentReq{CompanyID: "43b81f94-5079", DockweaveAgent: "web-lead", Name: "Lead", Role: "ceo", Mode: "orchestrate"}
	if msg := ok.validate(); msg != "" {
		t.Fatalf("valid request rejected: %s", msg)
	}
	if ok.TimeoutSec != 300 || len(ok.extraArgs) != 1 || ok.extraArgs[0] != "orchestrate" {
		t.Fatalf("defaults not applied: %+v", ok)
	}
	bad := []teamAgentReq{
		{DockweaveAgent: "a", Name: "A", Role: "qa"},
		{CompanyID: "c", DockweaveAgent: "../x", Name: "A", Role: "qa"},
		{CompanyID: "c", DockweaveAgent: "a", Name: "", Role: "qa"},
		{CompanyID: "c", DockweaveAgent: "a", Name: "A", Role: "boss"},
		{CompanyID: "c", DockweaveAgent: "a", Name: "A", Role: "qa", Mode: "rm"},
		{CompanyID: "c d", DockweaveAgent: "a", Name: "A", Role: "qa"},
		{CompanyID: "c", DockweaveAgent: "a", Name: "A", Role: "qa", HostWorkspace: "rel/path"},
		{CompanyID: "c", DockweaveAgent: "a", Name: "A", Role: "qa", TeamName: "x\ny"},
		{CompanyID: "c", DockweaveAgent: "a", Name: "A", Role: "qa", HeartbeatMinutes: -1},
	}
	for i, q := range bad {
		if q.validate() == "" {
			t.Errorf("case %d accepted: %+v", i, q)
		}
	}
}

func TestTeamEnv(t *testing.T) {
	env := teamEnv("c1", "Docs", "/srv/project", 900)
	if !strings.HasSuffix(env["DOCKWEAVE_PAPERCLIP_ROLES"], filepath.Join("teams", "c1-roles.json")) ||
		env["DOCKWEAVE_PAPERCLIP_TEAM"] != "Docs" || env["DOCKWEAVE_HOST_WORKSPACE"] != "/srv/project" ||
		env["DOCKWEAVE_TIMEOUT"] != "870" {
		t.Fatalf("unexpected env: %v", env)
	}
	if _, ok := teamEnv("c1", "", "", 60)["DOCKWEAVE_HOST_WORKSPACE"]; ok {
		t.Fatal("empty workspace must not be set")
	}
}

func TestPaperclipTeamRolesWritesFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	s := &Server{}
	body := `{"company_id":"c1","roles":{"backend":"a-1","reviewer":"b-2"}}`
	rec := httptest.NewRecorder()
	s.paperclipTeamRoles(rec, httptest.NewRequest(http.MethodPut, "/paperclip/team-roles", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	path := filepath.Join(home, ".config", "dockweave", "teams", "c1-roles.json")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("roles file: %v %v", info, err)
	}
	var roles map[string]string
	raw, _ := os.ReadFile(path)
	if json.Unmarshal(raw, &roles) != nil || roles["backend"] != "a-1" {
		t.Fatalf("content: %s", raw)
	}
	for _, b := range []string{`{"company_id":"../x","roles":{"a":"b"}}`, `{"company_id":"c1","roles":{"Bad Key":"b"}}`, `{"company_id":"c1","roles":{}}`} {
		rec := httptest.NewRecorder()
		s.paperclipTeamRoles(rec, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(b)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", b, rec.Code)
		}
	}
}
