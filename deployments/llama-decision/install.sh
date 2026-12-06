#!/bin/sh
# Build the server, fetch the model and install the systemd user service dockweave-llama-decision.
# Steps can be skipped with SKIP_BUILD=1 / SKIP_MODELS=1 (e.g. with an existing build or model folder,
# set LLAMA_SERVER_BIN / MODEL_DIR in ~/.config/dockweave/llama-decision.env).
set -eu

HERE="$(cd "$(dirname "$0")" && pwd)"
[ "${SKIP_BUILD:-0}" = 1 ] || "$HERE/build.sh"
[ "${SKIP_MODELS:-0}" = 1 ] || "$HERE/fetch-models.sh"

UNIT_DIR="$HOME/.config/systemd/user"
mkdir -p "$UNIT_DIR"
sed "s|@RUN_SERVER@|$HERE/run-server.sh|" "$HERE/dockweave-llama-decision.service" \
  > "$UNIT_DIR/dockweave-llama-decision.service"
systemctl --user daemon-reload
systemctl --user enable --now dockweave-llama-decision.service
echo "service started: systemctl --user status dockweave-llama-decision"
echo "log: journalctl --user -u dockweave-llama-decision -f"
