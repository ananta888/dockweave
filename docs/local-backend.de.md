# Lokales Execution-Backend (ohne Docker-in-Docker)

Status: **vollständig, Opt-in** (2026-12-10). Rootful-Mounts/Rootfs/cgroups und ein echter Paperclip-E2E wurden in einem privilegierten Container verifiziert. Docker bleibt Default.

Das lokale Backend führt Agenten als Prozesse in privaten Linux-Namespaces
statt als Docker-Container aus. Grundlage: [ADR 0004](adr/0004-local-execution-backend.de.md).
Diese Seite ist die Betriebsanleitung.

Sprache: Deutsch · [English](local-backend.md)

## Was heute funktioniert

- Lokale Agenten anlegen/starten/stoppen (rootless **end-to-end getestet**,
  rootful implementiert; privilegierte Pfade brauchen root)
- Identitätsvergabe (rootful), Layout und Eigentümer
- User-/Mount-/PID-/UTS-/IPC-Namespaces über `dockweave-local-init`
- Landlock-Write-Confizement, seccomp-Denylist, Cap-Drop, `no_new_privs`
- Netz-Namespace pro Agent; `offline` (nur `lo`) und `broker-only`
  (Loopback zum Broker-Forwarder)
- cgroup-v2-Limits (CPU/Memory/PIDs)
- Primär-Harness + Members mit eigenen Homes und geteiltem Workspace
- AGENTS.md/Skills/MCP werden in die lokalen Roots geschrieben
- Supervisor mit Logs, Graceful Stop, Run-State und Reconcile-Bericht

## Was noch fehlt

- PTY/Attach/Exec in lokale Agenten
- Native Sessions für opencode/codex/claude gegen lokale Agenten
- `restricted-development`-Egress (fail closed)
- privilegierte End-to-End-Tests für Mounts/Rootfs (CI/LB-071)
- Datei-Konflikt-Erkennung ohne Mount-Tabelle
- Paperclip-Prozessadapter ohne `docker exec`
- Gates als Namespace-Sandbox

## Voraussetzungen

- Linux, cgroup v2, Landlock (Kernel 5.13+), seccomp
- unprivileged User-Namespaces für rootless (`unshare -Ur true`)
- root für rootful Mounts/Rootfs

Prüfen:

```bash
dockweave local check
dockweave local check --isolation rootless --strict
```

## Konfiguration

| Schlüssel | Default | Bedeutung |
|---|---|---|
| `LOCAL_ENABLED` | `false` | lokales Backend aktivieren |
| `LOCAL_ROOT` | `/var/lib/dockweave/local` | Agenten-Bäume |
| `LOCAL_BASE_ROOTFS` | `/var/lib/dockweave/local/rootfs` | vorbereitetes Rootfs |
| `LOCAL_UID_START/END` | `200000`/`299999` | rootful-Identitätsbereich |
| `LOCAL_HELPER_PATH` | `/usr/local/bin/dockweave-local-init` | Init-Helper |
| `LOCAL_CGROUP_ROOT` | `/sys/fs/cgroup/dockweave` | cgroup-v2-Eltern |
| `LOCAL_BROKER_SOCKET` | `/var/lib/dockweave/broker/broker.sock` | Broker-Proxy |
| `LOCAL_REQUIRE_CGROUP` | `true` | Start scheitert ohne Limits |

Netzprofil pro Agent: `offline` (Default lokal), `broker-only`,
`restricted-development` (fail closed), `unrestricted-legacy` (Host-Netz,
explizit unsicher).

## Anlegen und starten

```bash
dockweave agent create local-01 --type custom --image unused \
  --backend local --local-isolation rootless \
  --exec 'exec sh'
dockweave grant create myproject local-01 --mode rw
dockweave agent start local-01
dockweave agent stop local-01
```

Rootless ist für Tests und Hosts ohne root geeignet. Rootful ergänzt
Bind-Mounts und das Base-Rootfs.

## Base-Rootfs (rootful)

```bash
sudo ./scripts/prepare-local-rootfs.sh dockweave/agent-runtime:local
```

Exportiert das Image einmalig nach `LOCAL_BASE_ROOTFS` und schreibt
`.dockweave-rootfs.json`. Beim Start mountet der Helper das Rootfs read-only,
legt ein per-Agent-Overlay an (`run/overlay/{upper,work,merged}`), bindet
`/agent`, `/memory`, `/workspace`, `/notes`, `/tmp` und chrootet.

Fehlt das Default-Rootfs, nutzt rootful den dokumentierten „reduced“-Modus
(Host-Dateisystem, `/agent` read-only, Landlock), sofern der Agent kein
Rootfs explizit verlangt.

## Sicherheit und Grenzen

- Schwächer als ein Container; kein Schutz gegen Host-Root/Kernel-Bugs.
- Landlock beschränkt Schreiben auf die Agent-Roots; Lesen bleibt offen.
- seccomp blockt Mount/Namespace/Ptrace/Module/BPF.
- `offline`/`broker-only` haben keine Host-Route.
- `broker-only` startet einen Loopback-Forwarder zum Broker-Unix-Socket und
  setzt `DOCKWEAVE_BROKER_BASE_URL=http://127.0.0.1:8787`.
- Run-State wird persistiert; Reconcile meldet running/stale/PID-Reuse und
  killt nie Prozesse.

## Fehlersuche

```bash
dockweave local check
dockweave agent inspect local-01
ls /var/lib/dockweave/local/<agent>/run/output.log
```

- `local backend not ready`: Userns/Landlock/seccomp/cgroup fehlen.
- `bind mounts require the rootful local mode`: rootful nutzen oder rootless
  ohne Mounts.
- `broker-only ... socket unavailable`: Broker starten oder
  `LOCAL_BROKER_SOCKET` setzen.
- `restricted-development ... not implemented`: `offline`/`broker-only`
  verwenden.

## Rollout und Rollback

- Das Backend ist standardmäßig aus. Pro Host mit `LOCAL_ENABLED=true`
  aktivieren; pro Agent mit `--backend local`.
- Gemischter Betrieb ist möglich: Docker- und lokale Agenten auf einem
  Daemon. Docker bleibt Default für neue Agenten.
- Rollback: lokale Agenten stoppen, `LOCAL_ENABLED=false` setzen (optional
  `LOCAL_ROOT` leeren). Lokale Agenten starten dann fail-closed; Daten
  bleiben unter `LOCAL_ROOT`.
- Abbruchkriterien: jeder Escape/Netz-Leak, fehlende
  Landlock/seccomp/cgroup-Fähigkeiten oder ein stiller Isolations-Downgrade.
  Backend deaktivieren und den Docker-Pfad nutzen.

## Benchmark

`BenchmarkSupervisorStartStop` (rootless, `sh -c true`): ~3,6 ms pro
Start+Stop auf dem Referenzhost. Aufruf:

```bash
go test ./internal/localruntime -run '^$' -bench BenchmarkSupervisorStartStop -benchtime=10x
```

## Runtime-Support

Das lokale Backend unterstützt nur den einfachen `docker`-Runtime-Adapter.
Agenten mit `runtime=herdr` oder `runtime=paperclip` werden bei der
Validierung abgelehnt; diese Runtimes bleiben Docker-only.

## Gates

Die Gate-Ausführung nutzt derzeit Docker-Sandbox-Container. Für lokale Agenten
verweigert der Runner fail-closed (`gates for local agents are not implemented`).
Eine namespace-basierte Gate-Sandbox ist ein Folgeschritt (LB-062).

## Ein Container ohne Docker im Container

Das Image `deployments/local` enthält DockWeave, Python 3.13, Node 24 und die
Harnesses, aber **keine Docker Engine, kein containerd und keine Docker-CLI**.
Agenten laufen als lokale Prozesse in diesem einen Container.

```bash
cd deployments/local
docker compose up -d --build
```

Siehe [deployments/local/README.de.md](../deployments/local/README.de.md). Das
All-in-One-Image (`deployments/allinone`, `DOCKWEAVE_DIND=0`) kann ebenfalls
ohne gestarteten inneren Daemon laufen, enthält aber weiterhin die
Docker-Binaries.

## Terminal-Attach

Bei lokalen Agenten öffnet das Web-Terminal / `dockweave attach` eine
interaktive Shell in den Namespaces des Agenten (die Haupt-TUI bleibt für
native Sessions reserviert, wird aber noch nicht als Attach-TTY geteilt).

## RAG-Bridge und /knowledge

Bei aktiviertem Daemon-RAG startet `dockweave-local-init` einen per-Agent-
Loopback-Forwarder (`rag_bridge_socket`/`rag_bridge_listen` im Init-Spec), der
den dedizierten lesenden Unix-Bridge-Socket des Agenten proxyt. Der Agent
erhält `DOCKWEAVE_RAG_URL=http://127.0.0.1:<per-Agent-Port>` und niemals den
Daemon-Admin-Socket; Bridge-Fehler brechen den Start fail-closed ab. Rootful-
lokale Agenten erhalten zudem bei konfiguriertem `KNOWLEDGE_DIR` den
gemeinsamen `/knowledge`-Mount; rootless Agenten legen keine Bind-Mounts an.
Docker-Agenten erhalten ihr eigenes Bridge-Verzeichnis read-only unter
`/run/dockweave/rag` sowie bei Vorhandensein `/knowledge`.
