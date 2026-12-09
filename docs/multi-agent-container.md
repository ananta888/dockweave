# Multiple harnesses in one container (members)

DockWeave normally runs **one agent identity per container**. An agent can
additionally declare **members**: further harness instances (Claude Code,
OpenCode, Codex, …) that run in the *same* container but keep their own
`/agent` and `/memory` directories.

Language: English · [Deutsch](multi-agent-container.de.md)

## What is shared and what is separate

```
container (one agent identity, one network)
├─ /agent                     primary harness install (agent.AgentRO)
├─ /memory                    primary harness home
├─ /workspace                 shared project mounts (all members)
├─ /members/claude/agent      member install (separate host dir)
├─ /members/claude/memory     member home (separate host dir)
├─ /members/codex/agent
└─ /members/codex/memory
```

- **Shared:** container, network/egress profile, PID namespace, `/workspace`,
  CPU/memory limits, DockWeave grants and monitoring.
- **Separate per member:** install dir, home/memory dir, harness session files
  (`.claude`, `.codex`, OpenCode state), git keys stored under that home.

All member directories live below
`/var/lib/dockweave/agents/<agent-id>/members/<name>/`, so they stay inside
the mount allowlist and survive container recreation.

## Create an agent with members

Write a members file:

```json
[
  {
    "name": "claude",
    "type": "claude",
    "command": ["sh", "-c", "npm install -g --prefix \"$HOME/.local\" @anthropic-ai/claude-code && exec \"$HOME/.local/bin/claude\" --dangerously-skip-permissions"]
  },
  {
    "name": "codex",
    "type": "codex",
    "command": ["sh", "-c", "npm install -g --prefix \"$HOME/.local\" @openai/codex && exec \"$HOME/.local/bin/codex\" --dangerously-bypass-approvals-and-sandbox"]
  }
]
```

Create the agent (the primary harness is the normal agent command):

```bash
dockweave agent create team-pod --type opencode --image node:22-bookworm \
  --exec 'npm install -g --prefix "$HOME/.local" @opencode/cli@2.2.6 && exec "$HOME/.local/bin/opencode" --auto' \
  --members-file members.json

dockweave grant create myproject team-pod --mode rw
dockweave agent start team-pod
```

At start DockWeave:

1. creates `/members/<name>/{agent,memory}` and chowns them to the agent's
   UID/GID,
2. writes `/var/lib/dockweave/agents/<id>/members/pod-init.sh`,
3. mounts it read-only at `/run/dockweave/pod-init.sh` and uses it as the
   container command,
4. binds each member's directories at `/members/<name>/...`.

The launcher exports `HOME=/members/<name>/memory`, `cd`s to the agent's
working directory (usually the first granted project) and execs the member
command. All members run as the agent's container user.

## Git credentials per member

Because every member has its own home, keys and tokens do not collide:

```bash
# inside the claude member
mkdir -p /members/claude/memory/.ssh
ssh-keygen -t ed25519 -N '' -f /members/claude/memory/.ssh/id_ed25519
git config --global core.sshCommand \
  'ssh -i /members/claude/memory/.ssh/id_ed25519 -o IdentitiesOnly=yes'
```

A central GitHub REST token stays in the broker (`github-api` provider);
members only hold a `dws_…` session token. See
[credential-broker.md](credential-broker.md#github-api-github-api).

## Limits and security

This is a **convenience grouping, not a hard security boundary**:

- Members share one UID and one PID namespace. A member can read another
  member's mounted files unless the operator adds per-member UIDs (not
  implemented) or relies on separate containers.
- `/workspace` is shared by design so the harnesses can work on the same
  project. Use `dockweave grant` modes and the conflict monitor as usual.
- For strict isolation between harnesses, keep one agent per container; the
  normal (member-free) mode is unchanged.
- The native prompt/session API (`/v1/chat/completions`, herdr prompts) keeps
  targeting the **primary** agent. Members are driven through the container
  terminal. herdr as a multi-pane supervisor is a possible follow-up; the
  current launcher is a plain POSIX shell supervisor.

## Relation to herdr

herdr remains the recommended runtime for a *single* agent with codex +
OpenCode preinstalled in the image. A herdr container can host several panes,
but DockWeave's member support does not yet drive herdr's pane API; do not mix
members with `--runtime herdr` until that adapter exists.
