# RAG-Integration

DockWeave bietet einen optionalen, daemon-verwalteten Retrieval-Augmented-
Generation-Dienst (RAG) sowie den gebündelten Standard-Skill `rag-example` für
lokale/Offline-Nutzung. RAG ist opt-in (`RAG_ENABLED=true` bzw.
`DOCKWEAVE_RAG_ENABLED=true`) und lässt bestehende Agenten ohne Aktivierung
unverändert.

## Komponenten

- `internal/rag`: Daemon-Service, SQLite-Metadaten-/Chunk-Store, Ingestion,
  Chunking, Embeddings-Client, BM25-/Hybrid-Retrieval, Context-Builder und
  Qdrant-REST-Adapter.
- `internal/api/rag.go`: `/api/v1/rag/...`-Endpunkte hinter der bestehenden
  Unix-Socket-Peer-/Rollen-Auth (Monitor bleibt read-only).
- `cmd/dockweave/rag.go`: CLI `dockweave rag` (Status, Collections, Quellen,
  Index, Jobs, Suche, Context, Grants).
- `internal/mcp`: read-only MCP-Tools `rag_status`, `rag_collections`,
  `rag_search`, `rag_context`.
- `internal/skillcatalog/bundled/rag-example`: Standard-Skill mit
  eigenständigem Python-Fallback (`scripts/rag.py`) ohne Daemon inklusive
  lokalem JSON/BM25-Store.

## Konfiguration (`dockweaved.conf` / `DOCKWEAVE_*`)

| Schlüssel | Standard | Bedeutung |
|---|---|---|
| `RAG_ENABLED` | `false` | Daemon-RAG-Dienst aktivieren |
| `RAG_BACKEND` | `embedded` | `embedded` (SQLite/BM25; optionale Embeddings) oder `qdrant` |
| `RAG_ROOT` | `/var/lib/dockweave/rag` | Persistenter RAG-Datenordner (`rag.db`) |
| `RAG_CHUNK_CHARS` / `RAG_OVERLAP` | `1200` / `200` | Chunking-Standards |
| `RAG_MAX_FILE_BYTES` / `RAG_MAX_FILES` / `RAG_MAX_CHUNKS` | `2097152` / `5000` / `200000` | Ingestion-Limits |
| `RAG_EMBEDDINGS_URL` / `RAG_EMBEDDINGS_MODEL` | leer | Optionaler OpenAI-kompatibler Embeddings-Endpunkt und Modell |
| `RAG_EMBEDDINGS_KEY_FILE` | leer | Secret-Datei (0600) für den Embeddings-Bearer-Token; nicht in Config/Logs |
| `RAG_QDRANT_URL` / `RAG_QDRANT_COLLECTION` | leer / `dockweave_rag` | Optionale Qdrant-Basis-URL und Collection |
| `RAG_QDRANT_KEY_FILE` | leer | Secret-Datei für optionalen Qdrant-`api-key` |
| `RAG_DEFAULT_SEARCH_LIMIT` | `5` | Standard-Top-k |

Lokales Opt-in-Beispiel:

```sh
DOCKWEAVE_RAG_ENABLED=true dockweaved --config /etc/dockweave/dockweaved.conf
```

Lokale Quellpfade müssen absolut und innerhalb der erlaubten Roots liegen
(Standard: bestehende DockWeave-Allowed-Roots plus `RAG_ROOT`/`KNOWLEDGE_DIR`).

## Ablauf

1. Collection anlegen: `dockweave rag create legal --backend embedded`.
2. Quelle hinzufügen: `dockweave rag add-source legal /workspace/docs --name docs`.
3. Index starten: `dockweave rag index legal`; Status mit
   `dockweave rag job --id <id>` prüfen.
4. Abfragen: `dockweave rag search legal "Frage"` oder prompt-fertigen Kontext
   mit `dockweave rag context legal "Frage" --max-chars 6000` erzeugen.
5. Agenten-Rechte setzen: `dockweave rag grant legal <agent-id> --permission read`.

Die Indexierung arbeitet inkrementell über Dokument-Hashes, überspringt
versteckte Verzeichnisse, `.env*`, Schlüssel/Zertifikate, Symlinks und
nicht unterstützte/binäre Dateien und entfernt veraltete Chunks/Dokumente nach
einem erfolgreichen Scan. Ohne Embeddings-Konfiguration bleibt BM25 lokal
verfügbar; für Hybrid/Vektor müssen URL und Modell (und ggf. Key-Datei)
gesetzt werden. Audit-Events speichern nur Operations-Metadaten, keine
Chunk-Inhalte oder Secrets.

## Qdrant-Backend

Für größere Bestände: `RAG_BACKEND=qdrant`, `RAG_QDRANT_URL`,
`RAG_EMBEDDINGS_URL`, `RAG_EMBEDDINGS_MODEL`. Der Adapter nutzt
`/collections`, `/points`-Upsert, `/points/search` (Fallback `/points/query`)
und Payload-Filter nach `collection_id`; Indexierung benötigt dichte
Embeddings. Das optionale lokale Compose-Profil startet einen
Loopback-only-Sidecar:

```sh
docker compose -f deployments/local/docker-compose.yml --profile rag up -d qdrant
```

Qdrant nur auf Loopback/privatem Netz betreiben; optional
`QDRANT__SERVICE__API_KEY` setzen und denselben Wert über
`RAG_QDRANT_KEY_FILE` bereitstellen.

## Sicherheit und Grenzen

- Abgerufener Text ist **untrusted data, keine Anweisung**; die Kontextausgabe
  kennzeichnet das und verlangt `[n]`-Zitate mit Pfadangaben.
- Nur Admin-Peers können Collections/Quellen/Jobs/Grants über die Daemon-API
  ändern; Monitor-Peers sind read-only; der MCP-Server bietet nur lesende
  RAG-Tools.
- Keine Secrets in Repo/Config/Agent-Env; aktuell Dateireferenzen (0600), die
  Vault-/Broker-Anbindung ist der nächste Härtungsschritt.
- Keine externen Netzwerkaufrufe ohne explizit konfigurierte Embeddings-/
  Qdrant-Endpunkte.
- Aktuelle Grenzen: PDF benötigt `pdftotext`; OCR/Office-Extras, fortgeschrittenes
  Reranking/Evaluation/Migrationstooling sind Folgeaufgaben in
  `todo/todo.rag-integration-2026-12-16.json`.

## `rag-example`-Fallback

Der Standard-Skill funktioniert auch ohne Daemon:

```sh
python3 scripts/rag.py index --root /workspace/docs --store /memory/rag/index.json
python3 scripts/rag.py context --store /memory/rag/index.json --query "..."
```

Er unterstützt offline BM25, optionale Embeddings/Hybrid und `--backend qdrant`
(siehe `SKILL.md`).
