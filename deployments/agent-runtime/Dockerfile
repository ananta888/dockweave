# syntax=docker/dockerfile:1.7
#
# dockweave/agent-runtime — the image DockWeave agents run in.
# Current Python (3.13) and Node (24) are preinstalled, plus git/ssh and the
# common harnesses (Claude Code, Codex, OpenCode), so an agent starts without
# installing a toolchain first.
#
# Build:
#   docker build -t dockweave/agent-runtime:local deployments/agent-runtime
#
# Use:
#   dockweave agent create my-agent --type opencode --image dockweave/agent-runtime:local \
#     --exec 'exec opencode --auto'

FROM python:3.13-slim-bookworm

ARG NODE_MAJOR=24
ARG OPENCODE_VERSION=2.2.6

ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    PIP_NO_CACHE_DIR=1

RUN apt-get update \
 && apt-get install -y --no-install-recommends \
      ca-certificates curl gnupg git openssh-client \
      build-essential pkg-config make \
      jq ripgrep fd-find less procps unzip \
      tmux passwd \
 && curl -fsSL "https://deb.nodesource.com/setup_${NODE_MAJOR}.x" | bash - \
 && apt-get install -y --no-install-recommends nodejs \
 && rm -rf /var/lib/apt/lists/*

RUN npm install -g \
      --allow-scripts=@anthropic-ai/claude-code,@opencode/cli \
      @anthropic-ai/claude-code \
      @openai/codex \
      "@opencode/cli@${OPENCODE_VERSION}"

# Non-root identity matches the daemon default (AGENT_UID/GID 1000).
RUN useradd -m -u 1000 -s /bin/bash agent \
 && mkdir -p /workspace /agent /memory \
 && chown -R 1000:1000 /workspace /agent /memory

USER 1000:1000
WORKDIR /workspace

# The daemon overrides the command; this keeps the image usable standalone.
CMD ["/bin/sh", "-c", "while :; do sleep 3600; done"]
