# Local agent teams: Inkling, decision mode, Paperclip, herdr

This guide rebuilds the complete setup from two public repositories:

- **DockWeave** (this repository): sandboxed agents, web UI, team templates, gates, benchmark.
- **[ananta888/llama.cpp-vision-decision](https://github.com/ananta888/llama.cpp-vision-decision)**, branch
  `inkling2`: llama.cpp fork with the decision mode (`/v1/decision`, text and images). It serves the local model
  Inkling 2 Mini for chat, agents and decisions.

The result is agent teams in Paperclip with a lead, developers and reviewers. Each agent gets:
- its own sandbox and `/memory`;
- role instructions (AGENTS.md);
- the MCP servers and skills of its role;
- a model: local Inkling, or DeepSeek/ChatGPT through the credential broker.

Every `STATUS: DONE` has to pass the project's deterministic gate.

## Reference stack

What the setup was built and measured on. Newer versions should work; lower ones are not tested.

| Component | Version / value |
|---|---|
| CPU / RAM | AMD Ryzen 9 7940HS, 45 GB |
| GPU | NVIDIA RTX 5060 Ti 16 GB (eGPU, PCIe Gen3 x4), driver 610.88 |
| OS | Windows 11 + WSL2 (kernel 6.18), systemd enabled in WSL |
| Docker Engine | 29.4 |
| CUDA toolkit | 12.9 (incl. `cuda_nvml_dev`) |
| Go | 1.27.3 |
| Node.js | 22 (agent image `node:22-bookworm`), 24 on the host |
| Python | 3.12 on the host (bench, wrapper helpers), 3.11 in the gate image |
| llama.cpp fork | `inkling2` @ `bb191a95c` (pinned in `deployments/llama-decision/build.sh`) |
| Model | `Inkling-2-Mini-IQ4_NL.gguf` + `mmproj-Inkling-2-Mini-Q8_0.gguf` (ggml-org, sha256-checked) |
| Paperclip | `paperclipai` 2026.1106.0 |
| Harnesses | opencode 2.2.6, codex-cli 0.170 (herdr image), herdr 0.9.3 |

Measured with these settings (160K context, decision + vision on one server, 14.9 GB VRAM):
- prefill about 206 tokens/s, generation about 21 tokens/s;
- text decision with 3 contexts: 6 s;
- vision decision with 3 images: 20 s.

The server handles one chat request at a time (`--parallel 1`). The agents of a team queue up for it.

Agents on herdr (the default) start right away: codex and OpenCode are in the image. Without herdr, every opencode
agent installs opencode with npm at its first start (about 1 GB; with several at once around 10 minutes).

## 1. DockWeave

```bash
git clone https://github.com/ananta888/dockweave.git && cd dockweave
./scripts/install.sh            # one sudo prompt: build, install daemon + mount helper, start, verify
```

See the README for the daemon configuration (admin UID) and the credential broker.

## 2. Local model server (decision mode + vision)

```bash
CUDA_HOME=/usr/local/cuda deployments/llama-decision/install.sh
```

The script:
- builds `llama-server` from the fork at the pinned commit;
- downloads the model and checks its sha256;
- installs the user service `dockweave-llama-decision`.

The server listens on the Docker bridge (`172.17.0.1:8085`), so it is not reachable from the LAN. Settings go in
`~/.config/dockweave/llama-decision.env`; see `deployments/llama-decision/llama-decision.env.example` and the README
there.

## 3. Web UI, Paperclip, herdr, benchmark project

```bash
scripts/setup-local-teams.sh
```

The script only does user-level steps and skips everything that already exists:
- **web UI**: the user service `dockweave-web` on `127.0.0.1:8790`, with a random token in `~/.config/dockweave/web.env` (0600);
- **Paperclip**: checks the CLI and service, and writes `~/.config/dockweave/paperclip.env` from the example;
- **herdr image** `dockweave/herdr-agent` (codex + OpenCode): built when `herdr` is on the PATH. herdr is the default runtime of every template role; without it, use **alle ohne herdr** in the team builder;
- **benchmark project** in `~/dockweave-bench/run1`: initialized and registered as workspace `bench-run1`.

Install Paperclip itself first if it is missing (`deployments/paperclip/README.md`):

```bash
npm install -g paperclipai   # or the managed installer
paperclipai install --yes && paperclipai onboard --yes && paperclipai service install
```

Cloud models are optional and only needed for templates that use DeepSeek or ChatGPT. Store the keys once in the vault (`dockweave secret`, README → Credential vault). The local Inkling team needs no keys.

## 4. Create a team from a template

Open the web UI (the URL with the token is in `journalctl --user -u dockweave-web`, or use `~/.config/dockweave/web.env`). Then go to **Integrations → Teams (Vorlagen)**:

1. Choose a template, e.g. *Lokales Team mit Inkling (3)*. There are 9 templates with 3 to 10 agents; your own can be imported as JSON.
2. Set the agent prefix and the project (workspace). Adjust harness, model, workspace access and MCP servers per role. *Lokales Modell: URL / Name* sets the local server for the provider and the `decision` MCP (default Inkling on `http://172.17.0.1:8085/v1`). **alle über herdr** / **alle ohne herdr** switch the runtime of all roles at once.
3. Click **Team anlegen**. The log shows every step. Then send a **Mini-Test**: a task for one agent, which shows up in Paperclip.

For each role the team builder creates:
- a DockWeave agent with:
  - role instructions (`/agent/AGENTS.md`, mirrored into the harness's AGENTS.md / CLAUDE.md);
  - only the role's MCP servers and skills (inherited type defaults are switched off);
  - the model provider;
  - the workspace grant;
- a Paperclip process agent with role, title and reporting line to the lead;
- the team's roles file, from which the lead delegates child issues.

The same flow runs headless as a live E2E test (it creates real agents, so it is opt-in):

```bash
cd ui/web && set -a && . ~/.config/dockweave/web.env && set +a
TEAM_E2E=1 TEAM_TEMPLATE="Lokales Team mit Inkling (3)" TEAM_PREFIX=ink TEAM_WORKSPACE=bench-run1 \
  TEAM_SELECTS="2:2=rw" npx playwright test e2e/team-templates.spec.ts
```

`TEAM_SELECTS` sets cells of the role table: `row:column=value`. Here it gives the reviewer write access to `results/`.

## 5. Benchmark

```bash
python3 deployments/paperclip/bench/bench.py run --dir ~/dockweave-bench/run1 --company <company-id> \
  --lead <paperclip-id> --developer <paperclip-id> --reviewer <paperclip-id> --minutes 60 \
  --out ~/dockweave-bench/run1.json
```

The Paperclip ids are shown in the Paperclip tab, or with `paperclipai agent list -C <company> --json`. The benchmark
covers:
- 10 coding tasks with unit tests;
- bug triage with `decide`;
- image classification with `decide_image`;
- one goal the lead splits into child issues.

Scoring runs offline in a container. Details are in `deployments/paperclip/bench/README.md`.

## Local files (never in the repository)

| File | Content | Example |
|---|---|---|
| `~/.config/dockweave/web.env` | `DOCKWEAVE_WEB_TOKEN` | written by `setup-local-teams.sh` |
| `~/.config/dockweave/paperclip.env` | wrapper paths (Paperclip CLI, DockWeave CLI, host workspace) | `deployments/paperclip/paperclip.env.example` |
| `~/.config/dockweave/llama-decision.env` | model folder, binary, context, CUDA path | `deployments/llama-decision/llama-decision.env.example` |
| `~/.config/dockweave/teams/<company>-roles.json` | role → Paperclip agent id per team | written by the team builder |
| vault (`dockweave secret`) | provider API keys | – |
