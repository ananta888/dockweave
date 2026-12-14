# DockWeave in one image without Docker inside

This image runs the complete DockWeave control plane plus the agents as
**local processes**. There is no `dockerd`, `containerd` or Docker CLI in the
final image. Agents use Linux namespaces, Landlock, seccomp and cgroups
(ADR 0004).

Language: English · [Deutsch](README.de.md)

## Quick start

```bash
cd deployments/local
cp ../allinone/dockweave.env.example dockweave.env   # optional: vault passphrase
docker compose up -d --build
docker compose logs -f dockweave
```

Web UI: <http://127.0.0.1:8789> (token in the log; published on 8789 because
8788 may be taken). Paperclip: <http://127.0.0.1:13100>.

Create a local agent:

```bash
docker compose exec dockweave dockweave agent create demo \
  --type custom --image unused --backend local --local-isolation rootful \
  --exec 'exec sh'
docker compose exec dockweave dockweave agent start demo
```

The agent runs as a process in the container (UID from 200000, private
namespaces, `/agent` read-only, `/memory`, `/workspace`, `/notes`). Python
3.13, Node 24 and the common harnesses (Claude Code, Codex, OpenCode) are
installed.

## Privileges

- Rootful mounts/namespaces need `--privileged` (or equivalent
  `CAP_SYS_ADMIN` + unconfined seccomp). The compose file sets it.
- Rootless (`--local-isolation rootless`) avoids mounts but needs
  unprivileged user namespaces.
- cgroup limits need a delegated cgroup hierarchy. In a plain container the
  delegation is often missing; the compose file disables the requirement
  (`LOCAL_REQUIRE_CGROUP=false`). Run the container with `--cgroupns=host`
  and set `DOCKWEAVE_LOCAL_CGROUP_ROOT=/sys/fs/cgroup/dw-local` plus
  `DOCKWEAVE_LOCAL_REQUIRE_CGROUP=true` to enforce limits.

## OIDC and human permissions

The web gateway runs as root (uid 0) in this container. `DOCKWEAVE_GATEWAY_UIDS=0`
(set in `docker-compose.yml`) makes the daemon honour the gateway-forwarded OIDC
human (`X-DockWeave-Actor`), so group-based permissions such as
`terminal.takeover` for `/ws/term` work. Only the gateway UID belongs there; do
not add agent or CLI UIDs.

## What is not in this image

- Docker Engine / containerd / Docker CLI
- Nested agent containers (use the all-in-one image for that)

The agent toolchain is baked into the image; the local backend uses the
container filesystem in "reduced" mode or a prepared rootfs
(`scripts/prepare-local-rootfs.sh`) for an isolated chroot/overlay.

See [docs/local-backend.md](../../docs/local-backend.md) for the full model,
security limits and troubleshooting.

## Own credential vault

The Compose file mounts a **separate** broker store from the host installation:

- passphrase: `deployments/local/dockweave.env` (0600, git-ignored)
- vault/policy/sessions: `~/.local/share/dockweave-local/broker` (bind mount)

Create it once:

```bash
mkdir -p ~/.local/share/dockweave-local/broker
chmod 700 ~/.local/share/dockweave-local/broker
# set DOCKWEAVE_VAULT_PASSPHRASE in deployments/local/dockweave.env
docker compose up -d --build
```

Add a credential to this store (not the host store):

```bash
printf '%s' "$DEEPSEEK_API_KEY" | docker exec -i \
  -e DOCKWEAVE_BROKER_ADMIN_SOCKET=/var/lib/dockweave/broker/admin.sock \
  <container> dockweave secret put deepseek-main --provider deepseek
```

Grant it to an agent and mint a session as usual.
