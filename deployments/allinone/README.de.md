# DockWeave als Einzelcontainer

Der komplette DockWeave-Stack aus einem `docker run` / Compose-Service:

- verschachtelte Docker Engine (Docker-in-Docker)
- `dockweaved` + `dockweave-mountd`
- Credential-Broker (optional, Vault-Passphrase)
- Angular-Web-UI (`dockweave web`)
- Paperclip (`paperclipai run`, optional)
- aktuelles **Python 3.13** und **Node 24**, git/ssh und die Harnesses
  (Claude Code, Codex, OpenCode)

Agenten laufen als **innere Container** des verschachtelten Daemons. Damit
bleiben die bestehenden Mounts (`/agent`, `/memory`, `/workspace`), Grants,
Egress-Profile und das Monitoring erhalten.

Sprache: Deutsch · [English](README.md)

## Warum Docker-in-Docker und nicht „Agenten als Prozesse“?

DockWeaves Sicherheitsmodell baut auf echten Containern: private
Mount-Namespaces, privilegierter Mount-Helfer, Egress-Netze pro Agent und der
Credential-Broker. Der Daemon und die Agenten als einfache Prozesse in einem
Container würden diese Grenzen aufgeben. Ein äußerer Container mit innerem
Daemon liefert ein einziges Artefakt und erhält die Architektur.

Preis: Der Container ist **privileged**. Behandle ihn wie einen Docker-Host.

## Schnellstart

```bash
cd deployments/allinone
cp dockweave.env.example dockweave.env
chmod 600 dockweave.env
# DOCKWEAVE_VAULT_PASSPHRASE setzen (oder leer lassen, um den Broker zu überspringen)

docker compose up -d --build
docker compose logs -f dockweave
```

Beim ersten Start wird zusätzlich `dockweave/agent-runtime:local` im
Hintergrund gebaut (Python/Node/Harness-Image). Auf `agent image ... ready`
im Log warten.

Web-UI: <http://127.0.0.1:8788>. Ohne `DOCKWEAVE_WEB_TOKEN` steht das Token im
Log. Paperclip: <http://127.0.0.1:13100> (auf 13100 veröffentlicht, weil
Host-Port 3100 oft belegt ist; im Container bleibt es 3100).

## Projekte

Projektverzeichnisse in den äußeren Container mounten und beim Daemon
registrieren:

```yaml
    volumes:
      - /srv/projects:/srv/projects:rshared
```

```bash
docker compose exec dockweave dockweave workspace register myproject /srv/projects/myproject
```

Innere Agenten binden dieselben Pfade aus dem Dateisystem des äußeren
Containers.

## Agenten anlegen

Mit dem fertigen Agenten-Image:

```bash
docker compose exec dockweave dockweave agent create codex-01 \
  --type codex --image dockweave/agent-runtime:local \
  --exec 'exec codex --dangerously-bypass-approvals-and-sandbox'
```

Oder ein Container mit mehreren Harnesses als Members (ohne innere Container,
siehe [multi-agent-container.de.md](../multi-agent-container.de.md)):

```bash
docker compose exec dockweave dockweave agent create pod-01 \
  --type opencode --image dockweave/agent-runtime:local \
  --exec 'exec opencode --auto' \
  --members-file /opt/dockweave/examples/members.json
```

## Konfiguration

| Variable | Default | Bedeutung |
|---|---|---|
| `DOCKWEAVE_DIND` | `1` | verschachtelten Docker-Daemon starten |
| `DOCKWEAVE_DIND_STORAGE` | `overlay2` | fällt auf `vfs` zurück |
| `DOCKWEAVE_WEB` | `1` | Web-UI starten |
| `DOCKWEAVE_WEB_LISTEN` | `0.0.0.0:8788` | im Container (Compose veröffentlicht Loopback) |
| `DOCKWEAVE_WEB_TOKEN` | zufällig | Token des Web-Gateways |
| `DOCKWEAVE_VAULT_PASSPHRASE` | – | aktiviert den Credential-Broker |
| `DOCKWEAVE_PAPERCLIP` | `0` im Entrypoint, `1` in Compose | `paperclipai run` starten |
| `DOCKWEAVE_BUILD_AGENT_IMAGE` | `auto` | Agenten-Image beim ersten Start bauen |
| `DOCKWEAVE_AGENT_IMAGE` | `dockweave/agent-runtime:local` | zu bauender Image-Name |
| `DOCKWEAVE_EGRESS_NFTABLES` | `false` | broker-only-Egress mit nftables erzwingen |

Zustand liegt in den Volumes `/var/lib/dockweave` (Registry, Memories,
Workspaces, Paperclip-Daten unter `/var/lib/dockweave/paperclip`),
`/var/lib/docker` (innere Images/Container) und `/run/dockweave` (Sockets).
Paperclip läuft als unprivilegierter Benutzer `paperclip` (UID 1001), weil
sein eingebettetes PostgreSQL als root nicht startet.

## Paperclip

Das Image enthält `paperclipai` und den DockWeave-Prozess-Wrapper. Beim ersten
Start müssen Onboarding und Company/Prozess-Agenten noch eingerichtet werden:

```bash
docker compose exec dockweave paperclipai install --yes
docker compose exec dockweave paperclipai onboard --yes
docker compose exec dockweave paperclipai run   # läuft bereits, wenn aktiviert
```

Der Wrapper `dockweave-run.sh` und die Helfer liegen unter
`/opt/dockweave/deployments/paperclip`; `DOCKWEAVE_PAPERCLIP_HELPER_DIR`,
`DOCKWEAVE_CLI`, `DOCKWEAVE_SOCKET` und `PAPERCLIPAI_BIN` setzt der Entrypoint.
Siehe [paperclip/README.md](../paperclip/README.md).

## Sicherheit

- `privileged: true` ist für den inneren Daemon und den Mount-Helfer nötig.
  Das entspricht Host-Root-Rechten; nicht für unvertrauenswürdige Nutzer
  freigeben.
- Agenten erhalten nie `/var/run/docker.sock`; sie sind innere Container ohne
  diesen Bind.
- Die Web-UI ist token-geschützt und standardmäßig nur auf Loopback
  veröffentlicht. `8787` (Broker) und `13100` (Paperclip) nicht in
  unvertrauenswürdige Netze veröffentlichen.
- Der innere Daemon nutzt eigene Bridge-Netze; `broker-only` und `offline`
  funktionieren wie auf einem Host. `EGRESS_NFTABLES=true` braucht den
  privilegierten Container und schlägt fail-closed fehl.
- Verschachtelter Speicher: `overlay2` braucht `/var/lib/docker` auf einem
  echten Volume. Der Entrypoint fällt sonst auf `vfs` zurück (langsam,
  speicherintensiv).

## Wann nicht

Auf einem normalen Linux-Host bleibt die native Installation
(`./scripts/install.sh`) die empfohlene, schlankere Variante. Das
All-in-One-Image ist für Demos, CI, Ein-Artefakt-Deployments und Maschinen
gedacht, auf denen bewusst alles in einem Container liegen soll.
