package nativeagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const opencodeServiceFile = "/memory/.local/state/opencode/service.json"
const opencodeSessionFile = "/memory/.dockweave/opencode-session"

// opencodePromptScript drives the OpenCode v2 HTTP API from inside the
// container. It never sees the DockWeave prompt as shell text: argv is passed
// directly to execve.
//
// Modes:
//   - prompt:  argv = [url, sid, password, prompt, timeout_s]; submits the
//     prompt, waits for the turn, and returns its text — or, if the agent
//     asked a question (a pending OpenCode form with kind "question"), the
//     question with its answer options and a resume token.
//   - answer:  argv = [url, sid, password, "", timeout_s, answer_json]; replies
//     to a pending question form (answer_json = {"formID","key","answer"}),
//     waits for the resumed turn, and returns its text (or the next question).
const opencodePromptScript = `
import base64, json, sys, time, urllib.request
url, sid, password, prompt, timeout_s = sys.argv[1:6]
answer_json = sys.argv[6] if len(sys.argv) > 6 else None
timeout_s = float(timeout_s)
auth = "Basic " + base64.b64encode(("opencode:" + password).encode()).decode()

def call(path, method="GET", body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(url + path, data=data, method=method,
        headers={"Authorization": auth, "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=30) as resp:
        raw = resp.read()
        return json.loads(raw) if raw else {}

def pending_question(sid):
    for f in call("/api/session/%s/form" % sid).get("data", []) or []:
        if (f.get("metadata") or {}).get("kind") != "question":
            continue
        fields = f.get("fields", []) or []
        texts, options, keys = [], [], []
        for field in fields:
            keys.append(field.get("key", ""))
            if field.get("title"):
                texts.append(field["title"])
            if field.get("description"):
                texts.append(field["description"])
            for o in field.get("options", []) or []:
                v = o.get("value")
                if v is None:
                    v = o.get("label")
                if v:
                    options.append(v)
        # One resume token per question; only the first field is answered by
        # the single answer string (the common single-question case).
        resume = json.dumps({"formID": f.get("id"), "key": (keys[0] if keys else "q0")})
        return {"text": "\n".join(texts).strip(), "options": options, "resume": resume}
    return None

submitted = False
try:
    if answer_json:
        a = json.loads(answer_json)
        call("/api/session/%s/form/%s/reply" % (sid, a.get("formID", "")), "POST",
             {"answer": {a.get("key", "q0"): a.get("answer", "")}})
        submitted = True
        started = int(time.time() * 1000)
    else:
        if not sid:
            sessions = call("/api/session").get("data", [])
            if not sessions:
                raise RuntimeError("no opencode session")
            sid = sessions[0]["id"]
        user = call("/api/session/%s/prompt" % sid, "POST", {"text": prompt})
        submitted = True
        started = user.get("data", {}).get("time", {}).get("created", 0)
    deadline = time.time() + timeout_s
    state = {}
    while time.time() < deadline:
        state = call("/api/session/%s" % sid).get("data", {})
        t = state.get("time", {})
        if t.get("idle", 0) and t.get("idle", 0) >= started:
            break
        time.sleep(0.3)
    q = pending_question(sid)
    if q:
        print(json.dumps({"session": sid, "question": q}))
        sys.exit(0)
    msgs = call("/api/session/%s/message" % sid).get("data", [])
    msgs = [m for m in msgs if m.get("time", {}).get("created", 0) >= started]
    msgs.sort(key=lambda m: m.get("time", {}).get("created", 0))
    parts = []
    for m in msgs:
        if m.get("type") != "assistant":
            continue
        for c in m.get("content", []):
            if c.get("type") == "text" and c.get("text"):
                parts.append(c["text"])
    outcome = state.get("outcome", "")
    if outcome and outcome not in ("succeeded", "idle"):
        raise RuntimeError("session outcome: " + outcome)
    print(json.dumps({"session": sid, "text": "\n".join(parts).strip()}))
except Exception as e:
    print(json.dumps({"session": sid, "submitted": submitted, "error": str(e)}))
`

type opencodeService struct {
	URL      string `json:"url"`
	Password string `json:"password"`
}

// opencodeScriptResult is the JSON the script prints.
type opencodeScriptResult struct {
	Session   string            `json:"session"`
	Text      string            `json:"text"`
	Question  *opencodeQuestion `json:"question"`
	Submitted bool              `json:"submitted"`
	Error     string            `json:"error"`
}

type opencodeQuestion struct {
	Text    string   `json:"text"`
	Options []string `json:"options"`
	Resume  string   `json:"resume"`
}

// opencodeResume is the resume token format for an OpenCode question.
type opencodeResume struct {
	FormID string `json:"formID"`
	Key    string `json:"key"`
}

// opencodeService reads the pinned service and session of the agent.
func (m *Manager) opencodeTarget(ctx context.Context, idOrName string) (cid, url, sid, password string, err error) {
	cid, err = m.FindContainer(ctx, idOrName)
	if err != nil {
		return "", "", "", "", err
	}
	if cid == "" {
		return "", "", "", "", errors.New("agent is not running")
	}
	raw, err := m.Docker.ExecOutput(ctx, cid, []string{"cat", opencodeServiceFile})
	if err != nil {
		return "", "", "", "", fmt.Errorf("read opencode service: %w", err)
	}
	var svc opencodeService
	if err := json.Unmarshal([]byte(raw), &svc); err != nil || svc.URL == "" || svc.Password == "" {
		return "", "", "", "", errors.New("opencode server is not running with a native API")
	}
	sid = ""
	if b, err := m.Docker.ExecOutput(ctx, cid, []string{"cat", opencodeSessionFile}); err == nil {
		sid = strings.TrimSpace(b)
	}
	if sid == "" {
		// Not started through the native entrypoint (or the file is missing):
		// let the caller fall back to the TUI session driver.
		return "", "", "", "", errors.New("opencode native session is not pinned")
	}
	return cid, svc.URL, sid, svc.Password, nil
}

// runOpenCodeScript runs the embedded script with the given argv tail (prompt
// or empty prompt + answer JSON) and parses the result.
func (m *Manager) runOpenCodeScript(ctx context.Context, idOrName string, prompt, answerJSON string) (*opencodeScriptResult, error) {
	cid, url, sid, password, err := m.opencodeTarget(ctx, idOrName)
	if err != nil {
		return nil, err
	}
	timeout := strconv.Itoa(int(m.timeout(ctx).Seconds()))
	argv := []string{"python3", "-c", opencodePromptScript, url, sid, password, prompt, timeout}
	if answerJSON != "" {
		argv = append(argv, answerJSON)
	}
	out, err := m.Docker.ExecOutput(ctx, cid, argv)
	if err != nil {
		return nil, fmt.Errorf("opencode api: %w", err)
	}
	var res opencodeScriptResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		return nil, fmt.Errorf("opencode api returned invalid JSON: %w", err)
	}
	return &res, nil
}

// promptOpenCodeResult drives one prompt and returns text or a pending question.
func (m *Manager) promptOpenCodeResult(ctx context.Context, idOrName, prompt string) (*Result, error) {
	res, err := m.runOpenCodeScript(ctx, idOrName, prompt, "")
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		if res.Submitted {
			return nil, fmt.Errorf("%w: %s", ErrAlreadySubmitted, res.Error)
		}
		return nil, errors.New(res.Error)
	}
	if res.Question != nil {
		return &Result{Question: &Question{
			Text:    res.Question.Text,
			Options: res.Question.Options,
			Resume:  res.Question.Resume,
		}}, nil
	}
	return &Result{Text: res.Text}, nil
}

// answerOpenCode feeds an answer back to a pending OpenCode question form and
// returns the resumed turn's text or the next question.
func (m *Manager) answerOpenCode(ctx context.Context, idOrName, resume, answer string) (*Result, error) {
	var r opencodeResume
	if err := json.Unmarshal([]byte(resume), &r); err != nil || r.FormID == "" {
		return nil, fmt.Errorf("%w: invalid opencode question resume token", ErrInvalidResume)
	}
	answerJSON, _ := json.Marshal(map[string]string{"formID": r.FormID, "key": r.Key, "answer": answer})
	res, err := m.runOpenCodeScript(ctx, idOrName, "", string(answerJSON))
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	if res.Question != nil {
		return &Result{Question: &Question{
			Text:    res.Question.Text,
			Options: res.Question.Options,
			Resume:  res.Question.Resume,
		}}, nil
	}
	return &Result{Text: res.Text}, nil
}
