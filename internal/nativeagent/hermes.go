package nativeagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// hermesBin is the stable launcher the Hermes installer puts on the agent's
// PATH; it execs the real entrypoint under ~/.hermes/hermes-agent.
const hermesBin = "/memory/.local/bin/hermes"

// promptHermes runs one turn through `hermes -z` (the CLI's non-interactive
// one-shot mode) and returns the answer from stdout. Each call is its own
// session; `--yolo` lets it take tool actions (such as the decision MCP)
// without waiting for an approval prompt that has no TTY to show. The
// approval/decision prompts this path is used for are self-contained, so no
// cross-turn session is needed here.
func (m *Manager) promptHermes(ctx context.Context, idOrName, prompt string) (string, error) {
	cid, err := m.FindContainer(ctx, idOrName)
	if err != nil || cid == "" {
		return "", errors.New("agent is not running")
	}

	ctx, cancel := context.WithTimeout(ctx, m.timeout(ctx))
	defer cancel()

	out, err := m.Docker.ExecOutput(ctx, cid, []string{
		"sh", "-c",
		`export PATH="$HOME/.local/bin:$PATH"; exec "$1" -z "$2" --yolo`,
		"hermes-z", hermesBin, prompt,
	})
	if err != nil {
		return "", fmt.Errorf("%w: hermes turn failed: %v", ErrAlreadySubmitted, err)
	}
	if text := strings.TrimSpace(out); text != "" {
		return text, nil
	}
	return "", fmt.Errorf("%w: hermes produced no output", ErrAlreadySubmitted)
}
