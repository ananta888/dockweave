# AGENTS.md — DockWeave Projektanweisungen

Dieses Dokument richtet sich an KI-Coding-Agenten und menschliche Entwickler,
die an DockWeave mitarbeiten. Es beschreibt Struktur, Konventionen, Build- und
Testverfahren sowie verbindliche Sicherheitsregeln.

## Projektüberblick

DockWeave führt KI-Coding-Agenten in isolierten Docker-Containern aus.
Jeder Agent erhält drei getrennte Bereiche:

| Container-Pfad | Zweck | Host-Pfad (Default) |
|---|---|---|
| `/agent` | Agenteninstallation (bevorzugt read-only) | `/var/lib/dockweave/agents/<id>/agent` |
| `/memory` | Persistentes Langzeitgedächtnis (rw) | `/var/lib/dockweave/memories/<mem-id>` |
| `/workspace` | Dynamische Projektfreigaben (`rslave`) | `/var/lib/dockweave/agents/<id>/workspace` |

Verwaltung durch den Daemon `dockweaved` (unprivilegierter User
`dockweave`, Unix-Socket `/run/dockweave/dockweaved.sock`), CLI `dockweave`,
TUI und Angular-Web-UI (über das Gateway `dockweave web`). Die
Mount-Syscalls führt ausschließlich der kleine privilegierte Helfer
`dockweave-mountd` aus (root, nur `CAP_SYS_ADMIN`, FD-basiertes Protokoll
über `/run/dockweave/mountd.sock`; siehe `docs/mount-helper.md`).

## Verbindliche Sicherheitsregeln

1. **Mount-Rechte nur im Daemon-Pfad.** CLI/TUI/Web/API führen niemals
   selbst `mount(2)` aus; sie sprechen ausschließlich mit `dockweaved`.
   Der Daemon entscheidet und prüft (Allowlist, Pfade, Policy); den
   Syscall setzt nur `dockweave-mountd` auf übergebenen FDs unterhalb von
   `/var/lib/dockweave` um. Der Helfer trifft keine fachlichen
   Entscheidungen und bekommt keine weiteren Operationen.
2. **RO-Staging-Regel (Phase-1-validiert):** Read-only-Binds werden niemals
   direkt mit `-o ro` in den Shared-Baum gemountet. Korrekte Sequenz:
   privat binden → `remount,bind,ro` → `mount --move` in den Shared-Baum.
   Grund: Remount-Flags propagieren nicht in Slave-Namespaces.
3. **Kein `umount -l` / `MNT_DETACH` als Standard.** Bei `EBUSY` wird ein
   strukturierter Fehler zurückgegeben; detachen ist nur mit explizitem
   Force-Flag erlaubt und wird auditiert.
4. **Pfadprüfung:** Alle Host-Pfade werden kanonisiert
   (`filepath.EvalSymlinks`), gegen die Allowlist registrierter
   Wurzelverzeichnisse geprüft und bei sicherheitskritischen Zugriffen mit
   `openat2(RESOLVE_BENEATH|RESOLVE_NO_MAGICLINKS)` geöffnet (TOCTOU-Schutz).
5. **Agenten erhalten niemals** `/var/run/docker.sock`, keine privilegierten
   Container, keine `CAP_SYS_ADMIN`.
6. **Keine SQLite-Datei wird von mehreren Agenten gleichzeitig beschrieben.**
   Memory-Verzeichnisse haben eigene Identitäten und genau einen
   Schreibinhaber; Attach/Detach an Ersatzagenten nur im gestoppten Zustand.
7. Der Daemon entfernt bei Recovery niemals Mounts: unbekannte Mounts unter
   dem Workspace-Tree werden nur als „orphaned" gemeldet, nie entfernt.
   Entfernt wird ausschließlich beim Agent-Prune und nur innerhalb des
   DockWeave-eigenen Workspace-Trees (Pfad-Präfix-Grenze). Es existiert keine
   Label-/Registry-Prüfung für Mounts (die Docker-Labels gelten nur für
   Container/Netzwerke).
8. **Socket-Zugriff ist zweistufig:** SO_PEERCRED identifiziert den Peer,
   die UID→Rollen-Policy (`ADMIN_UIDS`/`MONITOR_UIDS`) autorisiert;
   unbekannte UIDs sind gesperrt, die Monitor-Rolle ist nur lesend.
9. **Keine Zugangsdaten im Repo.** Das Repository ist öffentlich. Tokens,
   Secrets, Passwörter und installationsspezifische IDs gehören in lokale
   Dateien (`~/.config/dockweave/*.env`, Rechte 0600), nie in Code, Tests,
   `HANDOFF.md` oder Doku — auch nicht als Fallback-Default in Tests.

## Build & Test

Voraussetzungen: Go ≥ 1.27.3, Docker Engine, Linux (Kernel ≥ 5.12 empfohlen).

```bash
go build ./...                      # Build
go test ./...                       # Unit-Tests (unprivilegiert)
go test -race ./...                 # Race Detector
go vet ./... && staticcheck ./...   # Statische Analyse
make install-tools && make lint     # wie CI: gepinntes staticcheck, Befunde lassen lint scheitern
```

`make lint` scheitert, wenn staticcheck Befunde meldet **oder** nicht
installiert ist (lokal wie in CI; `make install-tools` installiert die
gepinnte Version). Befunde werden behoben, nicht pauschal unterdrückt;
eine einzelne Ausnahme braucht ein `//lint:ignore <Check> <Begründung>`.

Privilegierte Integrationstests (echte `mount(2)`-Aufrufe) laufen in einer
wegwerfbaren, privilegierten Umgebung (Container/CI):

```bash
make test-integration    # startet einen privilegierten Wegwerf-Container
```

Nie auf einem geteilten oder Produktiv-Host ausführen: Die Tests mutieren
die Mount-Tabelle des jeweiligen Mount-Namespace (rshared-Trees, echte
Bind-Mounts, `mount --move`) und können bei Abbruch verwaiste Mounts
hinterlassen. Auf einem dezidierten Entwicklungsrechner/VM sind sie
unkritisch und auch ohne Container lauffähig, sofern root mit
`CAP_SYS_ADMIN` verfügbar ist. Tests, die `CAP_SYS_ADMIN` benötigen, prüfen
`os.Geteuid()==0` **und** die effektive Capability (`CapEff` in
`/proc/self/status`); sonst skippen sie mit `t.Skip` (überspringen sich,
statt zu scheitern).

## Struktur

Programme (`cmd/`):

- `dockweave` — CLI (cobra), inkl. `dockweave web` (Web-Gateway)
- `dockweaved` — Daemon (unprivilegiert)
- `dockweave-mountd` — privilegierter Mount-Helfer (nur `CAP_SYS_ADMIN`)
- `dockweave-local-init` — Init/Confinement für lokale Agenten (Namespaces, Landlock, seccomp, Cap-Drop)
- `dockweave-broker` — unprivilegierter Credential-Broker
- `dockweave-ssh` — SSH-Wrapper für kurzlebige Broker-Zertifikate
- `dockweave-aimonitor` — optionaler KI-Monitor-Agent
- `dockweave-tui` — TUI-Einstieg

Kern (`internal/`):

- `model` — zentrale Datenmodelle (Agent, Workspace, Grant, Mount, Event)
- `persistence` — SQLite (modernc.org/sqlite, pure Go, WAL), Migrationen
- `mounts` — Mount-Manager (sicherheitskritisch; Änderungen nur mit
  erweiterten Tests + Review)
- `mounthelper` — FD-Protokoll zwischen Daemon und `dockweave-mountd`
  (sicherheitskritisch, wie `mounts`)
- `dockerclient` — Docker Engine API Wrapper (Labels s. unten)
- `agents`, `workspaces` — Fachlogik Lebenszyklus und Grants
- `execution` — Backend-Schnittstelle für Agenten (Docker-Adapter, lokales Backend)
- `localruntime` — lokales Execution-Backend: Fähigkeitserkennung, UID-Allokation, Namespaces/Confinement (ADR 0004)
- `agentsession`, `nativeagent` — laufende interaktive Sitzungen bzw.
  strukturierte Harness-Protokolle der Agenten
- `agentconfig`, `skillcatalog`, `mcp` — MCP-/Skill-Konfiguration pro
  Agent, Skill-Katalog, minimaler MCP-Server
- `memory`, `knowledge` — Snapshots/Restore des Gedächtnisses, geteilter
  Wissensspeicher
- `supervisor` — Recovery/Soll-Ist-Abgleich (entfernt nie Mounts, Regel 7)
- `monitor` — Provider: `docker`, `procfs`, `tetragon` (optional über
  `DOCKWEAVE_TETRAGON_EVENTS`); `aimonitor` — optionaler KI-Monitor
- `credentialvault`, `credentialbroker`, `brokerclient`, `egress`,
  `sshbroker` — verschlüsselter Vault, Credential-Broker, Egress-Durchsetzung,
  SSH-Zertifikate
- `gateexec`, `gatesync`, `pipeline` — Gate-Ausführung in gehärteten
  Containern, Gate-Sync aus dem 2D-Graphen, Pipeline-Admission (ADR 0002)
- `ticketing`, `dispatch` — anbieterneutraler Ticket-Port mit Adaptern
  `native`/`paperclip` und Dispatcher (ADR 0003)
- `productivity` — deterministischer Produktivitäts-Collector
- `oidc`, `webui` — OIDC-Login und Web-Gateway für die Angular-UI
- `api` — versionierte REST-API (v1) über Unix-Socket/TCP
- `config`, `configio` — Daemon-Konfiguration, Export/Import

Weitere:

- `pkg/sdk` — öffentlicher Go-Client
- `ui/tui` — Bubble Tea TUI; `ui/web` — Angular-UI (Playwright-E2E: gemockt
  über `npm run e2e:pipeline`, live über `npm run e2e` mit
  `DOCKWEAVE_WEB_TOKEN` aus der Umgebung)
- `deployments/` — systemd-Units, Keycloak, Paperclip-Wrapper, LAN-Zugang
- `integrations/` — Agenten-Integrationen, Tetragon
- `scripts/` — Install-/Uninstall-Skripte (`install.sh`, `uninstall.sh`)
- `todo/todo.schema.json`, `todo/todo.track.schema.json` — JSON-Schema
  (Draft 2020-12) für Aufgabenstände; aus dem Ananta-Projekt übernommen
- `todo/todo.*.json` — aktive, maschinenlesbare Aufgabenstände im
  Track-Format (validierbar gegen `todo.track.schema.json`)
- `todo/archive/*.json` — abgeschlossene Aufgabenstände (alle Tasks
  `done`/`deferred`); ältere im Legacy-Format, abgeschlossene Track-Dateien
  unverändert im Track-Format
- `tests/integration` — privilegierte Tests

## Docker-Label-Konvention

| Label | Bedeutung |
|---|---|
| `dockweave.managed=true` | Container gehört zu DockWeave |
| `dockweave.agent.id=<id>` | Stabile Agenten-ID |
| `dockweave.agent.name=<name>` | Anzeigename |

## Konventionen

- Go: `gofmt`, `go vet` sauber; Fehler immer mit Kontext (`fmt.Errorf("...: %w")`).
- Keine Mock-Daten in produktiven Pfaden; Provider liefern echte oder
  explizit als „unverfügbar" markierte Daten.
- DB-Zugriff nur über `internal/persistence`; Migrationen versioniert.
- Jede Änderung an `internal/mounts` erfordert einen Eintrag in
  `docs/security-decisions.md`, falls sie das Bedrohungsmodell berührt.
- Commits: klein, thematisch, Conventional-Commits-Stil
  (`feat:`, `fix:`, `docs:`, `test:`, `refactor:`, `chore:`).
- Dokumentation zweisprachig (Deutsch + Englisch); englische Dateien ohne
  Suffix, deutsche mit `.de.md`.

## Status-Felder der TODO-JSONs

Aktive Aufgabenstände folgen dem Ananta-Track-Schema
(`todo/todo.track.schema.json`):

- Status: `todo` → `in_progress` → `done` | `partial` | `blocked`
- Priorität: `P0`–`P3`; Risiko: `low`/`medium`/`high`/`critical`
- Jeder Task hat `acceptance_criteria` (Pflichtfeld), `depends_on` und
  `progress_percent`; die Zusammenfassungen (`tasks_status_summary`,
  `tasks_type_summary`, `progress_summary`) werden mitgepflegt.

Legacy-Dateien unter `todo/archive/` nutzen das ältere Format
(`domain`/`tasks` mit `status` `pending` → `in_progress` → `done` |
`blocked` | `deferred`).

Geänderte Stände werden im selben Commit wie der zugehörige Code gepflegt.
