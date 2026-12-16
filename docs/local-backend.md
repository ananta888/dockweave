# Local execution backend (no Docker-in-Docker)

Status: **complete, opt-in** (2026-12-10). Rootful mounts/rootfs/cgroups and a real Paperclip E2E were validated in a privileged container. Docker remains the default.

The local backend runs agents as processes in private Linux namespaces
instead of Docker containers. It is described in
[ADR 0004](adr/0004-local-execution-backend.md). This page is the operator
guide.

Language: English · [Deutsch](local-backend.de.md)

## What works today

- create/start/stop local agents (rootless **tested end-to-end**, rootful
  implemented; privileged paths need root)
- per-agent identity allocation (rootful), layout and ownership
- user/mount/PID/UTS/IPC namespaces via `dockweave-local-init`
- Landlock write confinement, seccomp denylist, capability drop,
  `no_new_privs`
- network namespace per agent; `offline` (only `lo`) and `broker-only`
  (loopback to a forwarder for the broker unix socket)
- cgroup v2 CPU/memory/PID limits
- primary harness + members with separate homes and a shared workspace
- AGENTS.md/skills/MCP materialization into the local roots
- supervisor with logs, graceful stop, run-state and reconcile report

## What is not implemented yet

- PTY/attach/exec into a local agent (no local terminal socket yet)
- native sessions for opencode/codex/claude against local agents
- `restricted-development` egress (fails closed)
- privileged end-to-end validation of mounts/rootfs (CI/LB-071)
- file-conflict detection without the mount table
- Paperclip process adapter without `docker exec`
- gates as a namespace sandbox

## Prerequisites

- Linux, cgroup v2, Landlock (kernel 5.13+), seccomp
- unprivileged user namespaces for rootless (`unshare -Ur true`)
- root for rootful mounts/rootfs, or a privileged host service

Probe the host:

```bash
dockweave local check
dockweave local check --isolation rootless --strict
```

## Configuration

| Key | Default | Meaning |
|---|---|---|
| `LOCAL_ENABLED` | `false` | enable the local backend on this daemon |
| `LOCAL_ROOT` | `/var/lib/dockweave/local` | per-agent trees |
| `LOCAL_BASE_ROOTFS` | `/var/lib/dockweave/local/rootfs` | prepared base rootfs |
| `LOCAL_UID_START/END` | `200000`/`299999` | rootful identity range |
| `LOCAL_HELPER_PATH` | `/usr/local/bin/dockweave-local-init` | init helper |
| `LOCAL_CGROUP_ROOT` | `/sys/fs/cgroup/dockweave` | cgroup v2 parent |
| `LOCAL_BROKER_SOCKET` | `/var/lib/dockweave/broker/broker.sock` | broker proxy socket |
| `LOCAL_REQUIRE_CGROUP` | `true` | fail when limits cannot be applied |

Network profile per agent: `offline` (default for local), `broker-only`,
`restricted-development` (fails closed), `unrestricted-legacy` (host net,
explicitly unsafe).

## Create and start

```bash
dockweave agent create local-01 --type custom --image unused \
  --backend local --local-isolation rootless \
  --exec 'exec sh'
dockweave grant create myproject local-01 --mode rw
dockweave agent start local-01
dockweave agent stop local-01
```

Rootless is useful for a quick test and for hosts without root. Rootful
adds bind mounts and the base rootfs.

## Base rootfs (rootful)

```bash
sudo ./scripts/prepare-local-rootfs.sh dockweave/agent-runtime:local
```

This exports the image once to `LOCAL_BASE_ROOTFS` and writes
`.dockweave-rootfs.json`. At start the helper mounts the rootfs read-only,
adds a per-agent overlay (`run/overlay/{upper,work,merged}`), binds
`/agent`, `/memory`, `/workspace`, `/notes`, `/tmp`, and chroots.

If the default rootfs is missing, rootful starts fall back to the documented
"reduced" mode (host filesystem with read-only `/agent` and Landlock),
unless the agent explicitly requested a rootfs.

## Security and limits

- The local backend is weaker than a container. It does not protect against
  host root or kernel bugs.
- Landlock restricts writes to the agent roots; reads stay open.
- seccomp blocks mount/namespace/ptrace/module/bpf syscalls.
- The network namespace has no host route in `offline`/`broker-only`.
- `broker-only` starts a loopback TCP forwarder to the broker unix socket and
  sets `DOCKWEAVE_BROKER_BASE_URL=http://127.0.0.1:8787`.
- Identity and run-state are persisted; reconcile reports running/stale/PID
  reuse and never kills processes.

## Troubleshooting

```bash
dockweave local check
dockweave agent inspect local-01
docker logs ...          # not for local agents
ls /var/lib/dockweave/local/<agent>/run/output.log
```

- `local backend not ready`: missing userns/Landlock/seccomp/cgroup; see
  `local check`.
- `bind mounts require the rootful local mode`: use rootful or rootless
  without mounts.
- `broker-only ... socket unavailable`: start the broker or set
  `LOCAL_BROKER_SOCKET`.
- `restricted-development ... not implemented`: use `offline`/`broker-only`.

## Rollout and rollback

- The backend is off by default. Enable it per host with
  `LOCAL_ENABLED=true`; enable it per agent with `--backend local`.
- Mixed operation is supported: Docker and local agents coexist on one
  daemon. Docker remains the default for new agents.
- Rollback: stop local agents, set `LOCAL_ENABLED=false` (and optionally
  clear `LOCAL_ROOT`). Local agents then fail closed on start; their data
  stays under `LOCAL_ROOT`.
- Abort criteria: any escape or network leak, missing Landlock/seccomp/cgroup,
  or a start that silently degrades isolation. Disable the backend and keep
  the Docker path.

## Benchmark

`BenchmarkSupervisorStartStop` (rootless, `sh -c true`): ~3.6 ms per
start+stop on the reference host. Run it with:

```bash
go test ./internal/localruntime -run '^$' -bench BenchmarkSupervisorStartStop -benchtime=10x
```

## Runtime support

The local backend supports the plain `docker` runtime adapter only. Agents
with `runtime=herdr` or `runtime=paperclip` are rejected at validation; those
runtimes remain Docker-only.

## Gates

Gate execution currently uses Docker sandbox containers. For local agents the
runner refuses fail-closed (`gates for local agents are not implemented`).
A namespace-based gate sandbox is a follow-up (LB-062).

## Single container without Docker-in-Docker

Use the `deployments/local` image: it contains DockWeave, Python 3.13, Node 24
and the harnesses, but **no Docker Engine, containerd or Docker CLI**. Agents
run as local processes inside that one container.

```bash
cd deployments/local
docker compose up -d --build
```

See [deployments/local/README.md](../deployments/local/README.md). The
all-in-one image (`deployments/allinone`, with `DOCKWEAVE_DIND=0`) can also run
without starting its nested daemon, but still ships the Docker binaries.

## Terminal attach

For local agents the web terminal / `dockweave attach` opens an interactive
shell in the agent's namespaces (the main harness TUI is retained for native
sessions but not shared as the attach TTY yet).

## RAG bridge and /knowledge

When the daemon RAG service is enabled, `dockweave-local-init` starts a
per-agent loopback forwarder (`rag_bridge_socket`/`rag_bridge_listen` in the
init spec) that proxies the agent's dedicated read-only unix bridge socket.
The agent receives `DOCKWEAVE_RAG_URL=http://127.0.0.1:<per-agent-port>` and
never the daemon admin socket; bridge failures abort the start (fail-closed).
Rootful local agents also receive the shared `/knowledge` mount when
`KNOWLEDGE_DIR` is configured; rootless agents do not create bind mounts.
Docker agents get their own bridge directory read-only at
`/run/dockweave/rag` and the shared `/knowledge` directory when present.
