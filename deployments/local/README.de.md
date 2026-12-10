# DockWeave in einem Image ohne Docker darin

Dieses Image betreibt die komplette DockWeave-Control-Plane und die Agenten
als **lokale Prozesse**. Im finalen Image gibt es kein `dockerd`, kein
`containerd` und keine Docker-CLI. Agenten nutzen Linux-Namespaces, Landlock,
seccomp und cgroups (ADR 0004).

Sprache: Deutsch · [English](README.md)

## Schnellstart

```bash
cd deployments/local
cp ../allinone/dockweave.env.example dockweave.env   # optional: Vault-Passphrase
docker compose up -d --build
docker compose logs -f dockweave
```

Web-UI: <http://127.0.0.1:8789> (Token im Log; veröffentlicht auf 8789, weil
8788 belegt sein kann). Paperclip: <http://127.0.0.1:13100>.

Lokalen Agenten anlegen:

```bash
docker compose exec dockweave dockweave agent create demo \
  --type custom --image unused --backend local --local-isolation rootful \
  --exec 'exec sh'
docker compose exec dockweave dockweave agent start demo
```

Der Agent läuft als Prozess im Container (UID ab 200000, private Namespaces,
`/agent` read-only, `/memory`, `/workspace`, `/notes`). Python 3.13, Node 24
und die gängigen Harnesses (Claude Code, Codex, OpenCode) sind installiert.

## Privilegien

- Rootful Mounts/Namespaces brauchen `--privileged` (oder äquivalent
  `CAP_SYS_ADMIN` + unconfined seccomp). Die Compose-Datei setzt das.
- Rootless (`--local-isolation rootless`) vermeidet Mounts, braucht aber
  unprivileged User-Namespaces.
- cgroup-Limits brauchen eine delegierte cgroup-Hierarchie. In einem normalen
  Container fehlt die oft; die Compose-Datei deaktiviert die Pflicht
  (`LOCAL_REQUIRE_CGROUP=false`). Mit `--cgroupns=host` und
  `DOCKWEAVE_LOCAL_CGROUP_ROOT=/sys/fs/cgroup/dw-local` +
  `DOCKWEAVE_LOCAL_REQUIRE_CGROUP=true` werden Limits erzwungen.

## Was in diesem Image fehlt

- Docker Engine / containerd / Docker-CLI
- verschachtelte Agenten-Container (dafür das All-in-One-Image nutzen)

Die Agenten-Toolchain ist fest eingebaut; das lokale Backend nutzt das
Container-Dateisystem im „reduced“-Modus oder ein vorbereitetes Rootfs
(`scripts/prepare-local-rootfs.sh`) für Chroot/Overlay.

Details, Sicherheitsgrenzen und Fehlersuche: [docs/local-backend.de.md](../../docs/local-backend.de.md).
