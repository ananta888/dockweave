# dockweave/herdr-agent — DockWeave agent image with the herdr runtime.
#
# Build (the herdr binary is copied from the host into the build context):
#   cp "$(command -v herdr)" deployments/herdr-agent/herdr
#   docker build -t dockweave/herdr-agent deployments/herdr-agent
#
# Use as the agent image with runtime "herdr":
#   dockweave agent create NAME --image dockweave/herdr-agent --runtime herdr --type codex
FROM node:22-bookworm

# herdr is a static-pie binary; drop it straight in.
COPY herdr /usr/local/bin/herdr
COPY entrypoint.sh /usr/local/bin/dockweave-herdr
RUN chmod +x /usr/local/bin/herdr /usr/local/bin/dockweave-herdr

# Harnesses baked in so `herdr agent start --kind <kind>` finds the canonical
# binary and agents need no npm install at their first start: codex and the
# pinned OpenCode version DockWeave's native OpenCode backend speaks.
RUN npm install -g @openai/codex @opencode/cli@2.2.6

WORKDIR /workspace
CMD ["/usr/local/bin/dockweave-herdr"]
