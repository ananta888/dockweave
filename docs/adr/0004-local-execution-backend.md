# ADR 0004 — Local execution backend (no Docker-in-Docker)

- Status: accepted
- Date: 2026-12-09
- Tracked in: `todo/todo.local-backend-2026-12-09.json`

## Context

DockWeave runs each agent as a Docker container today. Containers give us
private mount/PID/network namespaces, per-agent UIDs, cgroup limits, an
enforced egress network and a clean image boundary. Operators also want a
mode that runs agents as **local processes** in one environment, without a
nested Docker daemon.

A process backend cannot be a drop-in replacement for containers. It has to
rebuild as many boundaries as possible from Linux primitives and must fail
closed when a host cannot provide them.

## Decisions

### D-1: Rootful is the default local mode, rootless is optional

The native daemon already runs as root behind `dockweave-mountd`. The local
backend therefore uses a **rootful supervisor** by default:

- allocate one stable system UID/GID per agent from a reserved range,
- create user/mount/PID/UTS/IPC namespaces with `clone(2)`/`unshare(2)`,
- manage cgroup v2 limits directly,
- create per-agent network namespaces with veth + nftables.

A rootless mode (unprivileged user namespaces + subuid/subgid + newuidmap)
is supported as an explicit option, but is not the default: it needs
`newuidmap`/`newgidmap`, subuid entries and a delegated cgroup, and not every
host is configured for it.

### D-2: Shared read-only base rootfs + per-agent overlay

Local agents do not use the host filesystem as their root. The backend
prepares a **base rootfs** (Python, Node, git/ssh, harnesses, libc, shell)
once and gives every agent a private writable overlay or per-agent copy:

- base rootfs: read-only, versioned and integrity-checked;
- per-agent writable layer: `/agent`, `/memory`, `/workspace`, `/notes`,
  `/tmp`;
- system paths are mounted read-only into the agent's mount namespace.

The base rootfs is derived from the existing `dockweave/agent-runtime` image
layers (or an equivalent OCI source) at install/update time; the backend does
not need a Docker daemon at runtime. Binding host system paths read-only is
only a documented "reduced isolation" fallback, never the default.

### D-3: One identity per agent, allocated and audited

Rootful: system UIDs/GIDs from a reserved range (default
`200000–299999`). Rootless: subuid/subgid ranges with `newuidmap`/
`newgidmap`. Allocation is persistent, collision-free, idempotent and
returned on cleanup. Without a usable identity the agent does not start.

### D-4: Capability detection and fail-closed policy

Before a local agent starts, the daemon detects: unprivileged user
namespaces, Landlock ABI, seccomp availability, cgroup v2 delegation,
network-namespace tooling (veth/nftables or slirp4netns/pasta) and the kernel
version. If the requested isolation level cannot be provided, the start is
refused with a structured reason. There is no silent downgrade to host
sharing.

## Feasibility matrix (reference host)

Measured on the development host (WSL2, kernel 6.18, cgroup v2):

| Capability | Result | Consequence |
|---|---|---|
| `unshare -Ur` / `-Urm` | works | user/mount namespaces available |
| subuid/subgid for the user | `100000:65536` | rootless mapping possible |
| `newuidmap`/`newgidmap` | missing | rootless multi-ID mapping blocked until `uidmap` is installed |
| cgroup v2 controllers | `cpuset cpu io memory hugetlb pids rdma` | CPU/memory/PID limits possible |
| `slirp4netns` | present | rootless networking possible |
| `pasta` | missing | not required if slirp4netns is used |
| Landlock LSM | not visible via `securityfs` on WSL | ABI probe required; absent → fail closed for the strongest level |
| seccomp | available in kernel | filter can be installed |

The implementation must not assume this host. It probes the same facts and
reports them through the API/CLI (`dockweave local check`).

## Non-goals

- A container-equivalent kernel boundary. A process backend is weaker than a
  container; residual risks are documented.
- Protecting against host root.
- Running Docker images without preparing a rootfs.
- Replacing the Docker backend as the default. Docker stays the default;
  local is opt-in per agent.

## Consequences

- The Docker backend and the local backend live behind one
  `execution.Backend` interface.
- `Agent` gains `backend` and `local_spec`; persistence gets a migration and
  the default stays `docker`.
- The local runtime is a separate package (`internal/localruntime`) with
  capability detection, UID allocation, namespaces, confinement, supervisor
  and a rootfs provider.
- Security validation (escape tests, symlink planting, network bypass, cgroup
  limits) is a release gate, not an afterthought.
