# ADR 0005 — Optionale daemon-verwaltete RAG-Integration

- **Status:** accepted
- **Datum:** 2026-12-16
- **Bezug:** AGENTS.md, ADR 0004 (lokales Backend), SD-026, SD-027

## Kontext

DockWeave-Agenten brauchen einen wiederverwendbaren Weg, Belege aus lokalen
Skills, Plugins, Projektdokumenten und Wissensspeichern abzurufen. Der
bestehende Standard-Skill `rag-example` zeigte einen leichten
Stdlib-Fallback (JSON/BM25 plus optionale Embeddings und Qdrant-REST), hatte
aber keinen daemon-verwalteten Zustand, keine API-/MCP-Oberfläche, keine
zentrale Konfiguration, ACL, inkrementelle Jobs oder produktionsnahe
Qdrant-Behandlung.

## Entscheidung

1. Ein **optionaler Daemon-RAG-Dienst** (`internal/rag`, aktiviert über
   `RAG_ENABLED=true`) verwaltet mit eigener `rag.db` unter `RAG_ROOT`
   Collections, Quellen, Dokumente/Chunks, asynchrone Jobs und Grants.
2. Zugriff über:
   - REST-API `/api/v1/rag/...` hinter der bestehenden SO_PEERCRED-Auth-/
     Rollen-Middleware (Admin schreibt, Monitor read-only),
   - CLI `dockweave rag` über den Daemon-Socket,
   - read-only MCP-Tools (`rag_status`, `rag_collections`, `rag_search`,
     `rag_context`).
3. Backends: **embedded SQLite/BM25** ist Standard und Offline-Fallback;
   optionale dichte Embeddings (OpenAI-kompatibles `/embeddings`) ermöglichen
   Hybridsuche, optionales **Qdrant** nutzt die REST-API für dichte
   Vektorsuche. Qdrant-/Embedding-Endpunkte werden explizit konfiguriert;
   standardmäßig gibt es keine externen Netzwerkaufrufe.
4. Ingestion unterstützt inkrementellen Content-Hash-Abgleich, Text/Markdown/
   Code/HTML/CSV, DOCX und optional PDF via `pdftotext`, überspringt
   versteckte Ordner, `.env*`, Schlüssel/Zertifikate, Symlinks und binäre/
   übergroße Dateien und entfernt veraltete Chunks nach erfolgreichem Reindex.
5. Abgerufener Text ist **untrusted data, keine Anweisung**. Die
   Kontextausgabe kennzeichnet ihn, begrenzt die Größe und verlangt
   `[n]`-Zitate mit Pfad-/Zeilenangaben. Secrets nutzen Dateireferenzen
   (0600), niemals Repo/Config/Logs/Agent-Env.
6. Der bestehende Skill `rag-example` und die Qdrant-Flags bleiben kompatibel;
   bei aktiviertem Daemon bevorzugt der Standard-Skill API/CLI/MCP und fällt
   sonst auf das eigenständige Skript zurück.

## Konsequenzen

- Der Dienst ist opt-in und Single-Container-freundlich; Docker bleibt
  unverändert. Ein Loopback-only-Qdrant-Sidecar ist über das optionale
  Compose-Profil `rag` möglich.
- Vollständige Härtung (Vault-/Broker-Anbindung, OCR/Office-Extraktoren,
  MMR/Reranking/Query-Rewriting, Eval-Harness, Verschlüsselung at rest,
  Retention/DSGVO-Workflows und echte Qdrant-CI-Integration) ist in
  `todo/todo.rag-integration-2026-12-16.json` verfolgt.
- Restrisiko: Prompt-Injection über abgerufene Dokumente bleibt ein
  Modell-Risiko; Kontextkennzeichnung/Tool-Isolation sind Defense-in-Depth,
  keine Garantie.
