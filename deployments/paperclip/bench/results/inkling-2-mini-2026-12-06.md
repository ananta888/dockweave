# Reference run: local team on Inkling 2 Mini (2026-12-06)

The team was *Lokales Team mit Inkling (3)* (lead, developer, reviewer), opencode in plain Docker. Each agent had its role
AGENTS.md, only its role's MCP servers (`decision`, plus `sequential-thinking` for the lead) and only the `decision-mcp`
skill. The model was Inkling 2 Mini IQ4_NL on `deployments/llama-decision` with default settings:
- RTX 5060 Ti 16 GB;
- 160K context;
- decision mode and vision on the same server.

The gates were the previous workspace-wide `check.py` gate, before the issue-scoped gates existed.

**Result: 11 of 11 tasks in 40.1 of 60 minutes. All 10 coding tasks pass their original tests (offline sandbox), all
on the first attempt.**

| Task | Role | Seconds | Result |
|---|---|---|---|
| slugify | developer | 50 | tests pass |
| roman | developer | 38 | tests pass (solved by the run aborted before; not a real measurement) |
| duration | developer | 111 | tests pass |
| intervals + lru | lead → 3 child issues | 710 | both modules pass |
| semver | developer | 294 | tests pass |
| isbn | developer | 188 | tests pass |
| calc | developer | 294 | tests pass |
| csvline | developer | 322 | tests pass |
| wordfreq | developer | 95 | tests pass |
| bug triage (`decide`) | reviewer | 110 | content 8/8 severities, security bug found; wrong file name and schema |
| image classification (`decide_image`) | reviewer | 196 | content 6/6 shapes, 6/6 colours; wrong file name and schema |

Findings:
- **Instructions.** The reviewer ignored the required result file names and formats in the task text, and the
  workspace-wide gate did not catch it. Since then:
  - issue-scoped gates (`result-triage`, `result-shapes`) require the exact file and format;
  - the agent gets the checks as generated acceptance text.
- **Timeout.** Run 0 failed on the daemon's fixed 3-minute agent timeout. Since then the caller sets the timeout
  (`X-DockWeave-Timeout`, from the role timeout).

Raw result: `inkling-2-mini-2026-12-06.json`.
