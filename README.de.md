# DockWeave — Dynamische Workspaces für isolierte KI-Agenten

DockWeave führt KI-Coding-Agenten in isolierten Docker-Containern aus, weist
jedem ein persistentes Langzeitgedächtnis zu und stellt zur Laufzeit
beliebige freigegebene Projektverzeichnisse bereit — ohne Container-Neustart.

**Sprache:** Deutsch · [English](README.md)

> **Neu hier? Baue dein eigenes Agenten-System.** DockWeave ist in erster
> Linie ein Lernprojekt: Es zeigt, wie Agenten-Harnesses, Sandboxen,
> Identitäten, Workspace-Grants, ein secretless Credential-Broker, Egress,
> Audit, UI und MCP/Skills zusammenspielen. Der vollständige
> Schritt-für-Schritt-Leitfaden steht in
> **[docs/learning/build-your-own.de.md](docs/learning/build-your-own.de.md)**;
> die Konzepte dahinter in
> **[docs/learning/agent-harness.de.md](docs/learning/agent-harness.de.md)**.
> Interaktiv im Browser: **[ananta888.github.io/dockweave](https://ananta888.github.io/dockweave/)**.

## Kernkonzept

Jeder Agent erhält drei Bereiche:

| Container-Pfad | Zweck | Standard (Host) |
|---|---|---|
| `/agent` | Agenteninstallation (bevorzugt read-only) | `/var/lib/dockweave/agents/<id>/agent` |
| `/memory` | Persistentes Langzeitgedächtnis (rw) | `/var/lib/dockweave/agents/<id>/memory` |
| `/workspace` | Dynamische Projektfreigaben (`rslave`) | `/var/lib/dockweave/agents/<id>/workspace` |

Optional können mehrere Harnesses als **Members** in *einem* Container laufen;
jeder Member erhält eigene `/members/<name>/{agent,memory}`-Verzeichnisse,
`/workspace` bleibt geteilt. Siehe
[docs/multi-agent-container.de.md](docs/multi-agent-container.de.md).

Opt-in **lokales Prozess-Backend** ohne Docker-in-Docker:
[docs/local-backend.de.md](docs/local-backend.de.md), ADR 0004.

## Schnellstart

### Automatische Installation (empfohlen)

```bash
# Ein sudo-Prompt: bauen -> installieren -> konfigurieren -> starten ->
# prüfen. Danach ist alles sofort in genau dieser Shell nutzbar.
./scripts/install.sh

# Lokale Agenten-Images einmalig bauen (Python/Node/Harnesse; herdr optional).
# Images unter dockweave/... sind lokal und werden nicht aus einer Registry gezogen.
make agent-images

dockweave workspace register meinprojekt /srv/projekte/meinprojekt

# Ein Befehl statt vier: das aktuelle Verzeichnis wird als Workspace
# registriert, dem Agenten freigegeben, der Agent gestartet und das
# Terminal geöffnet. Ohne Namen wird der einzige vorhandene Agent genommen.
dockweave run codex-01

# Nur vorbereiten (registrieren, freigeben, starten), nicht anhängen:
#   dockweave run codex-01 --no-attach
# Anderer Modus / anderer Workspace-Name:
#   dockweave run codex-01 --mode ro --name meinprojekt
# Harness-Befehl im Container überschreiben (alles nach --):
#   dockweave run codex-01 -- opencode

# Agenten anlegen — Beispiele für alle unterstützten Profile. Agenten
# laufen non-root mit HOME=/memory: npm-Tools installieren nach
# "$HOME/.local" und überleben damit die Container-Neuanlage.
# Codex CLI (npm-Paket @openai/codex)
dockweave agent create codex-01 --type codex --image node:22-bookworm \
  --exec 'npm install -g --prefix "$HOME/.local" @openai/codex && exec "$HOME/.local/bin/codex" --dangerously-bypass-approvals-and-sandbox'

# Claude Code (npm-Paket @anthropic-ai/claude-code)
dockweave agent create claude-01 --type claude --image node:22-bookworm \
  --exec 'npm install -g --prefix "$HOME/.local" @anthropic-ai/claude-code && exec "$HOME/.local/bin/claude" --dangerously-skip-permissions'

# opencode (gepinnt: @opencode/cli 2.2.6)
dockweave agent create opencode-01 --type opencode --image node:22-bookworm \
  --exec 'rm -f "$HOME/.local/bin/opencode" "$HOME/.local/bin/opencode2" && npm install -g --prefix "$HOME/.local" @opencode/cli@2.2.6 && exec "$HOME/.local/bin/opencode" --auto'

# Hermes Agent (Nous Research): Der DockWeave-Einstieg installiert ihn beim
# ersten Start (offizieller Installer) und startet ihn mit --yolo; Skills in ~/.hermes/skills
dockweave agent create hermes-01 --type hermes --image node:22-bookworm \
  --exec 'exec "$HOME/.dockweave/hermes-native.sh"'

# Google Antigravity (agy) — Googles aktueller Coding-Agent
dockweave agent create gravity-01 --type antigravity --image node:22-bookworm \
  --exec 'curl -fsSL https://antigravity.google/cli/install.sh | bash && exec "$HOME/.local/bin/agy" --dangerously-skip-permissions'

# Gemini CLI — Legacy (Google: "Migrating from Gemini CLI")
dockweave agent create gemini-01 --type gemini --image node:22-bookworm \
  --exec 'npm install -g --prefix "$HOME/.local" @google/gemini-cli && exec "$HOME/.local/bin/gemini" --yolo'

# API-Keys o. Ä. über Env-File:  --env-file DATEI  (KEY=VALUE-Zeilen),
# z. B. ANTHROPIC_API_KEY=... für claude-01

dockweave grant create meinprojekt codex-01 --mode rw
dockweave agent start codex-01
dockweave tui

# Browser-UI (alle Agenten, Chat/Terminal, Konfiguration, Analyse)
make web && dockweave web
```

Die Web-UI ist eine Angular-App, die `dockweave web` auf Loopback mit einem
Zufallstoken ausliefert: Agentenliste links, volles Terminal/Chat,
Konfiguration pro Agent, Projektzugriff, Memory und Analyse-Dashboard. Siehe
[docs/web-ui.de.md](docs/web-ui.de.md).

### Alles in einem Container

Für Demos, CI oder ein Ein-Artefakt-Deployment betreibt
`deployments/allinone/` den kompletten Stack (verschachteltes Docker, Daemon,
Mount-Helfer, Broker, Web-UI, Paperclip, Python 3.13/Node 24, Harnesses) in
einem privilegierten Container:

```bash
cd deployments/allinone && cp dockweave.env.example dockweave.env
docker compose up -d --build
```

Siehe [deployments/allinone/README.de.md](deployments/allinone/README.de.md).

## Credential Vault & API-Broker (MVP)

DockWeave kann Provider-API-Keys vollständig aus Agentencontainern
heraushalten. Der eigenständige, unprivilegierte `dockweave-broker`
verschlüsselt sie lokal und injiziert sie nur für policy-geprüfte Requests;
der Agent erhält stattdessen ein kurzlebiges Session-Token.

```bash
export DOCKWEAVE_VAULT_PASSPHRASE='eine lange lokale Passphrase'
dockweave-broker --init
printf '%s' "$OPENROUTER_API_KEY" | dockweave secret put openrouter-main --provider openrouter
dockweave credential grant opencode-01 openrouter-main --models 'openrouter/auto'
dockweave broker session create opencode-01 openrouter-main --ttl 2h   # dws_…
```

> **Egress-Status:** `offline` und `broker-only` werden über Docker-Netze
> erzwungen (internes Netz, keine externe Route). Host-Gateway-Portfilterung
> per nftables und `restricted-development` sind noch offen. Siehe
> [docs/credential-broker.de.md](docs/credential-broker.de.md),
> [docs/egress-security.de.md](docs/egress-security.de.md) und
> `todo/archive/credential-vault.json`.

Die TUI ist mausfähig: die Menüleiste wechselt die Ansicht per Klick,
Agenten bleiben kompakt — Klick (oder `enter`) auf eine Zeile blendet die
Details ein. `t` öffnet das Agent-Terminal: innerhalb von tmux als Split
(Agent unten, DockWeave schrumpft auf die Menüleiste — `esc` stellt die
volle TUI wieder her), sonst Vollbild-Attach.

Das Skript erledigt (alles vollständig reversibel):

- baut und installiert `dockweave`/`dockweaved` nach `/usr/local/bin`
  (in jeder Shell im `PATH` — kein `command not found`)
- schreibt `/etc/dockweave/dockweaved.conf`: `ADMIN_UIDS` = deine UID
  (Schreibzugriff), `SOCKET_GROUP` = deine **primäre Gruppe**, damit die
  CLI sofort verbindet — **ohne Neuanmeldung**
- nimmt dich zusätzlich in die Gruppe `dockweave` auf (für später; nach
  Neuanmeldung kannst du `SOCKET_GROUP=dockweave` setzen, sinnvoll bei
  mehreren Admins)
- startet den Daemon (systemd-Unit falls vorhanden, sonst Hintergrund;
  Logs: `/var/log/dockweaved.log` bzw. `journalctl -u dockweaved`)
- prüft `dockweave status` als dein User

### Deinstallieren

```bash
./scripts/uninstall.sh          # Daemon stoppen, Binaries + Config entfernen, Daten bleiben
./scripts/uninstall.sh --purge  # ... und /var/lib/dockweave löschen (Agenten, Memories, Snapshots)
```

Beide Skripte geben diese Hinweise am Ende auch selbst aus.

### Manuelle Installation

<details>
<summary>Schritt für Schritt (was das Skript automatisiert)</summary>

```bash
# Bauen — benötigt die Go-Toolchain (>= 1.27.3) im PATH oder unter
# ~/.local/go/bin/go (das Makefile findet sie dort automatisch)
make build

# Optional: CLI dauerhaft in den PATH installieren (~/.local/bin)
make install

# Daemon-Konfiguration: eigenen User für Schreibzugriffe freigeben
# (Rolle admin). Ohne ADMIN_UIDS darf nur root schreiben; die Rolle
# monitor ist ausschließlich lesend (GET/HEAD), unbekannte UIDs gesperrt.
sudo groupadd -f dockweave
sudo usermod -aG dockweave "$(whoami)"   # danach neu anmelden
mkdir -p /etc/dockweave
echo "ADMIN_UIDS=0:$(id -u)" | sudo tee /etc/dockweave/dockweaved.conf

# Daemon starten (braucht root, CAP_SYS_ADMIN) — laufen lassen
sudo ./bin/dockweaved
```

Die Sockets sind `0660 root:SOCKET_GROUP` (Standard-Gruppe: `dockweave`).

</details>

### Problemlösung

- `go: not found` beim Bauen: Go ≥ 1.27.3 installieren oder nach
  `~/.local/go/bin` legen (`export PATH="$HOME/.local/go/bin:$PATH"`,
  dauerhaft in `~/.bashrc` / `~/.profile`) — das Makefile greift auf
  diesen Pfad zurück.
- `dockweave: command not found`: `./bin/dockweave` nutzen, `make install`
  ausführen oder systemweit mit `./scripts/install.sh` installieren.
- `permission denied` am Socket: die Shell stammt von vor dem Gruppen-
  wechsel — `newgrp dockweave` im aktuellen Terminal (oder neu anmelden).
  Mit dem Install-Skript kann das nicht auftreten (Socket-Gruppe = deine
  primäre Gruppe).


## Lokales Modell mit Decision-Modus (optional)

Komplette Anleitung vom Klonen bis zu Agenten-Teams und Benchmark, mit Referenz-Tech-Stack:
[docs/local-teams.de.md](docs/local-teams.de.md).

[`deployments/llama-decision`](deployments/llama-decision/README.de.md) richtet einen lokalen llama-server an der
Docker-Bridge ein. Er stammt aus dem Fork [llama.cpp-vision-decision](https://github.com/ananta888/llama.cpp-vision-decision)
und nutzt das Modell Inkling 2 Mini. Er bedient Chat und Agenten und zusätzlich einen Decision-Modus: Antworten auf
ein festes Schema mit einer Wahrscheinlichkeit pro Feld, auch für Bilder.
[`integrations/decision-mcp`](integrations/decision-mcp/README.de.md) stellt den Decision-Modus den Agenten als
MCP-Tools `decide` und `decide_image` bereit.

```bash
CUDA_HOME=/usr/local/cuda deployments/llama-decision/install.sh   # Build, Modell-Download, systemd-User-Dienst
integrations/decision-mcp/install.sh <agent> && dockweave agent restart <agent>
```

## Gemeinsamer Wissensspeicher (`/knowledge`)

Ein menschenlesbarer Memory-Bereich für **alle** Agentensysteme (codex,
opencode, …) und für dich: in jedem Agenten als `/knowledge` rw
eingehängt. Klartext-Markdown mit dokumentierter Konvention (siehe
`README.md` im Speicher): eine Datei pro Thema, anhängen statt
überschreiben, Datum+Quelle pro Eintrag. Der aktuelle Pfad steht in
`dockweave agent paths`.

Konfiguration (wirkt beim nächsten Agenten-Start):

```bash
# /etc/dockweave/dockweaved.conf
KNOWLEDGE_DIR=/home/krusty/mein-wissen     # Standard: /var/lib/dockweave/knowledge
# oder per Umgebung: DOCKWEAVE_KNOWLEDGE_DIR=...
```

Verdrahtung: `KNOWLEDGE_DIR` (Config) → Daemon → Read-Write-Bind-Mount
nach `/knowledge` in jeden Agenten-Container.

Pro-Agent-Wissen: jeder Agent hat zusätzlich `/notes` — seinen eigenen
menschenlesbaren Ordner (Standard `<root>/agents/<id>/notes`, frei pro
Agent konfigurierbar: `agent setnotes NAME PATH`), neben dem
gemeinsamen `/knowledge`. Gleiche Konvention wie im gemeinsamen Store.

**Ist ein Agent-Skill nötig?** Nicht zwingend — die `README.md` im
Speicher ist die Konvention, lesbar für Menschen und Agenten. Für
verlässliche *Nutzung* (Agenten schlagen von selbst nach) ergänze
folgenden Abschnitt in die `AGENTS.md` deines Projekts (oder den
gemeinsamen `/agent`-Ordner via `[set folder]`):

```markdown
## Wissen (/knowledge)
Gemeinsamer Speicher aller Agenten. Vor Annahmen in `/knowledge`
nachschlagen (Konvention: /knowledge/README.md). Dauerhafte Fakten,
Entscheidungen und Glossareinträge dort ablegen — mit Datum + Quelle
anhängen, fremde Einträge nie überschreiben.
```

## Backup & Migration (`dockweave config`)

Die gesamte Betreiber-Konfiguration — Agenten-Identitäten, Workspaces,
Grants, Memory-Bindungen und Ordner-Zuordnungen — wird als ein
JSON-Bundle exportiert und auf einem anderen Rechner importiert.
Interne Logs, Laufzeit-Mount-Zustand, Container-Zustand und Snapshots
sind **nicht** im Bundle (Memory-Daten reisen mit den Store-Pfaden oder
per `memory snapshot`).

```bash
dockweave config export -o setup.json     # komplettes Setup als JSON
dockweave config import setup.json        # nachstellen (idempotent)
```

Der Import ist idempotent: vorhandene Entitäten werden übersprungen,
fehlende angelegt (Ergebnis je Entität). Das Bundle dokumentiert die
Daemon-Einstellungen (KNOWLEDGE_DIR, …) als Hinweis für die
`/etc/dockweave/dockweaved.conf` des Zielrechners.
## Voraussetzungen

- Linux (Kernel ≥ 5.12), Docker Engine ≥ 24.0, Go ≥ 1.27.3
- Root / `CAP_SYS_ADMIN` für den Daemon

Windows, macOS und Docker Desktop werden **nicht unterstützt**.

## Sicherheit

- Mount-Operationen ausschließlich im Daemon
- Read-only-Erzwingung via Staging-Sequenz (validiert)
- Pfad-Allowlisting + `openat2` TOCTOU-Schutz
- Audit-Log mit Hash-Kette
- Details: [SECURITY.md](SECURITY.md)

## Ordnerzuordnung

`dockweave agent paths NAME` zeigt die Ordnerzuordnung eines Agenten:
welches Host-Verzeichnis hinter `/agent` (AGENTS.md, Skills), `/memory`
(Langzeitgedächtnis) und `/workspace` (Projekt-Mounts) liegt — die
TUI-Detailcard (Klick/`enter` auf einen Agenten) zeigt dasselbe.

Alle Ordner sind im TUI-Tab **Setup** zuweis- und registrierbar
(oder per CLI): `dockweave agent setdir NAME PATH` legt einen eigenen
Settings-Ordner als `/agent` fest (leerer Pfad setzt zurück),
`dockweave agent setnotes NAME PATH` setzt den pro-agent Wissensordner
hinter `/notes`, `dockweave memory register PATH` registriert einen
eigenen Langzeitgedächtnis-Ordner (`memory attach` bindet ihn), Projekte
werden per Grant zugeordnet — in Setup ein Klick pro Zeile.

## Lizenz

BSD-3-Clause. Siehe [LICENSE](LICENSE).
