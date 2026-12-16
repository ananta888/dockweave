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
