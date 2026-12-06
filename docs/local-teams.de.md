# Lokale Agenten-Teams: Inkling, Decision-Modus, Paperclip, herdr

Diese Anleitung baut das komplette Setup aus zwei öffentlichen Repositories nach:

- **DockWeave** (dieses Repository): Agenten in Sandboxes, Web-UI, Team-Vorlagen, Gates, Benchmark.
- **[ananta888/llama.cpp-vision-decision](https://github.com/ananta888/llama.cpp-vision-decision)**, Branch
  `inkling2`: llama.cpp-Fork mit Decision-Modus (`/v1/decision`, Text und Bilder). Er stellt das lokale Modell
  Inkling 2 Mini für Chat, Agenten und Entscheidungen bereit.

Das Ergebnis sind Agenten-Teams in Paperclip mit Lead, Entwicklern und Reviewern. Jeder Agent bekommt:
- eine eigene Sandbox und ein eigenes `/memory`;
- Rollen-Instruktionen (AGENTS.md);
- die MCP-Server und Skills seiner Rolle;
- ein Modell: lokales Inkling, oder DeepSeek/ChatGPT über den Credential-Broker.

Jedes `STATUS: DONE` muss das deterministische Gate des Projekts bestehen.

## Referenz-Stack

Damit wurde das Setup gebaut und gemessen. Neuere Versionen sollten funktionieren, ältere sind nicht getestet.

| Komponente | Version / Wert |
|---|---|
| CPU / RAM | AMD Ryzen 9 7940HS, 45 GB |
| GPU | NVIDIA RTX 5060 Ti 16 GB (eGPU, PCIe Gen3 x4), Treiber 610.88 |
| OS | Windows 11 + WSL2 (Kernel 6.18), systemd in WSL aktiviert |
| Docker Engine | 29.4 |
| CUDA-Toolkit | 12.9 (inkl. `cuda_nvml_dev`) |
| Go | 1.27.3 |
| Node.js | 22 (Agent-Image `node:22-bookworm`), 24 auf dem Host |
| Python | 3.12 auf dem Host (Benchmark, Wrapper-Helfer), 3.11 im Gate-Image |
| llama.cpp-Fork | `inkling2` @ `bb191a95c` (gepinnt in `deployments/llama-decision/build.sh`) |
| Modell | `Inkling-2-Mini-IQ4_NL.gguf` + `mmproj-Inkling-2-Mini-Q8_0.gguf` (ggml-org, per sha256 geprüft) |
| Paperclip | `paperclipai` 2026.1106.0 |
| Harnesses | opencode 2.2.6, codex-cli 0.170 (herdr-Image), herdr 0.9.3 |

Gemessen mit diesen Einstellungen (160K Kontext, Decision und Vision in einem Server, 14,9 GB VRAM):
- Prefill rund 206 Token/s, Generierung rund 21 Token/s;
- Text-Decision mit 3 Kontexten: 6 s;
- Vision-Decision mit 3 Bildern: 20 s.

Der Server bearbeitet eine Chat-Anfrage gleichzeitig (`--parallel 1`). Die Agenten eines Teams reihen sich dort ein.

Agenten über herdr (Standard) starten sofort, weil codex und OpenCode im Image stecken. Ohne herdr installiert jeder opencode-Agent beim ersten Start opencode per npm (rund 1 GB, bei mehreren gleichzeitig etwa 10 Minuten).

## 1. DockWeave

```bash
git clone https://github.com/ananta888/dockweave.git && cd dockweave
./scripts/install.sh            # eine sudo-Abfrage: Build, Daemon + Mount-Helfer installieren, starten, prüfen
```

Daemon-Konfiguration (Admin-UID) und Credential-Broker: siehe README.

## 2. Lokaler Modellserver (Decision-Modus + Vision)

```bash
CUDA_HOME=/usr/local/cuda deployments/llama-decision/install.sh
```

Das Skript:
- baut `llama-server` aus dem Fork mit dem gepinnten Commit;
- lädt das Modell und prüft die sha256;
- installiert den User-Dienst `dockweave-llama-decision`.

Der Server lauscht an der Docker-Bridge (`172.17.0.1:8085`), ist also nicht aus dem LAN erreichbar. Einstellungen gehören in
`~/.config/dockweave/llama-decision.env`; siehe `deployments/llama-decision/llama-decision.env.example` und die README
dort.

## 3. Web-UI, Paperclip, herdr, Benchmark-Projekt

```bash
scripts/setup-local-teams.sh
```

Das Skript erledigt nur Schritte ohne sudo und überspringt alles, was schon da ist:
- **Web-UI**: User-Dienst `dockweave-web` auf `127.0.0.1:8790`, mit zufälligem Token in `~/.config/dockweave/web.env` (0600);
- **Paperclip**: prüft CLI und Dienst und schreibt `~/.config/dockweave/paperclip.env` aus der Vorlage;
- **herdr-Image** `dockweave/herdr-agent` (codex + OpenCode): wird gebaut, wenn `herdr` im PATH liegt. herdr ist die Standard-Runtime aller Vorlagen-Rollen; ohne herdr im Team-Builder **alle ohne herdr** wählen;
- **Benchmark-Projekt** in `~/dockweave-bench/run1`: wird angelegt und als Workspace `bench-run1` registriert.

Paperclip selbst vorher installieren, falls es fehlt (`deployments/paperclip/README.md`):

```bash
npm install -g paperclipai   # oder der verwaltete Installer
paperclipai install --yes && paperclipai onboard --yes && paperclipai service install
```

Cloud-Modelle sind optional und nur für Vorlagen mit DeepSeek oder ChatGPT nötig. Die Schlüssel einmal im Vault ablegen (`dockweave secret`, README → Credential Vault). Das lokale Inkling-Team braucht keine Schlüssel.

## 4. Team aus einer Vorlage anlegen

Web-UI öffnen (URL mit Token steht in `journalctl --user -u dockweave-web`, oder `~/.config/dockweave/web.env` verwenden). Dann **Integrations → Teams (Vorlagen)**:

1. Vorlage wählen, z. B. *Lokales Team mit Inkling (3)*. Es gibt 9 Vorlagen mit 3 bis 10 Agenten; eigene lassen sich als JSON laden.
2. Präfix und Projekt (Workspace) setzen. Pro Rolle Harness, Modell, Workspace-Zugriff und MCP-Server anpassen. *Lokales Modell: URL / Name* legt den lokalen Server für Provider und `decision`-MCP fest (Standard: Inkling auf `http://172.17.0.1:8085/v1`). **alle über herdr** / **alle ohne herdr** stellen die Runtime aller Rollen auf einmal um.
3. **Team anlegen** klicken. Das Protokoll zeigt jeden Schritt. Danach einen **Mini-Test** schicken: Er legt einen Task für einen Agenten an, der in Paperclip erscheint.

Pro Rolle legt der Team-Builder an:
- einen DockWeave-Agenten mit:
  - Rollen-Instruktionen (`/agent/AGENTS.md`, gespiegelt in die AGENTS.md / CLAUDE.md der Harness);
  - nur den MCP-Servern und Skills der Rolle (geerbte Typ-Standardwerte werden abgeschaltet);
  - dem Modell-Provider;
  - dem Workspace-Grant;
- einen Paperclip-Prozess-Agenten mit Rolle, Titel und Berichtslinie zum Lead;
- die Rollen-Datei des Teams, über die der Lead Child-Issues verteilt.

Derselbe Ablauf läuft ohne Browser als Live-E2E-Test. Er legt echte Agenten an, deshalb muss man ihn ausdrücklich einschalten:

```bash
cd ui/web && set -a && . ~/.config/dockweave/web.env && set +a
TEAM_E2E=1 TEAM_TEMPLATE="Lokales Team mit Inkling (3)" TEAM_PREFIX=ink TEAM_WORKSPACE=bench-run1 \
  TEAM_SELECTS="2:2=rw" npx playwright test e2e/team-templates.spec.ts
```

`TEAM_SELECTS` setzt Zellen der Rollentabelle als `zeile:spalte=wert`. Im Beispiel bekommt der Reviewer Schreibzugriff auf `results/`.

## 5. Benchmark

```bash
python3 deployments/paperclip/bench/bench.py run --dir ~/dockweave-bench/run1 --company <company-id> \
  --lead <paperclip-id> --developer <paperclip-id> --reviewer <paperclip-id> --minutes 60 \
  --out ~/dockweave-bench/run1.json
```

Die Paperclip-IDs stehen im Paperclip-Tab, oder per `paperclipai agent list -C <company> --json`. Der Benchmark umfasst:
- 10 Coding-Aufgaben mit Unit-Tests;
- Bug-Triage mit `decide`;
- Bildklassifikation mit `decide_image`;
- ein Goal, das der Lead in Child-Issues zerlegt.

Bewertet wird offline in einem Container. Details stehen in `deployments/paperclip/bench/README.md`.

## Lokale Dateien (nie im Repository)

| Datei | Inhalt | Vorlage |
|---|---|---|
| `~/.config/dockweave/web.env` | `DOCKWEAVE_WEB_TOKEN` | schreibt `setup-local-teams.sh` |
| `~/.config/dockweave/paperclip.env` | Wrapper-Pfade (Paperclip-CLI, DockWeave-CLI, Host-Workspace) | `deployments/paperclip/paperclip.env.example` |
| `~/.config/dockweave/llama-decision.env` | Modellordner, Binary, Kontext, CUDA-Pfad | `deployments/llama-decision/llama-decision.env.example` |
| `~/.config/dockweave/teams/<company>-roles.json` | Rolle → Paperclip-Agent-ID je Team | schreibt der Team-Builder |
| Vault (`dockweave secret`) | API-Schlüssel der Provider | – |
