// Package nativeagent talks to agent harnesses through their own structured
// interfaces (opencode server, codex app-server, …) instead of scraping the
// rendered TUI. The existing agentsession package remains the fallback.
package nativeagent

import (
	"context"
	"errors"
	"time"

	"github.com/ananta888/dockweave/internal/dockerclient"
	"github.com/ananta888/dockweave/internal/model"
)

// ErrUnsupported means the harness type has no native backend.
var ErrUnsupported = errors.New("native backend not supported for this agent type")

// ErrAlreadySubmitted means the prompt reached the agent but reading the
// structured response failed. Callers must not fall back to the TUI driver,
// otherwise the prompt would be submitted twice.
var ErrAlreadySubmitted = errors.New("prompt already submitted to the agent")

// Manager routes prompts to native harness backends.
type Manager struct {
	Docker        *dockerclient.Client
	FindContainer func(ctx context.Context, idOrName string) (string, error)
	Timeout       time.Duration
	// TypePrompt submits a prompt into the live TUI (used by the Claude
	// transcript adapter).
	TypePrompt func(ctx context.Context, idOrName, prompt string) error
	// PressEnter retries the submit if a TUI dropped the first Enter.
	PressEnter func(ctx context.Context, idOrName string) error
}

// New creates a Manager. Timeout defaults to 3 minutes.
func New(docker *dockerclient.Client, find func(ctx context.Context, idOrName string) (string, error)) *Manager {
	return &Manager{Docker: docker, FindContainer: find, Timeout: 3 * time.Minute}
}

// timeout is how long a prompt may take: the caller's deadline when it set one
// (e.g. a slow local model with a longer per-role timeout), else m.Timeout.
func (m *Manager) timeout(ctx context.Context) time.Duration {
	if d, ok := ctx.Deadline(); ok {
		if rem := time.Until(d); rem > 0 {
			return rem
		}
	}
	return m.Timeout
}

// Prompt sends a prompt through the harness's native API. It returns
// ErrUnsupported for harness types without an adapter; callers should fall
// back to the TUI session driver in that case. Continuity defaults to
// "harness" (the harness's own session).
func (m *Manager) Prompt(ctx context.Context, agentType, runtime, idOrName, prompt string) (string, error) {
	return m.PromptContinuity(ctx, agentType, runtime, idOrName, prompt, "", "")
}

// PromptContinuity is Prompt with an explicit chat continuity mode and,
// for "named" mode, the session name. Sessionful harnesses (opencode, codex,
// claude) always resume their own pinned session/thread and ignore cont.
func (m *Manager) PromptContinuity(ctx context.Context, agentType, runtime, idOrName, prompt string, cont model.Continuity, sessionName string) (string, error) {
	// herdr owns the terminal; codex answers through herdr's agent API. OpenCode
	// under herdr runs against the pinned session of its service (see the herdr
	// entrypoint), so the same HTTP path drives it and the pane shows the turn.
	if runtime == "herdr" && agentType != "opencode" {
		return m.promptHerdr(ctx, idOrName, prompt)
	}
	switch agentType {
	case "opencode":
		return m.promptOpenCode(ctx, idOrName, prompt)
	case "codex":
		return m.promptCodex(ctx, idOrName, prompt)
	case "claude":
		return m.promptClaude(ctx, idOrName, prompt)
	case "hermes":
		return m.promptHermes(ctx, idOrName, prompt, cont, sessionName)
	default:
		return "", ErrUnsupported
	}
}
