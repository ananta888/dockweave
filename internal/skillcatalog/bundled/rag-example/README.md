# RAG example (standard skill)

A small, dependency-free RAG example for all DockWeave agents. The bundled
`SKILL.md` documents the workflow; `scripts/rag.py` implements:

- local indexing of text/Markdown/code directories into chunked JSON
- BM25 retrieval (works offline, no model/endpoint required)
- optional hybrid/vector retrieval with an explicitly configured
  OpenAI-compatible `/embeddings` endpoint
- optional Qdrant HTTP backend (`--backend qdrant`, Qdrant REST API, dense
  embeddings required; local JSON remains the default/fallback)
- `context` output with source paths and line ranges for citations
- safe defaults: skips hidden dirs, `node_modules`, `.git`, `.env*`, key files
  and binary/large files; no network calls unless embeddings are configured

Example:

```sh
python3 scripts/rag.py index --root examples/sample-docs --store /tmp/rag.json
python3 scripts/rag.py context --store /tmp/rag.json --query "Sonderurlaub Pflege"
```

The agent generates the answer from the returned context and cites `[n]`.
See `SKILL.md` for the full usage and security notes.
