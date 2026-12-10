# dockweave/agent-runtime

Agent image with the current toolchains already installed:

- Python 3.13 (`python`, `pip`)
- Node 24 (`node`, `npm`)
- git, OpenSSH client, build tools, ripgrep, jq, tmux
- Claude Code, Codex CLI, OpenCode 2.2.6

Non-root user `agent` (UID/GID 1000), matching the daemon's default
`AGENT_UID`/`AGENT_GID`.

## Build

```bash
make agent-images
# or directly:
docker build -t dockweave/agent-runtime:local deployments/agent-runtime
```

If npm cannot fetch the OpenCode platform binary, `make agent-images` falls
back to `Dockerfile.allinone`, which derives the agent image from the locally
built `dockweave/allinone:local` image (Python/Node/harnesses already inside).

## Local backend rootfs

The local execution backend uses a prepared read-only base rootfs:

```bash
sudo ./scripts/prepare-local-rootfs.sh dockweave/agent-runtime:local
# -> /var/lib/dockweave/local/rootfs (+ .dockweave-rootfs.json marker)
```

The rootfs is exported from the image once; agent runtime does not need a
Docker daemon. ADR 0004 describes the overlay/chroot design.

The all-in-one container builds this image automatically on first start (see
`../allinone/README.md`).

## Use

```bash
dockweave agent create opencode-01 --type opencode \
  --image dockweave/agent-runtime:local \
  --exec 'exec opencode --auto'

dockweave agent create claude-01 --type claude \
  --image dockweave/agent-runtime:local \
  --exec 'exec claude --dangerously-skip-permissions'
```

Harness sessions and installed per-user tools live under the agent's `HOME`
(`/memory` for a normal agent, `/members/<name>/memory` for members), so they
survive container recreation.
