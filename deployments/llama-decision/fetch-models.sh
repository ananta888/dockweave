#!/bin/sh
# Download Inkling 2 Mini (GGUF, IQ4_NL) and its vision projector and verify the checksums.
# Source: https://huggingface.co/ggml-org/Inkling-2-Mini-GGUF (original model: thinkingmachines/Inkling-2-Mini)
#
#   MODEL_DIR  target folder (default ~/.local/share/dockweave/models/inkling)
set -eu

DIR="${MODEL_DIR:-$HOME/.local/share/dockweave/models/inkling}"
BASE=https://huggingface.co/ggml-org/Inkling-2-Mini-GGUF/resolve/main
mkdir -p "$DIR"

fetch() { # file sha256
  if [ -f "$DIR/$1" ] && echo "$2  $DIR/$1" | sha256sum -c --status; then
    echo "ok: $1"
    return
  fi
  curl -fL --retry 3 -C - -o "$DIR/$1.part" "$BASE/$1"
  echo "$2  $DIR/$1.part" | sha256sum -c --quiet
  mv "$DIR/$1.part" "$DIR/$1"
  echo "downloaded: $1"
}

fetch Inkling-2-Mini-IQ4_NL.gguf       cbdf3fa9dc50a4124977980f37da4f1fa764b0cfe800d275cd43d26ce2a81af4
fetch mmproj-Inkling-2-Mini-Q8_0.gguf  233287272ec5ac39b4168677aba54a4c024f202410f5629fac1830e1059f8abb
