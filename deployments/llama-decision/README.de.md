# llama-decision: lokaler Modellserver mit Decision-Modus und Vision

Ein lokaler llama-server für DockWeave-Agenten. Ein Server bietet:

- Chat und Agenten über die OpenAI-API (`/v1/chat/completions`, Tool-Calling, Bilder).
- Decision-Modus `POST /v1/decision`. Antworten auf ein endliches JSON-Schema werden bewertet statt
  generiert, und jedes Feld kommt mit einer Wahrscheinlichkeit zurück. Das funktioniert auch mit Bildern.

Agenten nutzen den Decision-Modus über den MCP-Server [`integrations/decision-mcp`](../../integrations/decision-mcp/).

## Quellen

| Was | Wo |
|---|---|
| llama.cpp-Fork mit Decision-Modus | [ananta888/llama.cpp-vision-decision](https://github.com/ananta888/llama.cpp-vision-decision), Branch `inkling2`. `build.sh` pinnt den getesteten Commit. |
| Decision-Engine und API-Doku | `tools/parallel-decision/README.md` im Fork |
| Modell (GGUF) | [ggml-org/Inkling-2-Mini-GGUF](https://huggingface.co/ggml-org/Inkling-2-Mini-GGUF): `Inkling-2-Mini-IQ4_NL.gguf` und `mmproj-Inkling-2-Mini-Q8_0.gguf`, per sha256 in `fetch-models.sh` geprüft |
| Ursprungsmodell | [thinkingmachines/Inkling-2-Mini](https://huggingface.co/thinkingmachines/Inkling-2-Mini) |
| Upstream | [ggml-org/llama.cpp](https://github.com/ggml-org/llama.cpp) |

## Installation

Voraussetzungen:
- git, cmake ≥ 3.21 und ein C++-Compiler;
- für einen GPU-Build das CUDA-Toolkit (`nvcc` im PATH oder `CUDA_HOME`);
- rund 18 GB Plattenplatz für das Modell;
- Docker, weil der Server am Bridge-Gateway `172.17.0.1` lauscht.

```bash
CUDA_HOME=/usr/local/cuda deployments/llama-decision/install.sh
```

`install.sh` führt diese Schritte aus:
1. `build.sh` klont den Fork nach `~/.local/share/dockweave/llama-decision/src` und baut `llama-server`. Mit CUDA entsteht ein GPU-Build, sonst ein CPU-Build.
2. `fetch-models.sh` lädt das Modell nach `~/.local/share/dockweave/models/inkling` und prüft die sha256.
3. Es installiert und startet den systemd-User-Dienst `dockweave-llama-decision`, der `run-server.sh` ausführt.

Danach den MCP-Server einem Agenten hinzufügen:

```bash
integrations/decision-mcp/install.sh <agent>
dockweave agent restart <agent>
```

Für Agenten, die das Modell zum Chatten nutzen, die Harness auf `http://172.17.0.1:8085/v1` mit dem Modell `inkling-2-mini-agent` einstellen. Bei OpenCode ist das ein Provider mit `@ai-sdk/openai-compatible`.

## Einstellungen

In `~/.config/dockweave/llama-decision.env` setzen (Shell-Syntax), danach `systemctl --user restart dockweave-llama-decision` ausführen:

| Variable | Default | Bedeutung |
|---|---|---|
| `CTX` | `163840` | Kontext (160K) |
| `DECISION_SEQS` | `8` | parallele Decision-Sequenzen |
| `UB` | `1024` | Batch-/Ubatch-Größe; größere Werte brauchen mehr Compute-Buffer |
| `OT` | `blk\.([0-5]\|1[7-9]\|2[0-3])\.ffn_.*_exps\.=CPU` | Experten-Tensoren, die auf der CPU bleiben |
| `HOST` / `PORT` | `172.17.0.1` / `8085` | Lauschadresse; nicht ins LAN legen |
| `MODEL_DIR` | `~/.local/share/dockweave/models/inkling` | Modellordner |
| `LLAMA_SERVER_BIN` | aus `build.sh` | ein vorhandenes llama-server-Binary |
| `CUDA_HOME` | - | nimmt die CUDA-Bibliotheken in `LD_LIBRARY_PATH` auf |
| `MODEL_ALIAS` | `inkling-2-mini-agent` | Modellname in der API |

Die Defaults passen für eine 16-GB-GPU, gemessen mit einer RTX 5060 Ti an PCIe Gen3 x4 bei rund 14,9 GB VRAM:

| Anfrage | Ergebnis |
|---|---|
| Prefill | rund 206 Token/s |
| Generierung | rund 21 Token/s |
| Text-Decision, 3 Kontexte | 6 s |
| Vision-Decision, 3 Bilder | 20 s |

Mit 256K Kontext passen Decision und Vision nicht in 16 GB; dann läuft der VRAM über und alles wird rund 15× langsamer. Auf kleineren GPUs mehr Experten-Layer auf die CPU legen (`OT`) oder `CTX` senken.
