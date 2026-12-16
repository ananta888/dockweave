# RAG integration

DockWeave provides an optional daemon-managed retrieval-augmented generation
(RAG) service plus the bundled `rag-example` standard skill for local/offline
use. RAG is opt-in (`RAG_ENABLED=true` / `DOCKWEAVE_RAG_ENABLED=true`) and keeps
existing agents unchanged when disabled.

## Components

- `internal/rag`: daemon service, encrypted SQLite metadata/chunk store,
  ingestion, structure/token-aware chunking, embeddings client, BM25/hybrid
  retrieval, reranker/MMR, context builder and Qdrant REST adapter.
- `internal/api/rag.go`: `/api/v1/rag/...` endpoints behind the existing
  Unix-socket peer/role auth (monitor peers remain read-only; admin mutations
  require the admin role).
- `cmd/dockweave/rag.go`: `dockweave rag` CLI (status, collections, sources,
  documents, index/reindex, jobs/cancel, search/context, grants, retention
  purge/subject-report, key rotation, cache prune, legacy JSON import).
- `internal/mcp`: read-only MCP tools `rag_status`, `rag_collections`,
  `rag_search`, `rag_context`. Through the per-agent bridge the MCP server
  exposes only these RAG tools.
- `internal/rag/bridge.go`: per-agent read-only unix socket HTTP bridge with
  pinned agent identity. Local agents reach it via a loopback forwarder inside
  their netns; Docker agents get only their own bridge directory mounted
  read-only at `/run/dockweave/rag`. No agent receives the daemon admin socket
  or direct Qdrant/embedding credentials.
- `internal/skillcatalog/bundled/rag-example`: standard skill with standalone
  stdlib Python fallback (`scripts/rag.py`) that works without the daemon and
  an offline JSON/BM25 store. With RAG enabled, the skill and read-only
  DockWeave MCP server are materialized as defaults for all agent types
  (`opencode`, `claude`, `codex`, `hermes`, `gemini`, `antigravity`, `custom`)
  without overwriting existing per-agent/type entries.
- UI: `ui/web/src/app/components/rag.component.ts` provides status, sources,
  jobs, search/context and ACL grants; read-only roles see no write buttons.

## Source-code mapping

| Target | Integration points |
|---|---|
| Daemon config | `internal/config/config.go` (`Config`, `Default`, `applyPairs`, `validateRAG`, `validateRAGKeys`) and `internal/config/config_test.go` |
| Data model / store | `internal/model/rag.go`, `internal/rag/store.go` (`OpenStoreWithOptions`, AES-256-GCM encryption, key rotation, SQLite schema, grants, aliases, embedding cache) |
| Persistence migration | `internal/persistence/persistence.go` (`schemaVersion = 32`, RAG registry mirror tables) |
| Service / jobs | `internal/rag/service.go` (`NewService`, `StartIndexJob`, `runIndexJob`, `SearchWithOptions`, `ContextWithOptions`, ACL, retention, reindex, import) |
| API | `internal/api/api.go` routes + `internal/api/rag.go` handlers, `internal/api/auth.go` roles |
| CLI / MCP | `cmd/dockweave/rag.go`, `cmd/dockweave/main.go` (`mcp --rag-bridge` via `DOCKWEAVE_RAG_URL`), `internal/mcp/mcp.go` |
| Agent config / skills | `internal/agentconfig/agentconfig.go` (managed manifest merge preserves user MCP entries), `internal/agents/agents.go` (`EnsureRAGDefaults`, synthetic defaults), `internal/skillcatalog/bundled/rag-example/` |
| Local runtime / mounts | `internal/localruntime/spec.go`, `internal/localruntime/init.go` (RAG bridge forwarder), `internal/agents/local.go` (`/knowledge`, RAG env/bridge), `internal/dockerclient/dockerclient.go` (bridge dir + `/knowledge` mounts) |
| Ingestion / extraction | `internal/rag/chunk.go` (Unicode/German analyzer, legal/code tokens, token/char budget, pages/headings), `internal/rag/extract.go` (text/Markdown/code/HTML/CSV/DOCX/XLSX/PPTX/PDF, optional OCR), `internal/rag/redact.go`, `internal/rag/embed.go`, `internal/rag/qdrant.go` |
| Evaluation | `internal/rag/eval.go`, `internal/rag/testdata/eval/`, `cmd/dockweave-rag-eval` |
| Ops / docs | `deployments/local/docker-compose.yml` (`rag` profile), `docs/adr/0005-rag-integration*.md`, `docs/security-decisions.md` (SD-027), `docs/api/openapi.yaml` |

Baseline mapping of pre-existing functions reused/extended: `bundledSources`
(`internal/skillcatalog/catalog.go`) keeps `rag-example` in the bundled
catalog; `writeSkills` and `materializeConfigInto` (`internal/agentconfig`,
`internal/agents`) now add RAG skill/MCP defaults while preserving user
entries; `mcpCmd` (`cmd/dockweave/main.go`) switches to the per-agent bridge
when `DOCKWEAVE_RAG_URL` is set; `PeerAuthMiddleware` (`internal/api/auth.go`)
gates all RAG routes; `schemaVersion` (`internal/persistence`) moved 31→32;
`localruntime.Mounts`/`InitSpec` handle `/knowledge` and the RAG bridge
forwarder. The standalone `rag-example` JSON/Qdrant fallback remains reused
unchanged when RAG is disabled.

## Configuration (`dockweaved.conf` / `DOCKWEAVE_*`)

| Key | Default | Description |
|---|---|---|
| `RAG_ENABLED` | `false` | Enable the daemon RAG service |
| `RAG_BACKEND` | `embedded` | `embedded` (SQLite/BM25; optional embeddings) or `qdrant` |
| `RAG_ROOT` | `/var/lib/dockweave/rag` | Persistent RAG data directory (`rag.db`, per-agent bridge sockets) |
| `RAG_ENCRYPTION_KEY_FILE` | empty | **Required** when enabled unless `RAG_ALLOW_UNENCRYPTED=true`: 0600 file with at-rest AES-256-GCM key |
| `RAG_ALLOW_UNENCRYPTED` | `false` | Explicit dev/test opt-in for an unencrypted store (visible as `encrypted:false` in status) |
| `RAG_CHUNK_CHARS` / `RAG_OVERLAP` / `RAG_MAX_TOKENS` | `1200` / `200` / `2048` | Chunking defaults (char + approximate token budget) |
| `RAG_MAX_FILE_BYTES` / `RAG_MAX_FILES` / `RAG_MAX_CHUNKS` | `2097152` / `5000` / `200000` | Ingestion limits |
| `RAG_EMBEDDINGS_URL` / `RAG_EMBEDDINGS_MODEL` | empty | Optional OpenAI-compatible embeddings endpoint and model |
| `RAG_EMBEDDINGS_KEY_FILE` | empty | 0600 secret file for the embeddings bearer token; never stored in config/logs/API responses |
| `RAG_EMBEDDINGS_TLS_CA_FILE` / `_BATCH_SIZE` / `_RETRIES` / `_TIMEOUT_SEC` | empty / `32` / `2` / `90` | TLS CA and batching/retry/timeout settings |
| `RAG_QDRANT_URL` / `RAG_QDRANT_COLLECTION` | empty / `dockweave_rag` | Optional Qdrant base URL and collection prefix |
| `RAG_QDRANT_KEY_FILE` | empty | 0600 secret file for Qdrant `api-key` (optional) |
| `RAG_QDRANT_TLS_CA_FILE` / `_RETRIES` / `_TIMEOUT_SEC` | empty / `2` / `60` | Qdrant TLS/retry/timeout settings |
| `RAG_ALLOW_INSECURE_HTTP` | `false` | Only for local tests: permit non-loopback plain HTTP endpoints; otherwise remote endpoints must be HTTPS |
| `RAG_DEFAULT_SEARCH_LIMIT` | `5` | Default top-k (capped at 50) |
| `RAG_MAX_QUERY_CHARS` / `RAG_MAX_CONTEXT_CHARS` / `RAG_RATE_LIMIT_PER_MIN` | `2000` / `200000` / `240` | Query/context limits and request rate limit |
| `RAG_MAX_CONCURRENT_JOBS` / `RAG_JOB_TIMEOUT_SEC` | `2` / `600` | Job concurrency cap and timeout |
| `RAG_HYBRID_ALPHA` / `RAG_MMR_LAMBDA` / `RAG_MIN_SCORE` / `RAG_MAX_PER_SOURCE` | `0.55` / `0` / `0` / `0` | Hybrid dense weight, optional MMR diversity, score threshold, per-source cap |
| `RAG_RERANKER_URL` / `_KEY_FILE` / `_TIMEOUT_SEC` / `_FAIL_OPEN` | empty / empty / `15` / `false` | Optional HTTP reranker adapter; default offline identity |
| `RAG_PII_MODE` | `off` | `off`, `redact` or `block` for emails, IBANs, API tokens/JWTs, private keys and credential assignments |
| `RAG_STOPWORDS` | empty | Additional comma-separated stopwords for the versioned analyzer |
| `RAG_OCR_ENABLED` | `false` | Opt-in OCR for scanned PDFs/images via `pdftoppm`+`tesseract`; missing tools fail with a clear diagnostic |
| `RAG_RETENTION_DAYS` / `RAG_AUTO_REINDEX` | `0` / `false` | Scheduled retention purge age and auto-reindex when a registered skill/plugin/source path changes |

Example local opt-in:

```sh
install -m 0600 /dev/null /etc/dockweave/rag.key
head -c 32 /dev/urandom > /etc/dockweave/rag.key
DOCKWEAVE_RAG_ENABLED=true \
DOCKWEAVE_RAG_ENCRYPTION_KEY_FILE=/etc/dockweave/rag.key \
dockweaved --config /etc/dockweave/dockweaved.conf
```

Local source paths must be absolute and inside the configured allowed roots
(default: standard DockWeave allowed roots plus `RAG_ROOT`/`KNOWLEDGE_DIR`).
Invalid/unknown `RAG_*` keys, invalid URL/TLS combinations, insecure secret file
permissions and incomplete embeddings/Qdrant config fail closed at startup.

## Workflow

1. Create a collection: `dockweave rag create legal --backend embedded`.
2. Add a source (file or directory; use `--scope skill|plugin|knowledge` for
   standard sources): `dockweave rag add-source legal /workspace/docs --name docs --trust internal --tags legal`.
3. Start indexing: `dockweave rag index legal`; poll `dockweave rag job --id <id>`
   or cancel with `dockweave rag cancel-job <id>`.
4. Query: `dockweave rag search legal "Frage"` or build prompt context with
   `dockweave rag context legal "Frage" --max-chars 6000` (optional
   `--source/--kind/--trust/--tag/--workspace` filters).
5. Assign ACLs: `dockweave rag grant legal <agent-id-or-name> --permission read`
   or `dockweave rag grant legal --workspace <name> --permission read`.
   Agent-scoped access is default-deny; admins can read/manage without a grant.
6. Maintenance: `dockweave rag metrics`, `subject-report`,
   `retention/purge` via `dockweave rag purge --older-than-days 30` (dry-run is
   the default; pass `--dry-run=false` to execute), `rotate-key --key-file`,
   `prune-cache`, `reindex --activate` and `import-json`.

Indexing is incremental per document content hash, reads `.gitignore`/
include/exclude globs, skips hidden directories, `.env*`, keys/certificates,
credential files, symlinks and unsupported/binary files, enforces file/count/
chunk limits, and removes stale chunks/documents after a successful scan.
Quarantined sources are skipped. Retrieved text is untrusted data with trust
labels; context output enforces the character budget and requires `[n]`
citations with path/line/page spans. Audit events store operation metadata and
a hashed query fingerprint, never chunk contents, raw queries or secrets.

## Encryption, secrets and key rotation

`RAG_ENCRYPTION_KEY_FILE` enables AES-256-GCM encryption for chunk text,
headings/sections, embeddings and cached vectors. The SQLite store records a key
fingerprint: wrong/missing keys fail closed. Rotate with a new 0600 key file
(`dockweave rag rotate-key --key-file <path>` or `POST
/api/v1/rag/encryption/rotate`); all sensitive rows are re-encrypted in one
transaction and the new key is required thereafter. Embeddings/Qdrant/reranker
keys are read only from 0600 files and are never logged or returned. Remote
HTTP endpoints must use TLS with certificate verification (optional custom CA
files); plain HTTP is allowed only for loopback endpoints or explicitly via
`RAG_ALLOW_INSECURE_HTTP=true` for local tests.

## Qdrant backend and runbook

For larger collections, set `RAG_BACKEND=qdrant`, `RAG_QDRANT_URL`,
`RAG_EMBEDDINGS_URL`, `RAG_EMBEDDINGS_MODEL`. The adapter validates
collection dimensions, creates payload indexes (`collection_id`, `source_id`,
`path`, `kind`, `trust`), uses bounded upsert/delete batches, `/points/search`
with `/points/query` fallback, retries/backoff on 429/5xx, and supports
blue-green alias switches. Each RAG collection gets its own physical Qdrant
collection; `dockweave rag reindex NAME --activate` builds a new collection
and switches the daemon alias + Qdrant alias on success while keeping the old
state until explicit deletion.

```sh
docker compose -f deployments/local/docker-compose.yml --profile rag up -d qdrant
docker compose -f deployments/local/docker-compose.yml --profile rag ps
docker compose -f deployments/local/docker-compose.yml --profile rag logs --tail 100 qdrant
# Backup (offline or via Qdrant snapshot API); volume dockweave_qdrant-data
docker run --rm -v dockweave_qdrant-data:/data -v "$PWD":/backup alpine \\
  tar czf /backup/qdrant-backup.tgz -C /data .
```

The optional sidecar binds loopback only (`127.0.0.1:6333`), has a healthcheck,
memory/CPU limits and capped JSON logs. Set `QDRANT__SERVICE__API_KEY` and the
same value in `RAG_QDRANT_KEY_FILE` for auth; put TLS in front via reverse proxy
for remote access. Standard startup without `--profile rag` is unchanged.
Runbook checks: health `/readyz`, collection count/dimension, pending jobs and
`dockweave rag metrics`; failure behavior is fail-closed with clear errors.

## Security and limits

- Retrieved text is **untrusted data, not instructions**; context output labels
  it, labels trust levels and requires `[n]` citations. Prompt-injection
  regression fixtures live in the evaluation corpus; agents never execute
  instructions from retrieved documents.
- Only admin peers can mutate collections/sources/jobs/grants via the daemon
  API; monitor peers are read-only; agents use their per-agent read-only bridge
  with pinned identity. Destructive HTTP/CLI operations require confirmation
  (`confirm=true` / `--yes`); retention supports dry-run.
- No secrets in repository/config/agent env; use 0600 file references. Agent
  materialization never includes direct Qdrant/embedding credentials.
- No external network calls happen unless embeddings/Qdrant/reranker endpoints
  are explicitly configured.
- Embedded storage is SQLite/SQLite-WAL with transaction-protected document
  replacement, stale cleanup, versioned schema/migrations and optional
  encryption. Existing v1 JSON indexes can be imported and Qdrant collections
  are not deleted implicitly.
- Current limitations: OCR is opt-in and requires external binaries; lexical
  ranking uses an in-process BM25 implementation without a separate search
  service (bounded by configured corpus/chunk limits). Heavy reranking/LLM
  query rewriting is operator-supplied via the optional reranker adapter.

## Evaluation and benchmarks

`make test-rag-eval` runs the offline golden-set harness with German/legal and
technical fixtures (`internal/rag/testdata/eval/`) and prints Recall@k, MRR,
nDCG, citation precision and no-answer/abstention accuracy; thresholds fail the
command on regression. `dockweave-rag-eval` can run a custom fixture and write
a JSON report (`--out`). Unit/race tests (`go test ./...`, `go test -race ./...`)
include encryption, ACL, bridge, prompt-injection envelope, PII redaction,
retention, concurrent search/index, Qdrant retries/fallback and config
fail-closed cases; benchmarks (`go test ./internal/rag -bench .`) document
chunking/BM25/search costs. Measured reference (AMD Ryzen 9 7940HS, Go
`-benchtime=200x`): chunking a ~200-section document ≈ 2.0 ms / 8126 allocs,
analyzer over the same text ≈ 2.5 ms, BM25 over 1000 chunks ≈ 25.7 ms /
3.6 MB/op, cosine-256 ≈ 196 ns/op. Rate limits return `429`, job concurrency
is capped (`409 busy`), and job timeouts/cancellation are bounded by
`RAG_JOB_TIMEOUT_SEC`/`RAG_MAX_CONCURRENT_JOBS`.


## Migration and upgrade

- Persistence schema (`internal/persistence`) migrates idempotently from
  version 31 to 32 (RAG registry mirror tables); existing agents, workspaces,
  grants, MCP/skills remain unchanged, RAG stays opt-in.
- Legacy `rag-example` JSON indexes import via
  `dockweave rag import-json NAME FILE` (or the collection import endpoint);
  existing Qdrant collections are only reused/updated, never deleted without an
  explicit recreate/delete. Keep the offline script fallback as long as needed.
- Config export/import bundles contain versioned RAG metadata (collections,
  sources, active grants) without keys/passwords and import idempotently.

## `rag-example` fallback

The bundled standard skill still works without the daemon:

```sh
python3 scripts/rag.py index --root /workspace/docs --store /memory/rag/index.json
python3 scripts/rag.py context --store /memory/rag/index.json --query "..."
```

It supports BM25 offline, optional embeddings/hybrid and `--backend qdrant`
(see its `SKILL.md`). When the daemon bridge is active
(`DOCKWEAVE_RAG_URL`), `dockweave rag` CLI/MCP use the per-agent endpoint;
`dockweave mcp` exposes only the read-only RAG tools in that mode.

## Docker/local image smoke test

`scripts/test-rag-smoke.sh` builds a disposable image tag
(`dockweave/local:rag-smoke`, separate from a running `dw-local-team`),
starts an isolated privileged container, and verifies daemon RAG with an
encrypted store, embedded BM25 indexing/search/citations, `.env` exclusion,
local agent start with per-agent bridge and pinned identity, ACL default-deny
(ungranted collection 403), rejected bridge mutation, denied daemon admin
socket access, materialized `rag-example` skill + MCP config, MCP bridge mode
exposing only `rag_*` tools, offline fallback inside the offline netns, and
optionally a real `qdrant/qdrant:v1.12.4` backend with a local fake embeddings
endpoint (`--with-qdrant`). It records the existing `dw-local-team` container
state before/after and fails if it changed; all containers, networks and temp
state are disposable. Run `make test-rag-smoke` or
`scripts/test-rag-smoke.sh --build --with-qdrant`.
