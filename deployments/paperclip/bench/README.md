# Team benchmark

Measures how well a Paperclip team on DockWeave works: role instructions (AGENTS.md), skills and MCP servers per
role, and the deterministic DONE gate.

## Contents

| Path | Purpose |
|---|---|
| `project/` | Benchmark project: 10 coding tasks (`tasks/*.py` stubs, specification in the docstring), unit tests, `check.py` (the gate), `.paperclip/gates.json`, `data/bugs.json` |
| `reference/` | Reference solutions, used only to validate the tests. Never copied into the workspace. |
| `bench.py` | `init` (copy the project, generate the shape images, write the test checksums), `run` (feed tasks through Paperclip), `score` (offline scoring) |

The gate (`python3 check.py`, run by the daemon in an offline sandbox after every `STATUS: DONE`) checks three things:
- the tests are unchanged, compared against `tests.sha256`;
- every started task passes its tests;
- the result files are valid JSON.

## Tasks

The run works through `PLAN` in `bench.py` until the deadline:
- coding tasks go to the developer, with one rework attempt when the gate fails;
- two decision tasks go to the reviewer: bug triage with `decide` and image classification with `decide_image`;
- one goal goes to the lead, which splits it into child issues for the developer and the reviewer.

Ground truth for the decision tasks lives only in `bench.py`. Scoring works like this:
- code is scored by running the original tests in an offline container (`node:22-bookworm`, `--network none`, read-only), never on the host;
- the decision tasks are scored by accuracy per field.

## Run

```bash
python3 deployments/paperclip/bench/bench.py init ~/dockweave-bench/run1
dockweave workspace register bench-run1 ~/dockweave-bench/run1
# create a team in the web UI (Integrations -> Teams), project "bench-run1"; the reviewer needs rw for results/
python3 deployments/paperclip/bench/bench.py run --dir ~/dockweave-bench/run1 --company <company-id> \
  --lead <paperclip-agent-id> --developer <id> --reviewer <id> --minutes 60 --out ~/dockweave-bench/run1.json
```

`--out` writes the result (tasks, attempts, durations, score) and a `.log` next to it.
