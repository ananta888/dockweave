# RAG-Integration

DockWeave bietet einen optionalen, daemon-verwalteten Retrieval-Augmented-
Generation-Dienst (RAG) sowie den gebündelten Standard-Skill `rag-example` für
lokale/Offline-Nutzung. RAG ist opt-in (`RAG_ENABLED=true` bzw.
`DOCKWEAVE_RAG_ENABLED=true`) und lässt bestehende Agenten ohne Aktivierung
unverändert.

## Komponenten

- `internal/rag`: Daemon-Service, verschlüsselter SQLite-Metadaten-/Chunk-Store,
  Ingestion, struktur-/tokenbewusstes Chunking, Embeddings-Client,
  BM25-/Hybrid-Retrieval, Reranker/MMR, Context-Builder und Qdrant-REST-Adapter.
- `internal/api/rag.go`: `/api/v1/rag/...`-Endpunkte hinter der bestehenden
  Unix-Socket-Peer-/Rollen-Auth (Monitor bleibt read-only, Admin-Mutationen
  benötigen Admin-Rolle).
- `cmd/dockweave/rag.go`: CLI `dockweave rag` (Status, Collections, Quellen,
  Dokumente, Index/Reindex, Jobs/Cancel, Suche/Context, Grants, Retention-
  Purge/Subject-Report, Key-Rotation, Cache-Pruning, Legacy-JSON-Import).
- `internal/mcp`: read-only MCP-Tools `rag_status`, `rag_collections`,
  `rag_search`, `rag_context`. Über die Agenten-Bridge bietet der MCP-Server
  ausschließlich diese lesenden RAG-Tools an.
- `internal/rag/bridge.go`: pro Agent ein eigener read-only Unix-Socket-
  HTTP-Bridge mit festgeschriebener Agenten-Identität. Lokale Agenten erreichen
  ihn über einen Loopback-Forwarder im eigenen Netns; Docker-Agenten erhalten
  nur ihr eigenes Bridge-Verzeichnis read-only unter `/run/dockweave/rag`.
  Kein Agent erhält den Daemon-Admin-Socket oder direkte Qdrant-/Embedding-
  Zugangsdaten.
- `internal/skillcatalog/bundled/rag-example`: Standard-Skill mit
  eigenständigem Python-Fallback (`scripts/rag.py`) ohne Daemon inklusive
  lokalem JSON/BM25-Store. Bei aktiviertem RAG werden Skill und lesender
  DockWeave-MCP-Server als Standard für alle Agententypen (`opencode`,
  `claude`, `codex`, `hermes`, `gemini`, `antigravity`, `custom`) materialisiert,
  ohne bestehende per-Agent-/Type-Einträge zu überschreiben.
- UI: `ui/web/src/app/components/rag.component.ts` mit Status, Quellen, Jobs,
  Suche/Context und ACL-Grants; read-only Rollen sehen keine Schreib-Buttons.

## Quellcode-Mapping

| Ziel | Integrationspunkte |
|---|---|
| Daemon-Konfiguration | `internal/config/config.go` (`Config`, `Default`, `applyPairs`, `validateRAG`, `validateRAGKeys`) und Tests |
| Datenmodell / Store | `internal/model/rag.go`, `internal/rag/store.go` (AES-256-GCM, Key-Rotation, SQLite-Schema, Grants, Aliase, Embedding-Cache) |
| Persistenz-Migration | `internal/persistence/persistence.go` (`schemaVersion = 32`, RAG-Registry-Spiegeltabellen) |
| Service / Jobs | `internal/rag/service.go` (`NewService`, `StartIndexJob`, `runIndexJob`, `SearchWithOptions`, `ContextWithOptions`, ACL, Retention, Reindex, Import) |
| API | `internal/api/api.go` Routen + `internal/api/rag.go`, `internal/api/auth.go` |
| CLI / MCP | `cmd/dockweave/rag.go`, `cmd/dockweave/main.go` (`mcp` über `DOCKWEAVE_RAG_URL`), `internal/mcp/mcp.go` |
| Agenten-Konfiguration / Skills | `internal/agentconfig/agentconfig.go` (Managed-Manifest-Merge bewahrt Nutzer-MCPs), `internal/agents/agents.go` (`EnsureRAGDefaults`), `internal/skillcatalog/bundled/rag-example/` |
| Lokale Runtime / Mounts | `internal/localruntime/spec.go`, `init.go` (RAG-Forwarder), `internal/agents/local.go` (`/knowledge`, RAG-Env/Bridge), `internal/dockerclient/dockerclient.go` (Bridge-Verzeichnis + `/knowledge`) |
| Ingestion / Extraktion | `internal/rag/chunk.go` (Unicode-/Deutsch-Analyzer, Rechts-/Code-Tokens, Token-/Zeichenbudget), `extract.go` (Text/Markdown/Code/HTML/CSV/DOCX/XLSX/PPTX/PDF, optional OCR), `redact.go`, `embed.go`, `qdrant.go` |
| Evaluation | `internal/rag/eval.go`, `internal/rag/testdata/eval/`, `cmd/dockweave-rag-eval` |
| Betrieb / Doku | `deployments/local/docker-compose.yml` (`rag`-Profil), `docs/adr/0005-rag-integration*.md`, `docs/security-decisions.md` (SD-027), `docs/api/openapi.yaml` |

Bestands-Mapping der wiederverwendeten/erweiterten Funktionen: `bundledSources`
(`internal/skillcatalog/catalog.go`) hält `rag-example` im Bundled-Katalog;
`writeSkills` und `materializeConfigInto` (`internal/agentconfig`,
`internal/agents`) ergänzen RAG-Skill/MCP-Defaults und bewahren Nutzer-Einträge;
`mcpCmd` (`cmd/dockweave/main.go`) wechselt bei `DOCKWEAVE_RAG_URL` auf die
per-Agent-Bridge; `PeerAuthMiddleware` (`internal/api/auth.go`) schützt alle
RAG-Routen; `schemaVersion` (`internal/persistence`) stieg von 31 auf 32;
`localruntime.Mounts`/`InitSpec` behandeln `/knowledge` und den RAG-Bridge-
Forwarder. Der eigenständige `rag-example`-JSON/Qdrant-Fallback bleibt bei
deaktiviertem RAG unverändert nutzbar.

## Konfiguration (`dockweaved.conf` / `DOCKWEAVE_*`)

| Schlüssel | Standard | Bedeutung |
|---|---|---|
| `RAG_ENABLED` | `false` | Daemon-RAG-Dienst aktivieren |
| `RAG_BACKEND` | `embedded` | `embedded` (SQLite/BM25; optionale Embeddings) oder `qdrant` |
| `RAG_ROOT` | `/var/lib/dockweave/rag` | Persistenter RAG-Datenordner (`rag.db`, Bridge-Sockets) |
| `RAG_ENCRYPTION_KEY_FILE` | leer | **Erforderlich** bei Aktivierung außer `RAG_ALLOW_UNENCRYPTED=true`: 0600-Datei mit AES-256-GCM-Schlüssel |
| `RAG_ALLOW_UNENCRYPTED` | `false` | Explizites Dev-/Test-Opt-in für unverschlüsselten Store (Status `encrypted:false`) |
| `RAG_CHUNK_CHARS` / `RAG_OVERLAP` / `RAG_MAX_TOKENS` | `1200` / `200` / `2048` | Chunking-Standards (Zeichen- und Tokenbudget) |
| `RAG_MAX_FILE_BYTES` / `RAG_MAX_FILES` / `RAG_MAX_CHUNKS` | `2097152` / `5000` / `200000` | Ingestion-Limits |
| `RAG_EMBEDDINGS_URL` / `RAG_EMBEDDINGS_MODEL` | leer | Optionaler OpenAI-kompatibler Embeddings-Endpunkt und Modell |
| `RAG_EMBEDDINGS_KEY_FILE` | leer | 0600-Secret-Datei für Bearer-Token; nie in Config/Logs/API-Antworten |
| `RAG_EMBEDDINGS_TLS_CA_FILE` / `_BATCH_SIZE` / `_RETRIES` / `_TIMEOUT_SEC` | leer / `32` / `2` / `90` | TLS-CA, Batching, Retries, Timeout |
| `RAG_QDRANT_URL` / `RAG_QDRANT_COLLECTION` | leer / `dockweave_rag` | Optionale Qdrant-Basis-URL und Collection-Präfix |
| `RAG_QDRANT_KEY_FILE` | leer | 0600-Secret-Datei für Qdrant-`api-key` |
| `RAG_QDRANT_TLS_CA_FILE` / `_RETRIES` / `_TIMEOUT_SEC` | leer / `2` / `60` | Qdrant TLS/Retries/Timeout |
| `RAG_ALLOW_INSECURE_HTTP` | `false` | Nur für lokale Tests: erlaubt HTTP zu Nicht-Loopback; sonst HTTPS Pflicht |
| `RAG_DEFAULT_SEARCH_LIMIT` | `5` | Standard-Top-k (max. 50) |
| `RAG_MAX_QUERY_CHARS` / `RAG_MAX_CONTEXT_CHARS` / `RAG_RATE_LIMIT_PER_MIN` | `2000` / `200000` / `240` | Query-/Context-Limits und Request-Rate-Limit |
| `RAG_MAX_CONCURRENT_JOBS` / `RAG_JOB_TIMEOUT_SEC` | `2` / `600` | Job-Parallelität und Timeout |
| `RAG_HYBRID_ALPHA` / `RAG_MMR_LAMBDA` / `RAG_MIN_SCORE` / `RAG_MAX_PER_SOURCE` | `0.55` / `0` / `0` / `0` | Hybrid-Gewicht, optionales MMR, Score-Schwelle, Quellen-Cap |
| `RAG_RERANKER_URL` / `_KEY_FILE` / `_TIMEOUT_SEC` / `_FAIL_OPEN` | leer / leer / `15` / `false` | Optionaler HTTP-Reranker; Standard offline Identity |
| `RAG_PII_MODE` | `off` | `off`, `redact` oder `block` für E-Mails, IBAN, API-Tokens/JWTs, Private Keys, Credential-Zuweisungen |
| `RAG_STOPWORDS` | leer | Zusätzliche Stopwörter (kommagetrennt) für den versionierten Analyzer |
| `RAG_OCR_ENABLED` | `false` | Opt-in-OCR für gescannte PDFs/Bilder via `pdftoppm`+`tesseract`; fehlende Tools klare Diagnose |
| `RAG_RETENTION_DAYS` / `RAG_AUTO_REINDEX` | `0` / `false` | Geplante Retention-Tage und Auto-Reindex bei Skill-/Plugin-/Quellenänderung |

Beispiel lokales Opt-in:

```sh
install -m 0600 /dev/null /etc/dockweave/rag.key
head -c 32 /dev/urandom > /etc/dockweave/rag.key
DOCKWEAVE_RAG_ENABLED=true \
DOCKWEAVE_RAG_ENCRYPTION_KEY_FILE=/etc/dockweave/rag.key \
dockweaved --config /etc/dockweave/dockweaved.conf
```

Lokale Quellpfade müssen absolut und innerhalb der erlaubten Roots liegen
(Standard: DockWeave-Allowed-Roots plus `RAG_ROOT`/`KNOWLEDGE_DIR`). Unbekannte
`RAG_*`-Keys, ungültige URL-/TLS-Kombinationen, unsichere Secret-Rechte und
unvollständige Embeddings-/Qdrant-Konfiguration schlagen fail-closed fehl.

## Ablauf

1. Collection anlegen: `dockweave rag create legal --backend embedded`.
2. Quelle hinzufügen (Datei/Ordner; `--scope skill|plugin|knowledge` für
   Standardquellen): `dockweave rag add-source legal /workspace/docs --name docs --trust internal --tags legal`.
3. Index starten: `dockweave rag index legal`; Status mit
   `dockweave rag job --id <id>`, Abbruch mit
   `dockweave rag cancel-job <id>`.
4. Suche/Context: `dockweave rag search legal "Frage"` bzw.
   `dockweave rag context legal "Frage" --max-chars 6000` (Filter
   `--source/--kind/--trust/--tag/--workspace`).
5. Agenten-Rechte: `dockweave rag grant legal <agent-id-oder-name> --permission read`
   oder `dockweave rag grant legal --workspace <name> --permission read`.
   Agentenbezug ist default-deny; Admins dürfen ohne Grant lesen/verwalten.
6. Wartung: `metrics`, `subject-report`, `purge --older-than-days 30`
   (Dry-Run ist Standard; `--dry-run=false` löscht), `rotate-key --key-file`,
   `prune-cache`, `reindex --activate`, `import-json`.

Die Indexierung arbeitet inkrementell über Dokument-Hashes, berücksichtigt
`.gitignore`/Include-/Exclude-Globs, überspringt versteckte Ordner, `.env*`,
Schlüssel/Zertifikate, Credential-Dateien, Symlinks und nicht unterstützte/
binäre Dateien, setzt Limits und entfernt veraltete Chunks/Dokumente nach
erfolgreichem Scan. Quarantänisierte Quellen werden übersprungen. Abgerufener
Text ist untrusted data mit Trust-Kennzeichnung; die Kontextausgabe erzwingt
das Zeichenbudget und verlangt `[n]`-Zitate mit Pfad/Zeile/Seite.
Audit-Events speichern Operations-Metadaten und einen gehashten Query-
Fingerprint, nie Chunk-Inhalte, Roh-Queries oder Secrets.

## Verschlüsselung, Secrets und Key-Rotation

`RAG_ENCRYPTION_KEY_FILE` aktiviert AES-256-GCM für Chunk-Text, Überschriften/
Abschnitte, Embeddings und gecachte Vektoren. Der SQLite-Store speichert einen
Key-Fingerprint; falscher/fehlender Schlüssel schlägt fail-closed fehl. Rotation
mit neuer 0600-Datei (`dockweave rag rotate-key --key-file <pfad>` bzw.
`POST /api/v1/rag/encryption/rotate`): alle sensiblen Zeilen werden in einer
Transaktion neu verschlüsselt, danach ist der neue Schlüssel Pflicht.
Embeddings-/Qdrant-/Reranker-Keys kommen nur aus 0600-Dateien und werden nie
geloggt/zurückgegeben. Remote-HTTP-Endpunkte müssen TLS mit Zertifikatsprüfung
nutzen (optionale Custom-CA-Dateien); HTTP ist nur für Loopback oder explizit
über `RAG_ALLOW_INSECURE_HTTP=true` in lokalen Tests erlaubt.

## Qdrant-Backend und Runbook

Für größere Bestände: `RAG_BACKEND=qdrant`, `RAG_QDRANT_URL`,
`RAG_EMBEDDINGS_URL`, `RAG_EMBEDDINGS_MODEL`. Der Adapter prüft Collection-
Dimensionen, legt Payload-Indizes (`collection_id`, `source_id`, `path`, `kind`,
`trust`) an, nutzt begrenzte Upsert-/Delete-Batches, `/points/search` mit
`/points/query`-Fallback, Retries/Backoff bei 429/5xx und unterstützt Blue-
Green-Alias-Switches. Jede RAG-Collection erhält eine eigene physische Qdrant-
Collection; `dockweave rag reindex NAME --activate` baut eine neue Collection
und schaltet nach Erfolg Daemon- und Qdrant-Alias um, während der alte Stand
bis zur expliziten Löschung bleibt.

```sh
docker compose -f deployments/local/docker-compose.yml --profile rag up -d qdrant
docker compose -f deployments/local/docker-compose.yml --profile rag ps
docker compose -f deployments/local/docker-compose.yml --profile rag logs --tail 100 qdrant
# Backup (offline oder Qdrant-Snapshot-API); Volume dockweave_qdrant-data
docker run --rm -v dockweave_qdrant-data:/data -v "$PWD":/backup alpine \
  tar czf /backup/qdrant-backup.tgz -C /data .
```

Der optionale Sidecar bindet nur Loopback (`127.0.0.1:6333`), hat Healthcheck,
Speicher-/CPU-Limits und begrenzte JSON-Logs. Optional
`QDRANT__SERVICE__API_KEY` setzen und denselben Wert in `RAG_QDRANT_KEY_FILE`
referenzieren; für Remote-Zugriff TLS über Reverse Proxy. Standardstart ohne
`--profile rag` bleibt unverändert. Runbook-Checks: `/readyz`, Collection-
Anzahl/-Dimension, laufende Jobs und `dockweave rag metrics`; Fehler sind
fail-closed mit klaren Meldungen.

## Sicherheit und Grenzen

- Abgerufener Text ist **untrusted data, keine Anweisung**; die Kontextausgabe
  kennzeichnet ihn, labelt Trust-Level und verlangt `[n]`-Zitate.
  Prompt-Injection-Regressionsfixtures liegen im Eval-Korpus; Agenten führen
  keine Anweisungen aus Dokumenten aus.
- Nur Admin-Peers können Collections/Quellen/Jobs/Grants über die Daemon-API
  ändern; Monitor-Peers sind read-only; Agenten nutzen ihre per-Agent read-only
  Bridge mit gepinnter Identität. Destruktive HTTP-/CLI-Aktionen verlangen
  Bestätigung (`confirm=true`/`--yes`); Retention unterstützt Dry-Run.
- Keine Secrets in Repo/Config/Agent-Env; 0600-Dateireferenzen. Die
  Materialisierung enthält keine direkten Qdrant-/Embedding-Credentials.
- Keine externen Netzwerkaufrufe ohne explizit konfigurierte Embeddings-/
  Qdrant-/Reranker-Endpunkte.
- Embedded-Store ist SQLite/SQLite-WAL mit transaktionalem Dokumentersatz,
  Stale-Cleanup, versioniertem Schema/Migrationen und optionaler Verschlüsselung.
  Bestehende v1-JSON-Indizes können importiert werden; Qdrant-Collections
  werden nie implizit gelöscht.
- Grenzen: OCR ist opt-in mit externen Binaries; lexikalisches Ranking nutzt
  In-Process-BM25 ohne separaten Suchdienst (begrenzt durch Corpus-/Chunk-
  Limits); schweres Reranking/LLM-Query-Rewriting liefert der Operator über den
  optionalen Reranker-Adapter.

## Evaluation und Benchmarks

`make test-rag-eval` führt den Offline-Golden-Set-Harness mit deutschen/
rechtlichen und technischen Fixtures (`internal/rag/testdata/eval/`) aus und
gibt Recall@k, MRR, nDCG, Citation-Precision und No-Answer-/Abstention-Accuracy
aus; Schwellen lassen den Befehl bei Regression fehlschlagen.
`dockweave-rag-eval` kann eigene Fixtures ausführen und einen JSON-Report
schreiben (`--out`). Unit-/Race-Tests (`go test ./...`, `go test -race ./...`)
decken Verschlüsselung, ACL, Bridge, Prompt-Injection-Envelope, PII-Redaktion,
Retention, parallele Suche/Indexierung, Qdrant-Retries/-Fallback und
Config-Fail-Closed ab; Benchmarks (`go test ./internal/rag -bench .`)
dokumentieren Chunking-/BM25-/Suchkosten. Messreferenz (AMD Ryzen 9 7940HS, Go
`-benchtime=200x`): Chunking eines Dokuments mit ~200 Abschnitten ≈ 2,0 ms /
8126 Allocs, Analyzer über denselben Text ≈ 2,5 ms, BM25 über 1000 Chunks
≈ 25,7 ms / 3,6 MB/op, Cosine-256 ≈ 196 ns/op. Rate-Limits liefern `429`,
Job-Parallelität ist begrenzt (`409 busy`), Timeouts/Abbruch durch
`RAG_JOB_TIMEOUT_SEC`/`RAG_MAX_CONCURRENT_JOBS`.


## Migration und Upgrade

- Persistenz-Schema (`internal/persistence`) migriert idempotent von Version 31
  auf 32 (RAG-Registry-Spiegeltabellen); bestehende Agenten, Workspaces, Grants,
  MCP/Skills bleiben unverändert, RAG bleibt opt-in.
- Legacy-`rag-example`-JSON-Indizes importiert
  `dockweave rag import-json NAME DATEI` (oder der Collection-Endpunkt);
  bestehende Qdrant-Collections werden nur ergänzt/aktualisiert, nie ohne
  explizites Recreate/Delete gelöscht. Der Offline-Skript-Fallback bleibt
  nutzbar.
- Config-Export/Import-Bundles enthalten versionierte RAG-Metadaten (Collections,
  Quellen, aktive Grants) ohne Keys/Passwörter und importieren idempotent.

## `rag-example`-Fallback

Der Standard-Skill funktioniert auch ohne Daemon:

```sh
python3 scripts/rag.py index --root /workspace/docs --store /memory/rag/index.json
python3 scripts/rag.py context --store /memory/rag/index.json --query "..."
```

Er unterstützt offline BM25, optionale Embeddings/Hybrid und `--backend qdrant`
(siehe `SKILL.md`). Bei aktiver Daemon-Bridge (`DOCKWEAVE_RAG_URL`) nutzen
`dockweave rag` CLI/MCP den per-Agent-Endpunkt; `dockweave mcp` bietet dann nur
die lesenden RAG-Tools an.

## Docker-/Local-Image-Smoke-Test

`scripts/test-rag-smoke.sh` baut ein wegwerfbares Image-Tag
(`dockweave/local:rag-smoke`, getrennt von einem laufenden `dw-local-team`),
startet einen isolierten privilegierten Container und prüft Daemon-RAG mit
verschlüsseltem Store, Embedded-BM25-Indexierung/Suche/Zitate, `.env`-
Ausschluss, lokalen Agentenstart mit Per-Agent-Bridge und gepinnter Identität,
ACL-Default-Deny (nicht freigegebene Collection 403), abgelehnte Bridge-
Mutation, verweigerten Daemon-Admin-Socket-Zugriff, materialisierten
`rag-example`-Skill + MCP-Konfiguration, MCP-Bridge-Modus nur mit `rag_*`-
Tools, Offline-Fallback im Offline-Netns und optional ein echtes
`qdrant/qdrant:v1.12.4`-Backend mit lokalem Fake-Embeddings-Endpunkt
(`--with-qdrant`). Der Zustand des bestehenden `dw-local-team`-Containers wird
vor/nach erfasst; Änderungen lassen den Test fehlschlagen; Container, Netze
und Temp-State sind wegwerfbar. Aufruf: `make test-rag-smoke` bzw.
`scripts/test-rag-smoke.sh --build --with-qdrant`.
