#!/bin/sh
# Build llama-server with the decision mode (/v1/decision, vision decisions) from the
# llama.cpp-vision-decision fork, pinned to a tested commit.
#
#   LLAMA_DECISION_SRC  checkout folder (default ~/.local/share/dockweave/llama-decision/src)
#   LLAMA_DECISION_REF  commit to build (default: the tested one below)
#   CUDA_HOME           CUDA toolkit; when nvcc is found, a CUDA build is made, otherwise CPU only
#   CUDA_ARCH           CUDA architectures (default: native)
set -eu

REPO=https://github.com/ananta888/llama.cpp-vision-decision.git
BRANCH=inkling2
# tested: Inkling 2 Mini with decision, vision decision and chat (decision tests 34/34, vision 25/25)
TESTED_REF=bb191a95cd132c65123663b430bbe6d892a5f4d6

SRC="${LLAMA_DECISION_SRC:-$HOME/.local/share/dockweave/llama-decision/src}"
REF="${LLAMA_DECISION_REF:-$TESTED_REF}"

if [ ! -d "$SRC/.git" ]; then
  mkdir -p "$(dirname "$SRC")"
  git clone --filter=blob:none --branch "$BRANCH" --single-branch "$REPO" "$SRC"
fi
git -C "$SRC" fetch --quiet origin "$BRANCH"
git -C "$SRC" checkout --quiet --detach "$REF"

if [ -n "${CUDA_HOME:-}" ]; then
  PATH="$CUDA_HOME/bin:$PATH"
  LIBRARY_PATH="$CUDA_HOME/lib64:$CUDA_HOME/lib${LIBRARY_PATH:+:$LIBRARY_PATH}"
  export PATH LIBRARY_PATH
fi

set -- -DCMAKE_BUILD_TYPE=Release -DGGML_NATIVE=ON -DLLAMA_CURL=OFF
if command -v nvcc >/dev/null 2>&1; then
  NVCC="$(command -v nvcc)"
  CUDA_ROOT="$(dirname "$(dirname "$NVCC")")"
  # toolkits outside the linker's default paths: find and load libcudart/libcublas without LD_LIBRARY_PATH
  CUDA_LDFLAGS="-Wl,-rpath-link,$CUDA_ROOT/lib64 -Wl,-rpath-link,$CUDA_ROOT/lib -Wl,-rpath,$CUDA_ROOT/lib64 -Wl,-rpath,$CUDA_ROOT/lib"
  set -- "$@" -DGGML_CUDA=ON -DGGML_CUDA_FA=ON \
    -DCMAKE_CUDA_COMPILER="$NVCC" -DCUDAToolkit_ROOT="$CUDA_ROOT" \
    -DCMAKE_CUDA_ARCHITECTURES="${CUDA_ARCH:-native}" \
    -DCMAKE_EXE_LINKER_FLAGS="$CUDA_LDFLAGS" -DCMAKE_SHARED_LINKER_FLAGS="$CUDA_LDFLAGS"
  BUILD="$SRC/build-cuda"
  echo "CUDA build with $NVCC"
else
  BUILD="$SRC/build-cpu"
  echo "nvcc not found: CPU build (set CUDA_HOME for a GPU build)"
fi

cmake -S "$SRC" -B "$BUILD" "$@"
cmake --build "$BUILD" --config Release -j"$(nproc)" --target llama-server
echo "built: $BUILD/bin/llama-server"
