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

## OIDC und menschliche Berechtigungen

Das Web-Gateway läuft in diesem Container als root (UID 0).
`DOCKWEAVE_GATEWAY_UIDS=0` (in `docker-compose.yml` gesetzt) sorgt dafür, dass
der Daemon den vom Gateway weitergereichten OIDC-Menschen
(`X-DockWeave-Actor`) beachtet; damit funktionieren gruppenbasierte Rechte wie
`terminal.takeover` für `/ws/term`. Nur die Gateway-UID gehört dorthin, keine
Agenten- oder CLI-UIDs.

## Was in diesem Image fehlt

- Docker Engine / containerd / Docker-CLI
- verschachtelte Agenten-Container (dafür das All-in-One-Image nutzen)

Die Agenten-Toolchain ist fest eingebaut; das lokale Backend nutzt das
Container-Dateisystem im „reduced“-Modus oder ein vorbereitetes Rootfs
(`scripts/prepare-local-rootfs.sh`) für Chroot/Overlay.

Details, Sicherheitsgrenzen und Fehlersuche: [docs/local-backend.de.md](../../docs/local-backend.de.md).

## Eigener Credential-Vault

Die Compose-Datei mountet einen **separaten** Broker-Store, nicht den der
Host-Installation:

- Passphrase: `deployments/local/dockweave.env` (0600, von Git ignoriert)
- Vault/Policy/Sessions: `~/.local/share/dockweave-local/broker` (Bind-Mount)

Einmalig anlegen:

```bash
mkdir -p ~/.local/share/dockweave-local/broker
chmod 700 ~/.local/share/dockweave-local/broker
# DOCKWEAVE_VAULT_PASSPHRASE in deployments/local/dockweave.env setzen
docker compose up -d --build
```

Credential nur in diesem Store ablegen:

```bash
printf '%s' "$DEEPSEEK_API_KEY" | docker exec -i \
  -e DOCKWEAVE_BROKER_ADMIN_SOCKET=/var/lib/dockweave/broker/admin.sock \
  <container> dockweave secret put deepseek-main --provider deepseek
```

Grant und Session wie gewohnt.

## Optionale RAG-Integration

Das lokale Image kann den daemon-verwalteten RAG-Dienst betreiben. Den
Verschlüsselungsschlüssel als 0600-Datei bereitstellen (nie ins Image
einbacken) und RAG über die bestehenden `DOCKWEAVE_*`-Env-Overrides
aktivieren:

```bash
install -m 0600 /dev/null /var/lib/dockweave/rag.key
head -c 32 /dev/urandom > /var/lib/dockweave/rag.key
docker run --privileged \
  -e DOCKWEAVE_LOCAL_ENABLED=true -e DOCKWEAVE_LOCAL_CGROUP_ROOT= \
  -e DOCKWEAVE_LOCAL_REQUIRE_CGROUP=false \
  -e DOCKWEAVE_RAG_ENABLED=true -e DOCKWEAVE_RAG_BACKEND=embedded \
  -e DOCKWEAVE_RAG_ENCRYPTION_KEY_FILE=/run/secrets/rag.key \
  -v /var/lib/dockweave/rag.key:/run/secrets/rag.key:ro \
  -v dockweave-state:/var/lib/dockweave -v dockweave-run:/run/dockweave \
  dockweave/local:local
```

Danach `docker exec <container> dockweave rag status --json`. Für das optionale
Qdrant-Backend `--profile rag` sowie `DOCKWEAVE_RAG_BACKEND=qdrant`,
`DOCKWEAVE_RAG_QDRANT_URL`, `DOCKWEAVE_RAG_EMBEDDINGS_URL` und
`DOCKWEAVE_RAG_EMBEDDINGS_MODEL` setzen (siehe [docs/rag.de.md](../../docs/rag.de.md)).
Wegwerfbaren Image-/Container-Smoke-Test (Embedded + echtes Qdrant, ohne
laufendes `dw-local-team` anzufassen) mit `make test-rag-smoke` bzw.
`scripts/test-rag-smoke.sh --build --with-qdrant` ausführen.
