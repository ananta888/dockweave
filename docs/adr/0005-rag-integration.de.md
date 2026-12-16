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

## Alternativen

- **Nur per-Agent-JSON-Index** (`rag-example`-Skript): keine gemeinsamen ACLs,
  keine daemon-verwalteten inkrementellen Jobs, kein zentrales Audit/Cache,
  schwer konsistent zu verschlüsseln/migrieren. Bleibt Offline-Fallback.
- **Externer Hosted-RAG-/Vector-SaaS als Standard**: widerspricht Offline-/
  Kein-Provider-Vorgabe und Datenschutz für lokale/rechtliche Dokumente.
- **Direkter Agenten-Zugriff auf Qdrant-/Embedding-Endpunkte**: gibt
  Admin-Credentials an untrusted Agenten. Abgelehnt zugunsten der per-Agent
  lesenden Daemon-Bridge mit gepinnter Identität.
- **Separater Suchserver (Elastic/OpenSearch)**: betrieblich schwerer und für
  den eingebetteten Single-Host-Standard unnötig; SQLite+BM25/Hybrid deckt
  lokale Größen ab, Qdrant ist optional für Wachstum.

## Nicht-Ziele

- Kein Pflicht-Provider für LLM/Embeddings, kein automatischer Cloud-Egress.
- Keine automatische Indexierung von Agenten-Memory: nur explizit registrierte
  Quellen werden gelesen; `/memory` und private Agenten-Stores nie automatisch.
- Keine stille Migration/Löschung bestehender v1-JSON-Indizes oder Qdrant-
  Collections; Import/Reindex erfordert explizite Operator-Aktion.

## Migrationspfad

1. Bestehende `rag-example`-JSON-Indizes bleiben offline nutzbar und können
   explizit importiert werden (`import-json`/API). Bestehende Qdrant-Collections
   werden wiederverwendet oder per explizitem Reindex neu gebaut; keine
   implizite Löschung.
2. Bestehende Installationen aktivieren per `RAG_ENABLED=true` plus
   `RAG_ENCRYPTION_KEY_FILE` (oder explizites Dev-Opt-in); Persistenz migriert
   idempotent von Schema 31 auf 32 ohne Agenten/Workspaces/Grants zu ändern.
3. Bei Aktivierung werden Standard-Skill/MCP-Defaults für alle Agententypen
   registriert und in Bestandsagenten ergänzt, ohne bestehende Einträge zu
   überschreiben; per-Agent-Bridge-Sockets entstehen beim Agentenstart.
4. Rollback auf deaktiviert ist nicht-destruktiv: RAG deaktivieren, Agenten
   verlieren die Bridge-Env beim nächsten Start und nutzen den Offline-Skill-
   Fallback; der RAG-Store unter `RAG_ROOT` bleibt separat sicherbar/entfernbar.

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
