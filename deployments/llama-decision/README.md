# llama-decision: local model server with decision mode and vision

A local llama-server for DockWeave agents. One server provides:

- Chat and agents through the OpenAI API (`/v1/chat/completions`, tool calling, images).
- Decision mode `POST /v1/decision`. Answers to a finite JSON schema are scored, not generated, and every
  field comes back with a probability. This also works on images.

Agents use the decision mode through the MCP server [`integrations/decision-mcp`](../../integrations/decision-mcp/).

## Sources

| What | Where |
|---|---|
| llama.cpp fork with decision mode | [ananta888/llama.cpp-vision-decision](https://github.com/ananta888/llama.cpp-vision-decision), branch `inkling2`. `build.sh` pins the tested commit. |
| Decision engine and API docs | `tools/parallel-decision/README.md` in the fork |
| Model (GGUF) | [ggml-org/Inkling-2-Mini-GGUF](https://huggingface.co/ggml-org/Inkling-2-Mini-GGUF): `Inkling-2-Mini-IQ4_NL.gguf` and `mmproj-Inkling-2-Mini-Q8_0.gguf`, checked by sha256 in `fetch-models.sh` |
| Original model | [thinkingmachines/Inkling-2-Mini](https://huggingface.co/thinkingmachines/Inkling-2-Mini) |
| upstream | [ggml-org/llama.cpp](https://github.com/ggml-org/llama.cpp) |

## Install

Requirements:
- git, cmake ≥ 3.21 and a C++ compiler;
- for a GPU build, the CUDA toolkit (`nvcc` on the PATH or `CUDA_HOME`);
- about 18 GB of disk space for the model;
- Docker, because the server listens on the bridge gateway `172.17.0.1`.

```bash
CUDA_HOME=/usr/local/cuda deployments/llama-decision/install.sh
```

`install.sh` runs these steps:
1. `build.sh` clones the fork to `~/.local/share/dockweave/llama-decision/src` and builds `llama-server`. With CUDA it makes a GPU build, otherwise a CPU build.
2. `fetch-models.sh` downloads the model to `~/.local/share/dockweave/models/inkling` and checks the sha256.
3. It installs and starts the systemd user service `dockweave-llama-decision`, which runs `run-server.sh`.

Then add the MCP server to an agent:

```bash
integrations/decision-mcp/install.sh <agent>
dockweave agent restart <agent>
```

For agents that use the model for chat, point the harness at `http://172.17.0.1:8085/v1` with model `inkling-2-mini-agent`. For OpenCode, this is a provider with `@ai-sdk/openai-compatible`.

## Settings

Set these in `~/.config/dockweave/llama-decision.env` (shell syntax), then run `systemctl --user restart dockweave-llama-decision`:

| Variable | Default | Meaning |
|---|---|---|
| `CTX` | `163840` | context (160K) |
| `DECISION_SEQS` | `8` | parallel decision sequences |
| `UB` | `1024` | batch/ubatch size; larger values need more compute buffer |
| `OT` | `blk\.([0-5]\|1[7-9]\|2[0-3])\.ffn_.*_exps\.=CPU` | expert tensors kept on the CPU |
| `HOST` / `PORT` | `172.17.0.1` / `8085` | listen address; keep it off the LAN |
| `MODEL_DIR` | `~/.local/share/dockweave/models/inkling` | model folder |
| `LLAMA_SERVER_BIN` | from `build.sh` | an existing llama-server binary |
| `CUDA_HOME` | - | adds the CUDA libraries to `LD_LIBRARY_PATH` |
| `MODEL_ALIAS` | `inkling-2-mini-agent` | model name in the API |

The defaults fit a 16 GB GPU, measured on an RTX 5060 Ti over PCIe Gen3 x4, using about 14.9 GB of VRAM:

| Request | Result |
|---|---|
| Prefill | about 206 tokens/s |
| Generation | about 21 tokens/s |
| Text decision, 3 contexts | 6 s |
| Vision decision, 3 images | 20 s |

With 256K context, decision and vision do not fit in 16 GB, and the VRAM spills over and becomes about 15× slower. On smaller GPUs, move more expert layers to the CPU (`OT`) or lower `CTX`.
