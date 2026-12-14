# syntax=docker/dockerfile:1.7
#
# dockweave/local — DockWeave in a single container WITHOUT Docker inside.
# Agents run as local processes (namespaces/Landlock/cgroups); there is no
# dockerd, no containerd and no Docker CLI in the final image.
#
# Run privileged (rootful mounts) or with the rootless isolation level.

ARG NODE_MAJOR=24
ARG PYTHON_VERSION=3.13
ARG PAPERCLIP_VERSION=latest

# ---- Web UI ----------------------------------------------------------------
FROM node:${NODE_MAJOR}-bookworm AS web
WORKDIR /src/ui/web
COPY ui/web/package.json ui/web/package-lock.json ./
RUN npm ci
COPY ui/web/ ./
RUN npm run build

# ---- Go binaries -----------------------------------------------------------
FROM golang:1.27.3 AS build
ENV GOTOOLCHAIN=local CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/ui/web/dist/dockweave-web/browser/ /src/internal/webui/dist/
RUN mkdir -p /out \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave           ./cmd/dockweave \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweaved          ./cmd/dockweaved \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-mountd    ./cmd/dockweave-mountd \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-broker    ./cmd/dockweave-broker \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-local-init ./cmd/dockweave-local-init \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-tui       ./cmd/dockweave-tui

# ---- Runtime toolchain (Python/Node/harnesses, no Docker) -------------------
FROM python:${PYTHON_VERSION}-slim-bookworm

ARG NODE_MAJOR
ARG PAPERCLIP_VERSION

ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    DOCKWEAVE_BROKER_DATA_DIR=/var/lib/dockweave/broker \
    DOCKWEAVE_BROKER_ADMIN_SOCKET=/var/lib/dockweave/broker/admin.sock \
    DOCKWEAVE_SOCKET=/run/dockweave/dockweaved.sock

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl gnupg git openssh-client jq ripgrep tmux \
      tini util-linux iproute2 iptables nftables procps \
      build-essential pkg-config make passwd \
 && curl -fsSL "https://deb.nodesource.com/setup_${NODE_MAJOR}.x" | bash - \
 && apt-get install -y --no-install-recommends nodejs \
 && rm -rf /var/lib/apt/lists/*

RUN npm install -g \
      --allow-scripts=@anthropic-ai/claude-code,@opencode/cli,paperclipai \
      @anthropic-ai/claude-code \
      @openai/codex \
      @opencode/cli@2.2.6 \
      "paperclipai@${PAPERCLIP_VERSION}"

# The web UI runs as root but the Paperclip CLI only works as the paperclip
# user (uid 1001) against a local-trusted instance. Delegate root invocations.
RUN printf '%s\n' \
      '#!/bin/sh' \
      'if [ "$(id -u)" = "0" ]; then' \
      '  exec setpriv --reuid=1001 --regid=1001 --init-groups env HOME="${DOCKWEAVE_PAPERCLIP_DATA_DIR:-/var/lib/dockweave/paperclip}" /usr/bin/paperclipai "$@"' \
      'fi' \
      'exec /usr/bin/paperclipai "$@"' > /usr/local/bin/paperclipai \
 && chmod 0755 /usr/local/bin/paperclipai

COPY --from=build /out/ /usr/local/bin/
COPY deployments/paperclip/ /opt/dockweave/deployments/paperclip/
COPY deployments/local/entrypoint.sh /usr/local/bin/dockweave-local-entrypoint
RUN chmod 0755 /usr/local/bin/dockweave-local-entrypoint \
 && chmod 0755 /opt/dockweave/deployments/paperclip/dockweave-run.sh \
 && groupadd -f dockweave \
 && (id -u paperclip >/dev/null 2>&1 || useradd -u 1001 -m -s /bin/bash paperclip) \
 && usermod -aG dockweave paperclip \
 && mkdir -p /var/lib/dockweave /run/dockweave /etc/dockweave /var/log /workspace

EXPOSE 8788 3100
VOLUME ["/var/lib/dockweave", "/run/dockweave"]

ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/dockweave-local-entrypoint"]
