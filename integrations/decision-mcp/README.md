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

1. Copy the script into the agent's memory, so it is available as `/memory/...` in the container:
   ```bash
   install -D -m644 integrations/decision-mcp/decision-mcp.mjs \
     /var/lib/dockweave/memories/<mem-id>/.local/lib/decision-mcp/decision-mcp.mjs
   ```
2. Register it. DockWeave writes the entry into the agent's harness config (OpenCode, Claude, Hermes) at start:
   ```bash
   curl --unix-socket /run/dockweave/dockweaved.sock -X POST \
     http://x/api/v1/agents/<agent>/mcp -H 'Content-Type: application/json' -d '{
       "name": "decision", "transport": "stdio", "command": "node",
       "args": ["/memory/.local/lib/decision-mcp/decision-mcp.mjs", "--url", "http://172.17.0.1:8085",
                "--model", "<model-alias>"],
       "enabled": true}'
   dockweave agent restart <agent>
   ```

The server needs `--decision-seqs` (and `--mmproj` for images); see `tools/parallel-decision/README.md` in the fork.
