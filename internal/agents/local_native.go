package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	s.localMu.Lock()
	inter := s.localSessions[a.ID]
	s.localMu.Unlock()
	if inter == nil {
		return "", localruntime.ErrNoInteractiveSession
	}
	layout := localruntime.NewLayout(s.LocalRoot, a.ID)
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
