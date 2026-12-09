# syntax=docker/dockerfile:1.7
#
# dockweave/allinone — the complete DockWeave stack in one container:
#   Docker Engine (dind) + dockweaved + dockweave-mountd + broker + web UI
#   + Paperclip + Python 3.13 + Node 24 + the common agent harnesses.
#
# Run it privileged (Docker-in-Docker). Agents then run as inner containers,
# so the existing per-agent mounts, grants and egress profiles keep working.
# See deployments/allinone/README.md.

ARG NODE_MAJOR=24
ARG PYTHON_VERSION=3.13
ARG PAPERCLIP_VERSION=latest

# ---- Web UI (Angular) ------------------------------------------------------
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
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave              ./cmd/dockweave \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweaved             ./cmd/dockweaved \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-mountd       ./cmd/dockweave-mountd \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-broker       ./cmd/dockweave-broker \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-local-init    ./cmd/dockweave-local-init \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-ssh          ./cmd/dockweave-ssh \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-tui          ./cmd/dockweave-tui \
 && go build -trimpath -ldflags "-s -w" -o /out/dockweave-aimonitor    ./cmd/dockweave-aimonitor

# ---- Runtime ---------------------------------------------------------------
FROM ubuntu:24.04

ARG NODE_MAJOR
ARG PYTHON_VERSION
ARG PAPERCLIP_VERSION

ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    DOCKWEAVE_BROKER_DATA_DIR=/var/lib/dockweave/broker \
    DOCKWEAVE_BROKER_ADMIN_SOCKET=/var/lib/dockweave/broker/admin.sock \
    DOCKWEAVE_SOCKET=/run/dockweave/dockweaved.sock

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl gnupg git openssh-client jq ripgrep tmux \
      tini util-linux iproute2 iptables nftables \
      build-essential software-properties-common \
      python3 \
 && rm -rf /var/lib/apt/lists/*

# Docker Engine + CLI (nested daemon).
RUN curl -fsSL https://get.docker.com | sh

# Node (current major) and Python (current minor) for the agents.
RUN curl -fsSL "https://deb.nodesource.com/setup_${NODE_MAJOR}.x" | bash - \
 && apt-get install -y --no-install-recommends nodejs \
 && add-apt-repository -y ppa:deadsnakes/ppa \
 && apt-get update \
 && apt-get install -y --no-install-recommends \
      "python${PYTHON_VERSION}" "python${PYTHON_VERSION}-venv" "python${PYTHON_VERSION}-dev" \
 && "python${PYTHON_VERSION}" -m ensurepip --upgrade \
 && "python${PYTHON_VERSION}" -m pip --version \
 && ln -sf "/usr/bin/python${PYTHON_VERSION}" /usr/local/bin/python3 \
 && ln -sf "/usr/bin/python${PYTHON_VERSION}" /usr/local/bin/python \
 && rm -rf /var/lib/apt/lists/*

# Agent harnesses and Paperclip.
RUN npm install -g \
      --allow-scripts=@anthropic-ai/claude-code,@opencode/cli,paperclipai \
      @anthropic-ai/claude-code \
      @openai/codex \
      @opencode/cli@2.2.6 \
      "paperclipai@${PAPERCLIP_VERSION}"

COPY --from=build /out/ /usr/local/bin/
COPY deployments/paperclip/ /opt/dockweave/deployments/paperclip/
COPY deployments/agent-runtime/ /opt/dockweave/agent-runtime/
COPY examples/multi-agent/members.example.json /opt/dockweave/examples/members.json
COPY deployments/allinone/entrypoint.sh /usr/local/bin/dockweave-entrypoint
RUN chmod 0755 /usr/local/bin/dockweave-entrypoint \
 && chmod 0755 /opt/dockweave/deployments/paperclip/dockweave-run.sh \
 && groupadd -f dockweave \
 && (id -u paperclip >/dev/null 2>&1 || useradd -u 1001 -m -s /bin/bash paperclip) \
 && usermod -aG dockweave paperclip \
 && mkdir -p /var/lib/dockweave /run/dockweave /etc/dockweave /var/log

# Published ports: web UI (token) and Paperclip.
EXPOSE 8788 3100
VOLUME ["/var/lib/dockweave", "/var/lib/docker", "/run/dockweave"]

ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/dockweave-entrypoint"]
