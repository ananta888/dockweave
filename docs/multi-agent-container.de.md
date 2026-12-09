# Mehrere Harnesses in einem Container (Members)

DockWeave führt normalerweise **eine Agenten-Identität pro Container** aus.
Ein Agent kann zusätzlich **Members** deklarieren: weitere Harness-Instanzen
(Claude Code, OpenCode, Codex, …), die im *selben* Container laufen, aber
eigene `/agent`- und `/memory`-Verzeichnisse behalten.

Sprache: Deutsch · [English](multi-agent-container.md)

## Was geteilt und was getrennt ist

```
Container (eine Agenten-Identität, ein Netz)
├─ /agent                     Installation des primären Harness
├─ /memory                    Home des primären Harness
├─ /workspace                 geteilte Projekt-Mounts (alle Members)
├─ /members/claude/agent      Installation des Members (eigenes Host-Verzeichnis)
├─ /members/claude/memory     Home des Members (eigenes Host-Verzeichnis)
├─ /members/codex/agent
└─ /members/codex/memory
```

- **Geteilt:** Container, Netz/Egress-Profil, PID-Namespace, `/workspace`,
  CPU-/Memory-Limits, DockWeave-Grants und Monitoring.
- **Pro Member getrennt:** Installationsverzeichnis, Home/Memory, Harness-
  Sessions (`.claude`, `.codex`, OpenCode-State), Git-Keys unter dem Home.

Alle Member-Verzeichnisse liegen unter
`/var/lib/dockweave/agents/<agent-id>/members/<name>/`, also innerhalb der
Mount-Allowlist, und überleben das Neuerzeugen des Containers.

## Agent mit Members anlegen

Members-Datei schreiben:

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

Agent anlegen (der primäre Harness ist der normale Agent-Command):

```bash
dockweave agent create team-pod --type opencode --image node:22-bookworm \
  --exec 'npm install -g --prefix "$HOME/.local" @opencode/cli@2.2.6 && exec "$HOME/.local/bin/opencode" --auto' \
  --members-file members.json

dockweave grant create myproject team-pod --mode rw
dockweave agent start team-pod
```

Beim Start:

1. legt DockWeave `/members/<name>/{agent,memory}` an und übergibt sie an
   UID/GID des Agenten,
2. schreibt `/var/lib/dockweave/agents/<id>/members/pod-init.sh`,
3. mountet das Skript read-only nach `/run/dockweave/pod-init.sh` und nutzt es
   als Container-Command,
4. bindet die Member-Verzeichnisse nach `/members/<name>/...`.

Der Launcher setzt `HOME=/members/<name>/memory`, wechselt in das
Arbeitsverzeichnis des Agenten (meist das erste freigegebene Projekt) und
startet den Member-Command. Alle Members laufen als Container-User des
Agenten.

## Git-Credentials pro Member

Weil jeder Member sein eigenes Home hat, kollidieren Keys und Tokens nicht:

```bash
# im claude-Member
mkdir -p /members/claude/memory/.ssh
ssh-keygen -t ed25519 -N '' -f /members/claude/memory/.ssh/id_ed25519
git config --global core.sshCommand \
  'ssh -i /members/claude/memory/.ssh/id_ed25519 -o IdentitiesOnly=yes'
```

Ein zentraler GitHub-REST-Token bleibt im Broker (`github-api`-Provider);
Members halten nur ein `dws_…`-Session-Token. Siehe
[credential-broker.de.md](credential-broker.de.md#github-api-github-api).

## Grenzen und Sicherheit

Das ist eine **Komfort-Gruppierung, keine harte Sicherheitsgrenze**:

- Members teilen sich eine UID und einen PID-Namespace. Ein Member kann die
  gemounteten Dateien eines anderen lesen, solange der Operator keine
  getrennten UIDs einführt (nicht implementiert) oder getrennte Container
  nutzt.
- `/workspace` ist absichtlich geteilt, damit die Harnesses am selben Projekt
  arbeiten. Grants und der Konflikt-Monitor gelten unverändert.
- Für strikte Trennung zwischen Harnesses weiterhin ein Agent pro Container;
  der normale Modus ohne Members bleibt unverändert.
- Die native Prompt-/Session-API (`/v1/chat/completions`, herdr-Prompts) zielt
  weiter auf den **primären** Agenten. Members werden über das Container-
  Terminal bedient. herdr als Multi-Pane-Supervisor ist ein möglicher
  Folgeschritt; der aktuelle Launcher ist ein einfacher POSIX-Shell-Supervisor.

## Verhältnis zu herdr

herdr bleibt die empfohlene Runtime für *einen* Agenten mit codex + OpenCode
im Image. Ein herdr-Container kann mehrere Panes hosten, aber die
Member-Unterstützung steuert die herdr-Pane-API noch nicht an; Members und
`--runtime herdr` sollten bis zu diesem Adapter nicht gemischt werden.
