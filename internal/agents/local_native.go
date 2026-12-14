package agents

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ananta888/dockweave/internal/localruntime"
	"github.com/ananta888/dockweave/internal/model"
)

// ErrLocalNativeUnsupported means the harness type has no local native
// session adapter yet.
var ErrLocalNativeUnsupported = errors.New("local native session not supported for this agent type")

// PromptLocal drives a local agent through its retained PTY and reads the
// answer from the harness's own session transcript. Supported: claude, codex.
func (s *Service) PromptLocal(ctx context.Context, idOrName, prompt string) (string, error) {
	a, err := s.Store.GetAgent(ctx, idOrName)
	if err != nil {
		return "", err
	}
	if a.Backend != model.BackendLocal {
		return "", ErrLocalNativeUnsupported
	}
	layout := localruntime.NewLayout(s.LocalRoot, a.ID)
	if a.Type == "opencode" {
		return promptLocalOpenCode(ctx, layout.Memory, prompt)
	}
	s.localMu.Lock()
	inter := s.localSessions[a.ID]
	s.localMu.Unlock()
	if inter == nil {
		return "", localruntime.ErrNoInteractiveSession
	}
	switch a.Type {
	case "claude":
		return promptLocalClaude(ctx, inter, layout.Memory, prompt, 3*time.Minute)
	case "codex":
		return promptLocalCodex(ctx, inter, layout.Memory, prompt, 3*time.Minute)
	default:
		return "", ErrLocalNativeUnsupported
	}
}

func promptLocalClaude(ctx context.Context, inter *localruntime.Interactive, home, prompt string, timeout time.Duration) (string, error) {
	root := filepath.Join(home, ".claude", "projects")
	path, before := newestFileLines(root, ".jsonl")
	if _, err := inter.Write([]byte(prompt + "\n")); err != nil {
		return "", err
	}
	if path == "" {
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if p, _ := newestFileLines(root, ".jsonl"); p != "" {
				// The transcript was created by this turn: read it from the top.
				path, before = p, 0
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		if path == "" {
			return "", errors.New("claude transcript did not appear")
		}
	}
	deadline := time.Now().Add(timeout)
	lastChange := time.Now()
	lastOut := ""
	for time.Now().Before(deadline) {
		out := readFromLine(path, before)
		if out != lastOut {
			lastOut = out
			lastChange = time.Now()
		}
		if text := claudeText(out); text != "" && time.Since(lastChange) >= 1200*time.Millisecond {
			return text, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return "", errors.New("local claude turn did not complete in time")
}

func promptLocalCodex(ctx context.Context, inter *localruntime.Interactive, home, prompt string, timeout time.Duration) (string, error) {
	root := filepath.Join(home, ".codex", "sessions")
	path, before := newestFileLines(root, ".jsonl")
	if _, err := inter.Write([]byte(prompt + "\n")); err != nil {
		return "", err
	}
	if path == "" {
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if p, _ := newestFileLines(root, ".jsonl"); p != "" {
				path, before = p, 0
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		if path == "" {
			return "", errors.New("codex rollout not found")
		}
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		out := readFromLine(path, before)
		if msg, errMsg, ok := codexTaskComplete(out); ok {
			if errMsg != "" {
				return "", fmt.Errorf("%s", errMsg)
			}
			return msg, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return "", errors.New("local codex turn did not complete in time")
}

// newestFileLines returns the newest file with suffix under root and its line
// count.
func newestFileLines(root, suffix string) (string, int) {
	var newest string
	var newestMod time.Time
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || !strings.HasSuffix(path, suffix) {
			return nil
		}
		if info.ModTime().After(newestMod) {
			newest, newestMod = path, info.ModTime()
		}
		return nil
	})
	if newest == "" {
		return "", 0
	}
	b, err := os.ReadFile(newest)
	if err != nil {
		return newest, 0
	}
	return newest, strings.Count(string(b), "\n")
}

func readFromLine(path string, skip int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(b), "\n")
	if skip < 0 {
		skip = 0
	}
	if skip >= len(lines) {
		return ""
	}
	return strings.Join(lines[skip:], "\n")
}

func claudeText(out string) string {
	var parts []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, `"assistant"`) {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Type != "assistant" || ev.Message.Role != "assistant" {
			continue
		}
		for _, c := range ev.Message.Content {
			if c.Type == "text" && c.Text != "" {
				parts = append(parts, c.Text)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

func codexTaskComplete(out string) (string, string, bool) {
	msg, errMsg, found := "", "", false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Payload struct {
				Type             string `json:"type"`
				LastAgentMessage string `json:"last_agent_message"`
				Error            *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"payload"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.Type == "event_msg" && ev.Payload.Type == "task_complete" {
			msg, errMsg, found = ev.Payload.LastAgentMessage, "", true
			if ev.Payload.Error != nil {
				errMsg = ev.Payload.Error.Message
			}
		}
	}
	return msg, errMsg, found
}

// promptLocalOpenCode talks to the OpenCode HTTP API through the unix socket
// forwarder that runs inside the agent's network namespace.
func promptLocalOpenCode(ctx context.Context, home, prompt string) (string, error) {
	svcRaw, err := os.ReadFile(filepath.Join(home, ".local", "state", "opencode", "service.json"))
	if err != nil {
		return "", fmt.Errorf("read opencode service: %w", err)
	}
	var svc struct {
		URL      string `json:"url"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(svcRaw, &svc); err != nil || svc.Password == "" {
		return "", errors.New("opencode service has no native API password")
	}
	sid := ""
	if b, err := os.ReadFile(filepath.Join(home, ".dockweave", "opencode-session")); err == nil {
		sid = strings.TrimSpace(string(b))
	}
	sock := filepath.Join(home, ".dockweave", "opencode.sock")
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}
	client := &http.Client{Transport: transport}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:"+svc.Password))

	do := func(method, path string, body any) (map[string]any, error) {
		var r io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				return nil, err
			}
			r = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, r)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", auth)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if resp.StatusCode >= 300 {
			return nil, fmt.Errorf("opencode API %s: %s", resp.Status, strings.TrimSpace(string(raw)))
		}
		if len(raw) == 0 {
			return map[string]any{}, nil
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("opencode API JSON: %w", err)
		}
		return out, nil
	}

	if sid == "" {
		list, err := do(http.MethodGet, "/api/session", nil)
		if err != nil {
			return "", err
		}
		data, _ := list["data"].([]any)
		if len(data) == 0 {
			return "", errors.New("opencode: no session")
		}
		if m, ok := data[0].(map[string]any); ok {
			sid, _ = m["id"].(string)
		}
		if sid == "" {
			return "", errors.New("opencode: session id missing")
		}
	}
	res, err := do(http.MethodPost, "/api/session/"+sid+"/prompt", map[string]any{"text": prompt})
	if err != nil {
		return "", err
	}
	started := jsonNumber(res, "data", "time", "created")
	// Respect the caller's timeout (X-DockWeave-Timeout / Paperclip runs need
	// more than three minutes for long analysis answers); default to 30 min.
	deadline := time.Now().Add(30 * time.Minute)
	if d, ok := ctx.Deadline(); ok {
		deadline = d
	}
	for time.Now().Before(deadline) {
		st, err := do(http.MethodGet, "/api/session/"+sid, nil)
		if err == nil {
			idle := jsonNumber(st, "data", "time", "idle")
			if idle > 0 && idle >= started {
				break
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	msgs, err := do(http.MethodGet, "/api/session/"+sid+"/message", nil)
	if err != nil {
		return "", err
	}
	data, _ := msgs["data"].([]any)
	type msg struct {
		Type string `json:"type"`
		Time struct {
			Created float64 `json:"created"`
		} `json:"time"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	var parts []string
	for _, raw := range data {
		b, _ := json.Marshal(raw)
		var m msg
		if json.Unmarshal(b, &m) != nil || m.Type != "assistant" || m.Time.Created < started {
			continue
		}
		for _, c := range m.Content {
			if c.Type == "text" && c.Text != "" {
				parts = append(parts, c.Text)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n")), nil
}

func jsonNumber(m map[string]any, path ...string) float64 {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return 0
		}
		cur = mm[p]
	}
	v, _ := cur.(float64)
	return v
}
