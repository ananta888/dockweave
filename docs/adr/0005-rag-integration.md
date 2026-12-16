# ADR 0005 — Optional daemon-managed RAG integration

- **Status:** accepted
- **Date:** 2026-12-16
- **Related:** AGENTS.md, ADR 0004 (local execution backend), SD-026, SD-027

## Context

DockWeave agents need a reusable way to retrieve evidence from local skills,
plugins, project docs and knowledge stores. The existing `rag-example` standard
skill demonstrated a lightweight stdlib fallback (JSON/BM25 plus optional
embeddings and Qdrant REST), but had no daemon-managed state, API/MCP surface,
central configuration, ACL, incremental jobs or production Qdrant handling.

## Decision

1. Add an **optional daemon RAG service** (`internal/rag`, enabled by
   `RAG_ENABLED=true`) with its own `rag.db` under `RAG_ROOT`. It owns
   collections, sources, documents/chunks, async jobs and grants.
2. Expose it through:
   - REST API `/api/v1/rag/...` behind the existing SO_PEERCRED auth/role
     middleware (admin mutations; monitor read-only),
   - `dockweave rag` CLI over the daemon socket,
   - read-only MCP tools (`rag_status`, `rag_collections`, `rag_search`,
     `rag_context`).
3. Backends: **embedded SQLite/BM25** is the default and offline fallback;
   optional dense embeddings (OpenAI-compatible `/embeddings`) enable hybrid
   search, and optional **Qdrant** uses its REST API for dense vector search.
   Qdrant/embedding endpoints are explicitly configured; no external network
   call happens by default.
4. Ingestion supports incremental content-hash sync, text/Markdown/code/HTML/
   CSV, DOCX and optional `pdftotext` PDF extraction, skips hidden dirs,
   `.env*`, keys/certificates, symlinks and binary/oversized files, and
   removes stale chunks on successful reindex.
5. Retrieved text is **untrusted data, not instructions**. Context output labels
   it, enforces size limits and requires `[n]` citations with path/line spans.
   Secrets use file references (0600), never repo/config/logs/agent env.
6. Existing `rag-example` skill and Qdrant flags remain compatible; the
   standard skill prefers the daemon API/CLI/MCP when enabled and falls back to
   its standalone script otherwise.

## Alternatives considered

- **Per-agent standalone JSON index only** (`rag-example` script): no shared
  ACL, no daemon-managed incremental jobs, no central audit/cache, hard to
  encrypt or migrate consistently. Kept as offline fallback.
- **External hosted RAG/vector SaaS by default**: violates offline/no-provider
  constraint and data-protection expectations for local/legal documents.
- **Direct agent access to Qdrant/embedding endpoints**: exposes admin
  credentials to untrusted agent processes. Rejected in favour of the
  per-agent read-only daemon bridge and pinned identity.
- **Separate search server (Elastic/OpenSearch)**: heavier operationally and
  unnecessary for the single-host embedded default; SQLite+BM25 hybrid covers
  local scale and Qdrant is optional for growth.

## Non-goals

- No mandatory external LLM/embedding provider; no automatic cloud egress.
- No general-purpose agent memory indexing: only explicitly registered sources
  are read; `/memory` and agent-private stores are never auto-indexed.
- No silent migration/deletion of existing v1 JSON indexes or Qdrant
  collections; imports/reindexes require explicit operator action.

## Migration path

1. Existing `rag-example` JSON indexes remain usable offline and can be
   imported explicitly (`import-json`/API). Existing Qdrant collections are
   reused or rebuilt via explicit reindex; no implicit deletion.
2. Existing installations opt in by setting `RAG_ENABLED=true` plus an
   `RAG_ENCRYPTION_KEY_FILE` (or explicit dev opt-in); persistence migrates
   idempotently from schema 31 to 32 without changing agents/workspaces/grants.
3. When enabled, standard skill/MCP defaults are registered for all agent
   types and backfilled into existing agents without overwriting existing
   entries; per-agent bridge sockets are created at agent start.
4. Rolling back to disabled is non-destructive: disable RAG, agents lose the
   bridge env at next start and continue with the offline skill fallback; the
   RAG store under `RAG_ROOT` can be backed up or removed separately.

## Consequences

- The service is opt-in and single-container friendly; Docker remains
  unchanged. Operators can add a loopback-only Qdrant sidecar via the optional
  Compose profile `rag`.
- Full advanced hardening (credential vault/broker integration, OCR/Office
  extractors, MMR/reranking/query rewriting, evaluation harness, encryption at
  rest, retention/DSGVO workflows and real-Qdrant CI integration) is tracked in
  `todo/todo.rag-integration-2026-12-16.json`.
- Remaining risk: LLM prompt injection from retrieved documents remains a
  model-level risk; context labeling/tool isolation are defence in depth, not
  a guarantee.
