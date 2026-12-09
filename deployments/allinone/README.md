# DockWeave all-in-one container

Run the **complete** DockWeave stack from one `docker run` / Compose service:

- nested Docker Engine (Docker-in-Docker)
- `dockweaved` + `dockweave-mountd`
- credential broker (optional, vault passphrase)
- Angular web UI (`dockweave web`)
- Paperclip (`paperclipai run`, optional)
- current **Python 3.13** and **Node 24**, git/ssh and the harnesses
  (Claude Code, Codex, OpenCode)

Agents run as **inner containers** of the nested daemon. That keeps the
existing per-agent `/agent`, `/memory`, `/workspace` mounts, grants, egress
profiles and monitoring intact.

Language: English · [Deutsch](README.de.md)

## Why Docker-in-Docker and not "agents as processes"?

DockWeave's security model is built on real containers: private mount
namespaces, the privileged mount helper, per-agent egress networks and the
credential broker. Running the daemon and the agents as plain processes in a
single container would drop those boundaries. One outer container with an
inner daemon gives the operator a single artifact while preserving the
architecture.

Trade-off: the container is **privileged**. Treat it like a Docker host.

## Quick start

```bash
cd deployments/allinone
cp dockweave.env.example dockweave.env
chmod 600 dockweave.env
# edit DOCKWEAVE_VAULT_PASSPHRASE (or leave empty to skip the broker)

docker compose up -d --build
docker compose logs -f dockweave
```

The first start also builds `dockweave/agent-runtime:local` in the background
(Python/Node/harnesses image). Wait for `agent image ... ready` in the log.

Web UI: <http://127.0.0.1:8788>. The token is printed in the log when
`DOCKWEAVE_WEB_TOKEN` is not set. Paperclip: <http://127.0.0.1:13100>
(published on 13100 because host port 3100 is commonly taken; inside the
container it stays 3100).

## Projects

Mount project directories into the outer container, then register them with
the daemon:

```yaml
    volumes:
      - /srv/projects:/srv/projects:rshared
```

```bash
docker compose exec dockweave dockweave workspace register myproject /srv/projects/myproject
```

Inner agents bind the same paths from the outer container's filesystem.

## Create agents

Use the prebuilt agent image:

```bash
docker compose exec dockweave dockweave agent create codex-01 \
  --type codex --image dockweave/agent-runtime:local \
  --exec 'exec codex --dangerously-bypass-approvals-and-sandbox'
```

Or a single container with several harnesses as members (no inner containers,
see [multi-agent-container.md](../multi-agent-container.md)):

```bash
docker compose exec dockweave dockweave agent create pod-01 \
  --type opencode --image dockweave/agent-runtime:local \
  --exec 'exec opencode --auto' \
  --members-file /opt/dockweave/examples/members.json
```

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `DOCKWEAVE_DIND` | `1` | start the nested Docker daemon |
| `DOCKWEAVE_DIND_STORAGE` | `overlay2` | falls back to `vfs` |
| `DOCKWEAVE_WEB` | `1` | start the web UI |
| `DOCKWEAVE_WEB_LISTEN` | `0.0.0.0:8788` | inside the container (published loopback in Compose) |
| `DOCKWEAVE_WEB_TOKEN` | random | web gateway token |
| `DOCKWEAVE_VAULT_PASSPHRASE` | – | enables the credential broker |
| `DOCKWEAVE_PAPERCLIP` | `0` in the entrypoint, `1` in Compose | start `paperclipai run` |
| `DOCKWEAVE_BUILD_AGENT_IMAGE` | `auto` | build the agent image on first start |
| `DOCKWEAVE_AGENT_IMAGE` | `dockweave/agent-runtime:local` | image name to build |
| `DOCKWEAVE_EGRESS_NFTABLES` | `false` | enforce broker-only egress with nftables |

State lives in the volumes `/var/lib/dockweave` (registry, memories,
workspaces, Paperclip data under `/var/lib/dockweave/paperclip`),
`/var/lib/docker` (inner images/containers) and `/run/dockweave` (sockets).
Paperclip runs as the unprivileged `paperclip` user (uid 1001) because its
embedded PostgreSQL refuses root.

## Paperclip

The image contains `paperclipai` and the DockWeave process wrapper. On first
start you still need to complete Paperclip onboarding and create the company /
process agents:

```bash
docker compose exec dockweave paperclipai install --yes
docker compose exec dockweave paperclipai onboard --yes
docker compose exec dockweave paperclipai run   # already running if enabled
```

The wrapper `dockweave-run.sh` and helper scripts are installed under
`/opt/dockweave/deployments/paperclip`; `DOCKWEAVE_PAPERCLIP_HELPER_DIR`,
`DOCKWEAVE_CLI`, `DOCKWEAVE_SOCKET` and `PAPERCLIPAI_BIN` are exported by the
entrypoint. See [paperclip/README.md](../paperclip/README.md).

## Security notes

- `privileged: true` is required for the nested daemon and mount helper. This
  is equivalent to giving the container host-root capabilities; do not expose
  it to untrusted users.
- Agents never get `/var/run/docker.sock`: they are inner containers without
  that bind.
- The web UI is token-protected and published on loopback by default. Do not
  publish `8787` (broker) or `13100` (Paperclip) to untrusted networks.
- The inner daemon uses its own bridge networks; `broker-only` and `offline`
  profiles work as on a host. `EGRESS_NFTABLES=true` requires the privileged
  container and fails closed.
- Nested storage: `overlay2` needs `/var/lib/docker` on a real volume. The
  entrypoint falls back to `vfs` (slow, disk-heavy) if needed.

## When not to use this

On a normal Linux host, the native install (`./scripts/install.sh`) remains
the recommended and leaner setup. Use the all-in-one image for demos, CI,
single-artifact deployments and machines where you deliberately want
everything inside one container.
