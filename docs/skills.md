# Skills (Agent Skill catalog)

DockWeave manages Agent Skills (`SKILL.md` + optional `references/`, `scripts/`,
`assets/`) centrally and materializes them into each harness's skills folder at
agent start.

## Standard skills

Bundled standard skills are embedded in the daemon, written to the managed
skills directory (`<root>/skills/`) on startup and assigned to any agent type
with one click in the web UI. All files (including references, scripts and
license notices) are copied into the agent, not just a stub.

- `keycloak-oidc-human-guide` — Keycloak/OIDC identity-data boundaries, audit
  trails, privacy and delegated administration (German and English references).
- `claude-fuer-deutsches-recht` — German legal practice on top of the
  [`Klotzkette/claude-fuer-deutsches-recht`](https://github.com/Klotzkette/claude-fuer-deutsches-recht)
  collection (315 plugins, 3198 skills): binding methodology/citation/format
  rules, the full plugin catalog, upstream license notices (Apache-2.0 OR MIT)
  and `scripts/fetch_plugin.py` to fetch a selected plugin from the pinned
  upstream release (`v500.00.0`). The upstream repo is a marketplace, so
  individual plugins are downloaded on demand and checked against the bundled
  catalog instead of embedding gigabytes of test files. The skill is a
  technical aid, not legal advice.
- `rag-example` — small stdlib-only RAG example for every agent: indexes local
  text/Markdown/code folders into chunks, retrieves with BM25 (offline) or
  optional hybrid/vector search via an explicitly configured OpenAI-compatible
  embeddings endpoint, and prints prompt-ready context with source paths and
  line ranges for `[n]` citations. The agent generates the answer from the
  retrieved context; no network calls happen unless embeddings are configured.
  Works for any agent type once assigned from the Skills tab (or via the
  agent-type skills API). When the daemon RAG service is enabled
  (`RAG_ENABLED=true`), the skill uses `dockweave rag ...` and the read-only
  MCP tools (`rag_status`, `rag_collections`, `rag_search`, `rag_context`)
  instead of a private index; the daemon also registers the skill and the
  read-only DockWeave MCP server as defaults for every agent type
  (`opencode`, `claude`, `codex`, `hermes`, `gemini`, `antigravity`, `custom`)
  and backfills existing agents without overwriting user/type entries. See
  [rag.md](rag.md). Optional Qdrant backend:
  `--backend qdrant` uses the Qdrant REST API (dense embeddings required; no
  BM25) for larger collections; the embedded JSON store remains the
  default/fallback. The local Compose file offers an optional `rag` profile
  for a loopback-only Qdrant sidecar.

## Stores

The **Skills** tab in the web UI lists curated stores:

| Store | Repository |
|---|---|
| Claude Skills (Anthropic) | `anthropics/skills` |
| Codex Skills (OpenAI) | `openai/skills` |
| Cross-Agent Skills (TerminalSkills) | `TerminalSkills/skills` |

Install downloads only the selected skill folder from the store's GitHub
tarball. Downloads are restricted to the allowlisted repositories above (plus
the bundled skill's repository), capped by size/file count, and reject path
traversal and symlinks. `SKILL.md` is required and its frontmatter supplies the
name and description. Downloads are restricted to the allowlisted repositories
above and the repositories of the bundled standard skills. Origin metadata is stored in `.dockweave-skill.json`.

## Assigning to an agent type

Installed skills appear in the catalog and can be added as a default for
`opencode`, `claude`, `codex`, `hermes`, `gemini`, `antigravity` or `custom`. Type
defaults are materialized on the next agent start; per-agent entries override
defaults with the same name.

Materialization targets:

| Type | Directory (inside the agent home) |
|---|---|
| opencode | `.config/opencode/skills/<name>` |
| claude | `.claude/skills/<name>` |
| codex | `.codex/skills/<name>` |
| hermes | `.hermes/skills/<name>` |
| gemini / antigravity | `.gemini/skills/<name>` |
| custom / default | `.dockweave/skills/<name>` |

## API

| Method | Path |
|---|---|
| `GET` | `/api/v1/skills/catalog` |
| `POST` | `/api/v1/skills/install` (`{repo, path, ref}`) |
| `DELETE` | `/api/v1/skills/{name}` |
| `GET/POST/PATCH/DELETE` | `/api/v1/agent-types/{type}/skills` |
| `GET/POST/PATCH/DELETE` | `/api/v1/agents/{id}/skills` |

The managed directory is `<root>/skills` (root: `/var/lib/dockweave/skills`).
Installed skills can be removed from the UI; type/agent assignments keep their
entry, so remove those too if the skill should disappear everywhere.

Hermes Agent (Nous Research) reads skills from `~/.hermes/skills/` and MCP
servers from the `mcp_servers` section of `~/.hermes/config.yaml`. DockWeave
manages only that section; other settings and comments in `config.yaml` are
kept. Hermes may also create and edit skills there itself.
