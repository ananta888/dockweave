#!/bin/sh
# Inkling 2 Mini on llama-server with the decision mode: chat/agents (OpenAI API), /v1/decision and vision
# in one server. Settings come from the environment or ~/.config/dockweave/llama-decision.env.
#
# Defaults are tuned for a 16 GB GPU: 160K context, KV cache q8_0, the experts of the loop layers 6-16
# (run 3x per token) on the GPU, the other experts on the CPU. With decision sequences and the vision
# projector, 256K does not fit 16 GB. Smaller GPUs: move more layers to the CPU (OT) or lower CTX.
#
# Listens on the Docker bridge gateway only: reachable from agent containers and the host, not from the LAN.
set -eu

ENV_FILE="${LLAMA_DECISION_ENV:-$HOME/.config/dockweave/llama-decision.env}"
# shellcheck disable=SC1090
[ -f "$ENV_FILE" ] && . "$ENV_FILE"

SRC="${LLAMA_DECISION_SRC:-$HOME/.local/share/dockweave/llama-decision/src}"
BIN="${LLAMA_SERVER_BIN:-}"
if [ -z "$BIN" ]; then
  for b in "$SRC/build-cuda/bin/llama-server" "$SRC/build-cpu/bin/llama-server"; do
    [ -x "$b" ] && BIN="$b" && break
  done
fi
[ -n "$BIN" ] || { echo "llama-server not found; run build.sh first" >&2; exit 1; }

DIR="${MODEL_DIR:-$HOME/.local/share/dockweave/models/inkling}"
UB="${UB:-1024}"
if [ -n "${CUDA_HOME:-}" ]; then
  LD_LIBRARY_PATH="$CUDA_HOME/lib64:$CUDA_HOME/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
  export LD_LIBRARY_PATH
fi

exec "$BIN" \
  -m "$DIR/Inkling-2-Mini-IQ4_NL.gguf" --mmproj "$DIR/mmproj-Inkling-2-Mini-Q8_0.gguf" \
  -a "${MODEL_ALIAS:-inkling-2-mini-agent}" \
  -c "${CTX:-163840}" --parallel 1 --decision-seqs "${DECISION_SEQS:-8}" \
  -ngl 99 -fa on -ctk "${KV_TYPE:-q8_0}" -ctv "${KV_TYPE:-q8_0}" --jinja \
  -b "$UB" -ub "$UB" --load-mode none \
  -ot "${OT:-blk\.([0-5]|1[7-9]|2[0-3])\.ffn_.*_exps\.=CPU}" \
  --host "${HOST:-172.17.0.1}" --port "${PORT:-8085}" "$@"
