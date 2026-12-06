# decision-mcp

MCP stdio server for the decision mode of llama-server (`POST /v1/decision`, from the
`llama.cpp-vision-decision` fork). The model does not write an answer token by token. Each field of a
finite schema (enum, boolean, bounded integer or number) is scored in one batched pass, and each field
comes back with `probability`, `margin` and `entropy`. The result always matches the schema.

| Tool | Input |
|---|---|
| `decide` | `schema`, `contexts` (list of texts) or `text`, optional `instructions` |
| `decide_image` | `schema`, `images` (file paths, `http(s)://` or `data:` URLs), optional `text`, optional `separate` (one result per image) |

Both tools also take `min_probability`, `min_margin` (fields below these limits are listed in
`abstained`) and `return_probs`.

There are no dependencies; Node 18 or newer is enough, so it runs in the `node:22` agent images. Images
are read inside the agent container, only below `/workspace` and the working directory (`--roots`), at
most 10 MB each.

## Options

| Argument | Env | Default |
|---|---|---|
| `--url` | `DECISION_URL` | `http://172.17.0.1:8085` (Docker bridge gateway) |
| `--model` | `DECISION_MODEL` | server default |
| `--roots` | `DECISION_ROOTS` | `/workspace`, working directory |
| `--timeout-ms` | `DECISION_TIMEOUT_MS` | `300000` |
| - | `DECISION_API_KEY` | none; read from the environment only, never pass it as an argument |

## Add it to an agent

```bash
integrations/decision-mcp/install.sh <agent> [URL] [MODEL]   # defaults: http://172.17.0.1:8085, inkling-2-mini-agent
dockweave agent restart <agent>
```

The script copies `decision-mcp.mjs` into the agent's memory (`/memory/.local/lib/decision-mcp/` in the
container) and registers or updates the MCP entry `decision` through the daemon API. DockWeave writes the entry
into the agent's harness config (OpenCode, Claude, Hermes) at start. Run it again after changing the script.

The server it talks to (fork, model, systemd service) is set up by
[`deployments/llama-decision`](../../deployments/llama-decision/). Sources: the llama.cpp fork
[ananta888/llama.cpp-vision-decision](https://github.com/ananta888/llama.cpp-vision-decision) (branch `inkling2`),
API reference in its `tools/parallel-decision/README.md`.
