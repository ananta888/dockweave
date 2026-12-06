package nativeagent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ananta888/dockweave/internal/model"
)

// hermesBin is the stable launcher the Hermes installer puts on the agent's
// PATH; it execs the real entrypoint under ~/.hermes/hermes-agent.
const hermesBin = "/memory/.local/bin/hermes"

// promptHermes runs one turn through `hermes -z` (the CLI's non-interactive
// one-shot mode) and returns the answer from stdout. `--yolo` lets it take
// tool actions (such as the decision MCP) without waiting for an approval
// prompt that has no TTY to show.
//
// cont selects how the session is resumed: "daemon"/"passthrough" (and "")
// run stateless, "harness" resumes the latest session (-c), and "named"
// resumes the session named sessionName (created on first use).
func (m *Manager) promptHermes(ctx context.Context, idOrName, prompt string, cont model.Continuity, sessionName string) (string, error) {
	cid, err := m.FindContainer(ctx, idOrName)
	if err != nil || cid == "" {
		return "", errors.New("agent is not running")
	}

	ctx, cancel := context.WithTimeout(ctx, m.timeout(ctx))
	defer cancel()

	run := func(resume string) (string, error) {
		// resume is "" (stateless), "latest" (-c) or a session name (-c <name>).
		script := `export PATH="$HOME/.local/bin:$PATH"; exec "$1" -z "$2" --yolo`
		if resume != "" {
			script += ` -c`
			if resume != "latest" {
				script += ` "$3"`
			}
		}
		out, err := m.Docker.ExecOutput(ctx, cid, []string{
			"sh", "-c", script, "hermes-z", hermesBin, prompt, resume,
		})
		return strings.TrimSpace(out), err
	}

	out, err := run(resumeArg(cont, sessionName))
	if err != nil && cont == model.ContinuityNamed && strings.Contains(out, "No session found") {
		// First use: create the named session (the chat subcommand supports
		// --create-if-missing, the -z one-shot does not), then retry once.
		_, _ = m.Docker.ExecOutput(ctx, cid, []string{
			"sh", "-c",
			`export PATH="$HOME/.local/bin:$PATH"; "$1" chat -c "$2" --create-if-missing --yolo </dev/null`,
			"hermes-create", hermesBin, sessionName,
		})
		out, err = run(sessionName)
	}
	if err != nil {
		return "", fmt.Errorf("%w: hermes turn failed: %v", ErrAlreadySubmitted, err)
	}
	if out == "" {
		return "", fmt.Errorf("%w: hermes produced no output", ErrAlreadySubmitted)
	}
	return out, nil
}

// resumeArg maps a continuity mode to the -c resume value passed to hermes.
func resumeArg(cont model.Continuity, sessionName string) string {
	switch cont {
	case model.ContinuityNamed:
		return sessionName
	case model.ContinuityHarness, "":
		return "latest"
	default: // daemon, passthrough: stateless
		return ""
	}
}
