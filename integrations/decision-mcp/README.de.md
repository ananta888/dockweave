# decision-mcp

MCP-stdio-Server für den Decision-Modus von llama-server (`POST /v1/decision`, aus dem Fork
`llama.cpp-vision-decision`). Das Modell schreibt keine Antwort Token für Token. Jedes Feld eines
endlichen Schemas (Enum, Boolean, begrenzte Ganzzahl oder Zahl) wird in einem gebündelten Durchlauf
bewertet. Jedes Feld kommt mit `probability`, `margin` und `entropy` zurück. Das Ergebnis passt
immer zum Schema.

| Tool | Eingabe |
|---|---|
| `decide` | `schema`, `contexts` (Liste von Texten) oder `text`, optional `instructions` |
| `decide_image` | `schema`, `images` (Dateipfade, `http(s)://`- oder `data:`-URLs), optional `text`, optional `separate` (ein Ergebnis pro Bild) |

Beide Tools nehmen außerdem `min_probability`, `min_margin` (Felder unterhalb dieser Grenzen landen in
`abstained`) und `return_probs`.

Keine Abhängigkeiten, Node ab Version 18 genügt, daher läuft er in den `node:22`-Agent-Images. Bilder
werden im Agent-Container gelesen, nur unterhalb von `/workspace` und dem Arbeitsverzeichnis
(`--roots`), höchstens 10 MB pro Bild.

## Optionen

| Argument | Env | Default |
|---|---|---|
| `--url` | `DECISION_URL` | `http://172.17.0.1:8085` (Gateway der Docker-Bridge) |
| `--model` | `DECISION_MODEL` | Default des Servers |
| `--roots` | `DECISION_ROOTS` | `/workspace`, Arbeitsverzeichnis |
| `--timeout-ms` | `DECISION_TIMEOUT_MS` | `300000` |
| - | `DECISION_API_KEY` | keiner; wird nur aus der Umgebung gelesen, nie als Argument übergeben |

## Einem Agenten hinzufügen

1. Das Skript ins Gedächtnis des Agenten kopieren, damit es im Container unter `/memory/...` liegt:
   ```bash
   install -D -m644 integrations/decision-mcp/decision-mcp.mjs \
     /var/lib/dockweave/memories/<mem-id>/.local/lib/decision-mcp/decision-mcp.mjs
   ```
2. Registrieren. DockWeave schreibt den Eintrag beim Start in die Harness-Konfiguration des Agenten (OpenCode, Claude, Hermes):
   ```bash
   curl --unix-socket /run/dockweave/dockweaved.sock -X POST \
     http://x/api/v1/agents/<agent>/mcp -H 'Content-Type: application/json' -d '{
       "name": "decision", "transport": "stdio", "command": "node",
       "args": ["/memory/.local/lib/decision-mcp/decision-mcp.mjs", "--url", "http://172.17.0.1:8085",
                "--model", "<modell-alias>"],
       "enabled": true}'
   dockweave agent restart <agent>
   ```

Der Server braucht `--decision-seqs` (und `--mmproj` für Bilder); siehe `tools/parallel-decision/README.md` im Fork.
