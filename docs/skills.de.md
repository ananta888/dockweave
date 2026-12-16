# Skills (Agent-Skill-Katalog)

DockWeave verwaltet Agent Skills (`SKILL.md` + optionale `references/`,
`scripts/`, `assets/`) zentral und materialisiert sie beim Agentenstart in den
Skills-Ordner des jeweiligen Harness.

## Standard-Skills

Gebündelte Standard-Skills sind im Daemon eingebettet, werden beim Start in das
verwaltete Skill-Verzeichnis (`<root>/skills/`) geschrieben und können in der
Web-UI mit einem Klick einem beliebigen Agententyp zugewiesen werden. Alle
Dateien (inklusive Referenzen, Skripten und Lizenzhinweisen) werden vollständig
in den Agenten kopiert, nicht nur ein Stub.

- `keycloak-oidc-human-guide` — Keycloak-/OIDC-Identitätsgrenzen, Audit-Trails,
  Datenschutz und delegierte Administration (deutsche und englische Referenzen).
- `claude-fuer-deutsches-recht` — deutsche Rechtspraxis auf Basis der Sammlung
  [`Klotzkette/claude-fuer-deutsches-recht`](https://github.com/Klotzkette/claude-fuer-deutsches-recht)
  (315 Plugins, 3198 Skills): verbindliche Methodik-/Zitier-/Formatregeln, der
  vollständige Plugin-Katalog, Upstream-Lizenzhinweise (Apache-2.0 OR MIT) und
  `scripts/fetch_plugin.py`, um ein ausgewähltes Plugin aus dem gepinnten
  Upstream-Release (`v500.00.0`) nachzuladen. Das Upstream-Repository ist ein
  Marketplace; einzelne Plugins werden daher bei Bedarf anhand des gebündelten
  Katalogs geladen, statt Gigabytes an Testakten einzubetten. Der Skill ist ein
  technisches Hilfsmittel, keine Rechtsberatung.
- `rag-example` — kleines RAG-Beispiel nur mit Python-Standardbibliothek für
  jeden Agenten: indexiert lokale Text-/Markdown-/Code-Ordner in Chunks,
  durchsucht sie mit BM25 (offline) oder optional hybrid/vektoriell über einen
  explizit konfigurierten OpenAI-kompatiblen Embeddings-Endpunkt und liefert
  prompt-fertigen Kontext mit Pfad und Zeilenbereich für `[n]`-Quellenangaben.
  Die Antwort generiert der Agent aus dem Kontext; ohne Embeddings-Konfiguration
  gibt es keine Netzwerkaufrufe. Funktioniert für jeden Agententyp nach der
  Zuweisung im Skills-Tab (oder über die Agent-Type-Skills-API). Optionales
  Qdrant-Backend: `--backend qdrant` nutzt die Qdrant-REST-API (dichte
  Embeddings erforderlich; kein BM25) für größere Bestände; der eingebettete
  JSON-Store bleibt Standard/Fallback. Ist der Daemon-RAG-Dienst aktiviert
  (`RAG_ENABLED=true`), nutzt der Skill `dockweave rag ...` und die lesenden
  MCP-Tools (`rag_status`, `rag_collections`, `rag_search`, `rag_context`);
  der Daemon registriert Skill und lesenden DockWeave-MCP-Server zudem als
  Standard für alle Agententypen (`opencode`, `claude`, `codex`, `hermes`,
  `gemini`, `antigravity`, `custom`) und ergänzt Bestandsagenten, ohne
  Nutzer-/Type-Einträge zu überschreiben; siehe [rag.de.md](rag.de.md). Die
  lokale Compose-Datei bietet dafür ein optionales Profil `rag` für einen
  Loopback-only-Qdrant-Sidecar.

## Stores

Der **Skills**-Tab der Web-UI listet kuratierte Stores:

| Store | Repository |
|---|---|
| Claude Skills (Anthropic) | `anthropics/skills` |
| Codex Skills (OpenAI) | `openai/skills` |
| Cross-Agent Skills (TerminalSkills) | `TerminalSkills/skills` |

Die Installation lädt nur den gewählten Skill-Ordner aus dem GitHub-Tarball des
Stores. Downloads sind auf die allowlisteten Repositories sowie die
Repositories der gebündelten Standard-Skills beschränkt, nach Größe/Dateizahl
begrenzt und lehnen Pfad-Traversal sowie Symlinks ab. `SKILL.md` ist Pflicht; Name und Beschreibung
kommen aus dem Frontmatter. Herkunftsdaten stehen in `.dockweave-skill.json`.

## Einem Agententyp zuweisen

Installierte Skills erscheinen im Katalog und lassen sich als Default für
`opencode`, `claude`, `codex`, `hermes`, `gemini`, `antigravity` oder `custom` setzen.
Typ-Defaults werden beim nächsten Agentenstart materialisiert; Per-Agent-
Einträge mit gleichem Namen überschreiben sie.

Materialisierungsziele:

| Typ | Verzeichnis (im Agenten-Home) |
|---|---|
| opencode | `.config/opencode/skills/<name>` |
| claude | `.claude/skills/<name>` |
| codex | `.codex/skills/<name>` |
| hermes | `.hermes/skills/<name>` |
| gemini / antigravity | `.gemini/skills/<name>` |
| custom / default | `.dockweave/skills/<name>` |

## API

| Methode | Pfad |
|---|---|
| `GET` | `/api/v1/skills/catalog` |
| `POST` | `/api/v1/skills/install` (`{repo, path, ref}`) |
| `DELETE` | `/api/v1/skills/{name}` |
| `GET/POST/PATCH/DELETE` | `/api/v1/agent-types/{type}/skills` |
| `GET/POST/PATCH/DELETE` | `/api/v1/agents/{id}/skills` |

Das verwaltete Verzeichnis ist `<root>/skills` (root:
`/var/lib/dockweave/skills`). Installierte Skills lassen sich in der UI
entfernen; Typ-/Agent-Zuweisungen bleiben als Eintrag bestehen und müssen
separat gelöscht werden, wenn der Skill überall verschwinden soll.

Hermes Agent (Nous Research) liest Skills aus `~/.hermes/skills/` und
MCP-Server aus dem Abschnitt `mcp_servers` in `~/.hermes/config.yaml`.
DockWeave verwaltet nur diesen Abschnitt; andere Einstellungen und Kommentare
in `config.yaml` bleiben erhalten. Hermes kann dort auch selbst Skills anlegen
und ändern.
