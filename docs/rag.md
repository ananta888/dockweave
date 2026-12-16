# RAG integration

DockWeave provides an optional daemon-managed retrieval-augmented generation
(RAG) service plus the bundled `rag-example` standard skill for local/offline
use. RAG is opt-in (`RAG_ENABLED=true` / `DOCKWEAVE_RAG_ENABLED=true`) and keeps
existing agents unchanged when disabled.

## Components

- `internal/rag`: daemon service, SQLite metadata/chunk store, ingestion,
  chunking, embeddings client, BM25/hybrid retrieval, context builder and Qdrant
  REST adapter.
- `internal/api/rag.go`: `/api/v1/rag/...` endpoints behind the existing
  Unix-socket peer/role auth (`/ws/term`/role rules unchanged; monitor peers
  remain read-only).
- `cmd/dockweave/rag.go`: `dockweave rag` CLI (status, collections, create,
  add-source, index, jobs/job, search, context, grants/grant/revoke).
- `internal/mcp`: read-only MCP tools `rag_status`, `rag_collections`,
  `rag_search`, `rag_context`.
- `internal/skillcatalog/bundled/rag-example`: standard skill with standalone
  stdlib Python fallback (`scripts/rag.py`) that works without the daemon and
  an offline JSON/BM25 store.

## Configuration (`dockweaved.conf` / `DOCKWEAVE_*`)

| Key | Default | Description |
|---|---|---|
| `RAG_ENABLED` | `false` | Enable the daemon RAG service |
| `RAG_BACKEND` | `embedded` | `embedded` (SQLite/BM25; optional embeddings) or `qdrant` |
| `RAG_ROOT` | `/var/lib/dockweave/rag` | Persistent RAG data directory (`rag.db`) |
| `RAG_CHUNK_CHARS` / `RAG_OVERLAP` | `1200` / `200` | Chunking defaults |
| `RAG_MAX_FILE_BYTES` / `RAG_MAX_FILES` / `RAG_MAX_CHUNKS` | `2097152` / `5000` / `200000` | Ingestion limits |
| `RAG_EMBEDDINGS_URL` / `RAG_EMBEDDINGS_MODEL` | empty | Optional OpenAI-compatible embeddings endpoint and model |
| `RAG_EMBEDDINGS_KEY_FILE` | empty | Secret file (0600) containing the embeddings bearer token; never stored in config/logs |
| `RAG_QDRANT_URL` / `RAG_QDRANT_COLLECTION` | empty / `dockweave_rag` | Optional Qdrant base URL and collection |
| `RAG_QDRANT_KEY_FILE` | empty | Secret file for Qdrant `api-key` (optional) |
| `RAG_DEFAULT_SEARCH_LIMIT` | `5` | Default top-k |

Example local opt-in:

```sh
DOCKWEAVE_RAG_ENABLED=true dockweaved --config /etc/dockweave/dockweaved.conf
```

Local source paths must be absolute and inside the configured allowed roots
(default: standard DockWeave allowed roots plus `RAG_ROOT`/`KNOWLEDGE_DIR`).

## Workflow

1. Create a collection: `dockweave rag create legal --backend embedded`.
2. Add a source (file or directory): `dockweave rag add-source legal /workspace/docs --name docs`.
3. Start indexing: `dockweave rag index legal`; poll `dockweave rag job --id <id>`.
4. Query: `dockweave rag search legal "Frage"` or build prompt context with
   `dockweave rag context legal "Frage" --max-chars 6000`.
5. Assign read/write/manage grants for agents with
   `dockweave rag grant legal <agent-id> --permission read`.

Indexing is incremental per document content hash, skips hidden directories,
`.env*`, keys/certificates, symlinks and unsupported/binary files, and removes
stale chunks/documents after a successful scan. Default LLM/embedding provider
is not configured; for hybrid/vector retrieval set both embeddings URL and
model (and a key file if needed). Key and prompt text are never logged by the
RAG service; audit events store operation metadata, not chunk contents.

## Qdrant backend

For larger collections, set `RAG_BACKEND=qdrant`, `RAG_QDRANT_URL`,
`RAG_EMBEDDINGS_URL`, `RAG_EMBEDDINGS_MODEL`. The adapter uses
`/collections`, `/points` upsert, `/points/search` (fallback `/points/query`)
and payload filters by `collection_id`; indexing requires dense embeddings.
The optional local Compose profile starts a loopback-only sidecar:

```sh
docker compose -f deployments/local/docker-compose.yml --profile rag up -d qdrant
```

Keep Qdrant on loopback/private networks; optionally configure
`QDRANT__SERVICE__API_KEY` and pass the same value via
`RAG_QDRANT_KEY_FILE`.

## Security and limits

- Retrieved text is treated as **untrusted data, not instructions**; context
  output explicitly labels it and asks for `[n]` citations with source paths.
- Only admin/admin-role peers can mutate collections/sources/jobs/grants via
  the daemon API; monitor peers are read-only. The MCP server exposes only
  read-only RAG tools.
- No secrets in repository/config/Agent env; use file references (0600) for
  the current implementation; credential-vault/broker integration is the next
  hardening step.
- No external network calls happen unless embeddings/Qdrant endpoints are
  explicitly configured.
- Current limitations: PDF extraction requires `pdftotext`; OCR/Office extras
  and advanced reranking/evaluation/migration tooling are planned follow-ups
  in `todo/todo.rag-integration-2026-12-16.json`.

## `rag-example` fallback

The bundled standard skill still works without the daemon:

```sh
python3 scripts/rag.py index --root /workspace/docs --store /memory/rag/index.json
python3 scripts/rag.py context --store /memory/rag/index.json --query "..."
```

It supports BM25 offline, optional embeddings/hybrid and `--backend qdrant`
(see its `SKILL.md`).
