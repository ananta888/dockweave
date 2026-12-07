# Reviewer comparison: DeepSeek V4 Pro vs Qwen4-35B-A3B (ananta review, 2026-12-07)

Same review task (LOK-31 „Analyse prüfen und Gesamtbericht") on the same three
analysis reports (`docs/structure-architecture-analysis.md`, `docs/tests-build-ci-analysis.md`,
`docs/secrets-hygiene-analysis.md`), run independently. Both reviewers read the reports,
cross-checked claims against the repo, and issued a verdict.

## Setup

| | Qwen4-35B-A3B | DeepSeek V4 Pro |
|---|---|---|
| Zugriff | lokal (llama-server, UD-IQ4_XS 2 Shards, MoE-Offload) | hosted (api.deepseek.com via Broker) |
| Kontext | 32K (kompaktierte mehrmals) | 1M |
| Harness | opencode (Docker, Inkling-Team) | opencode (Docker, DeepSeek-Team) |
| Ergebnis-Datei | `docs/overall-review.qwen4.md` | `docs/overall-review.deepseek.md` |

## Timing

| | Qwen4-35B-A3B | DeepSeek V4 Pro |
|---|---|---|
| Review-Dauer | ~45 min | **~5 min (297 s)** |

DeepSeek Pro ist **~9× schneller** (kein lokales VRAM-Offloading, kein Reasoning-Prompt-Eval
eines 32K-Kontexts über mehrere Kompaktierungen).

## Verdict

Beide vergaben `VERDICT: FAIL` und fanden die F4-Aussage des Secrets-Berichts falsch —
aber mit unterschiedlicher Präzision, und mit unterschiedlicher Vollständigkeit.

## Findings im Detail (verifiziert)

### F4 (Secrets-Bericht, Compose-Passwort-Fallback)

Der Bericht behauptet Fail-Open mit Default `${POSTGRES_PASSWORD:-ananta}` in allen
vier Compose-Dateien. Ist-Stand (verifiziert in `docker/compose-next/`):

| Datei | tatsächlich |
|---|---|
| `compose.stack.full.yml` | `${POSTGRES_PASSWORD:?}` — **Fail-Fast** |
| `compose.stack.distributed.yml` | `${POSTGRES_PASSWORD:?}` — **Fail-Fast** |
| `compose.workflow-runtime.production.yml` | nacktes `${POSTGRES_PASSWORD}` (kein Default) |
| `compose.tests-backend-base.yml` | `${POSTGRES_PASSWORD:-ananta_password}` (Test-Default) |

- **DeepSeek Pro: korrekt.** Es identifizierte, dass die Produktions-Stack-Profile Fail-Fast
  (`:?`) erzwingen und der `:-ananta`-Default nur in Testdateien steht — die Fail-Open-
  Behauptung überzeichnet also das Produktions-Risiko.
- **Qwen4: teilweise falsch.** Es behauptete, in „den anderen drei Dateien" sei das Passwort
  „leer (kein Default)" — übersah dabei das `:?`-Fail-Fast der beiden Stack-Dateien.

### LOK-29 (verschwiegene rote Gates)

- **Qwen4: korrekt.** Es fand, dass der Tests/CI-Bericht zwei rote Gates bei HEAD verschweigt
  und führte sie aus:
  - `check_test_line_budget.py`: `OVER-BUDGET GROWTH: … 4302 -> 4312` (Exit 1),
  - `check_memory_channels.py`: `memory_channel_file_missing` / `memory_channel_unregistered`
    (mehrere Dateien, Exit 1).
  Beide Befunde wurden hier unabhängig reproduziert.
- **DeepSeek Pro: übersehen.** Es stufte LOK-29 als „korrekt" ein und nannte die roten Gates nicht.

## Fazit

Beide Modelle sind als Reviewer brauchbar und fanden den Kernfehler (F4). Die Stärken
unterscheiden sich:

- **DeepSeek V4 Pro** ist deutlich schneller und **präziser in der Einzelfall-Analyse**
  (Fail-Fast-vs-Fail-Open-Unterscheidung), übersieht aber den Querschnittsbefund der roten
  CI-Gates.
- **Qwen4** ist deutlich langsamer, dafür **gründlicher im Abgleich mit dem CI/Gate-Ist-Stand**
  (führt die Gate-Skripte tatsächlich aus und meldet die roten Gates).

Für ein belastbares Qualitätsurteil wäre der Lauf mehrfach zu wiederholen (Varianz), und ein
Mensch müsste die beiden F4-Interpretationen gegeneinander abgleichen — der Kernpunkt
(F4 ist sachlich falsch) stimmt bei beiden.

## Raw

- DeepSeek Pro: `docs/overall-review.deepseek.md` (in `/workspace/ananta`).
- Qwen4: `docs/overall-review.qwen4.md`, und der frühere Lauf `qwen4-35b-a3b-2026-12-06.md`.
