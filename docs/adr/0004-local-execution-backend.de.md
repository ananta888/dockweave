# ADR 0004 — Lokales Execution-Backend (ohne Docker-in-Docker)

- Status: accepted
- Datum: 2026-12-09
- Verfolgt in: `todo/todo.local-backend-2026-12-09.json`

## Kontext

DockWeave führt jeden Agenten heute als Docker-Container aus. Container
liefern private Mount-/PID-/Netz-Namespaces, per-Agent-UIDs, cgroup-Limits,
ein durchgesetztes Egress-Netz und eine saubere Image-Grenze. Gleichzeitig
soll ein Modus möglich sein, der Agenten als **lokale Prozesse** in einer
Umgebung ausführt – ohne verschachtelten Docker-Daemon.

Ein Prozess-Backend ist kein gleichwertiger Ersatz für Container. Es muss so
viele Grenzen wie möglich aus Linux-Primitiven nachbilden und bei fehlenden
Fähigkeiten **fail closed** arbeiten.

## Entscheidungen

### D-1: Rootful ist der Standard-Lokmodus, rootless optional

Der native Daemon läuft bereits als root hinter `dockweave-mountd`. Das lokale
Backend nutzt daher standardmäßig einen **rootful Supervisor**:

- stabile System-UID/GID pro Agent aus einem reservierten Bereich,
- User-/Mount-/PID-/UTS-/IPC-Namespaces über `clone(2)`/`unshare(2)`,
- cgroup-v2-Limits direkt,
- Netz-Namespace pro Agent mit veth + nftables.

Ein rootless Modus (unprivileged User-Namespaces + subuid/subgid +
newuidmap) ist als explizite Option möglich, aber nicht Default: Er braucht
`newuidmap`/`newgidmap`, subuid-Einträge und eine delegierte cgroup.

### D-2: Gemeinsames read-only Base-Rootfs + per-Agent-Overlay

Lokale Agenten nutzen nicht das Host-Dateisystem als Root. Das Backend
bereitet einmalig ein **Base-Rootfs** vor (Python, Node, git/ssh, Harnesse,
libc, Shell) und gibt jedem Agenten eine private beschreibbare Schicht:

- Base-Rootfs: read-only, versioniert, integritätsgeprüft;
- pro Agent beschreibbar: `/agent`, `/memory`, `/workspace`, `/notes`, `/tmp`;
- Systempfade werden read-only in den Mount-Namespace des Agenten gebunden.

Das Base-Rootfs wird zur Installations-/Update-Zeit aus den Layern des
bestehenden `dockweave/agent-runtime`-Images (oder einer gleichwertigen
OCI-Quelle) erzeugt; zur Laufzeit braucht das Backend keinen Docker-Daemon.
Host-Systempfade read-only zu binden ist nur ein dokumentierter
„reduced isolation“-Fallback, nie der Default.

### D-3: Eine Identität pro Agent, allokiert und auditiert

Rootful: System-UIDs/GIDs aus einem reservierten Bereich (Default
`200000–299999`). Rootless: subuid/subgid mit `newuidmap`/`newgidmap`.
Allokation ist persistent, kollisionsfrei, idempotent und wird beim Cleanup
freigegeben. Ohne nutzbare Identität startet der Agent nicht.

### D-4: Fähigkeitserkennung und Fail-closed-Policy

Vor dem Start eines lokalen Agenten erkennt der Daemon: unprivileged
User-Namespaces, Landlock-ABI, seccomp, cgroup-v2-Delegation,
Netz-Namespace-Werkzeuge (veth/nftables oder slirp4netns/pasta) und die
Kernelversion. Ist die gewünschte Isolationsstufe nicht erreichbar, wird der
Start mit strukturierter Begründung verweigert. Kein stiller Downgrade auf
Host-Sharing.

## Machbarkeitsmatrix (Referenzhost)

Gemessen auf dem Entwicklungs-Host (WSL2, Kernel 6.18, cgroup v2):

| Fähigkeit | Ergebnis | Konsequenz |
|---|---|---|
| `unshare -Ur` / `-Urm` | funktioniert | User-/Mount-Namespaces verfügbar |
| subuid/subgid des Users | `100000:65536` | rootless Mapping möglich |
| `newuidmap`/`newgidmap` | fehlen | rootless Multi-ID-Mapping erst nach `uidmap` |
| cgroup-v2-Controller | `cpuset cpu io memory hugetlb pids rdma` | CPU-/Memory-/PID-Limits möglich |
| `slirp4netns` | vorhanden | rootless Networking möglich |
| `pasta` | fehlt | nicht nötig, wenn slirp4netns genutzt wird |
| Landlock-LSM | unter WSL nicht über `securityfs` sichtbar | ABI-Probe nötig; fehlt sie → fail closed |
| seccomp | Kernel unterstützt es | Filter installierbar |

Die Implementierung darf diesen Host nicht voraussetzen, sondern probt
dieselben Fakten und meldet sie über API/CLI (`dockweave local check`).

## Nicht-Ziele

- Eine container-gleiche Kernel-Grenze. Ein Prozess-Backend ist schwächer;
  Restrisiken werden dokumentiert.
- Schutz gegen Host-Root.
- Docker-Images ohne vorbereitetes Rootfs ausführen.
- Das Docker-Backend als Default ablösen. Docker bleibt Default; lokal ist
  Opt-in pro Agent.

## Konsequenzen

- Docker- und lokales Backend liegen hinter einem
  `execution.Backend`-Interface.
- `Agent` erhält `backend` und `local_spec`; die Persistenz bekommt eine
  Migration, Default bleibt `docker`.
- Die lokale Runtime ist ein eigenes Paket (`internal/localruntime`) mit
  Fähigkeitserkennung, UID-Allokation, Namespaces, Confinement, Supervisor
  und Rootfs-Provider.
- Sicherheitsvalidierung (Escape-Tests, Symlink-Planting, Netz-Bypass,
  cgroup-Limits) ist ein Release-Gate, kein Nachgedanke.
