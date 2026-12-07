# Hybrid-Team ananta-Review (Qwen4) — 2026-12-07

Zweiter Qwen4-Lauf der ananta-Review, diesmal über den Reviewer des
Hybrid-Teams (`hy-reviewer`, Qwen4-35B-A3B). Gleiche Aufgabe (LOK-31) und
gleiche drei Berichte wie die Referenzläufe. **Frische Session** (kein
Vorlauf-Kontext wie beim ersten Qwen4-Lauf).

## Kennzahlen

| Metrik | Wert |
|---|---|
| Dauer | **2933 s (~49 min)** |
| Verdict | **PASS** — freigegeben |
| Session-Tokens | input 72 008 · output 45 362 |
| Generier-Speed | ~21,8 Tokens/s |
| Reasoning-Trace | ~77,5 K Zeichen (eine Compaction bei ~32 K Kontext) |
| Deliverable | `docs/overall-review.hybrid.md` (9 KB) |

## Verdict & Reason

> VERDICT: PASS — freigegeben
> REASON: Kein Secret-Wert in einem der drei Berichte, alle Kernaussagen gegen
> den Repo-Stand verifiziert (F4 als einziger Präzisierungsfehler korrigiert),
> und kein kritisches Risiko bleibt unbenannt.

Dieser Lauf stufte F4 (Compose-Passwort) nur als „Präzisierungsfehler" ein und
nannte die roten CI-Gates **nicht** als blockierend — im Gegensatz zum ersten
Qwen4-Lauf (FAIL). Gleiche Aufgabe, gleiche Modell → **unterschiedliches
Verdict** (PASS vs FAIL): sichtbare Varianz eines Reasoning-Modells.

## CJK-Befund (die Frage war: leakt Qwen4 Chinesisch?)

**Bestätigt.** Der Filter fand im Lauf „按期" („fristgerecht"):

| Ort | Vorkommen |
|---|---|
| Reasoning | 2 × „按期" |
| Antwort-Text | 2 × „按期" |

Der Verlauf zeigt, was passiert ist:

1. Das Modell schrieb in Empfehlung 7 „按期" (chinesisch).
2. Es **bemerkte den Fehler selbst** — Reasoning: *„Found one problem: I
   accidentally wrote '按期' (Chinese) in recommendation 7. I'll fix this."*
3. Es korrigierte auf „fristgerecht" — der finale Bericht enthält **0**
   chinesische Zeichen (`grep -c 按期` → 0, `grep -c fristgerecht` → 1).

**Fazit:** Ja, Qwen4 schreibt gelegentlich chinesische Wörter mitten in den
deutschen Text, erkennt und korrigiert sie in diesem Fall aber selbst. Deshalb
waren die *finalen* Dateien der früheren Läufe sauber (0 CJK), obwohl der
Zwischen-Trace das Chinesisch enthält. Der `scripts/cjk-scan.sh` (Automation
alle 30 min) fängt genau dieses Verhalten am Trace ab.

## Einordnung der drei ananta-Review-Läufe

| Reviewer | Modell | Verdict | Dauer |
|---|---|---|---|
| ink-reviewer | Qwen4 | FAIL (rote Gates + F4) | ~45 min |
| ds-reviewer | DeepSeek V4 Pro | FAIL (F4 Fail-Fast) | ~5 min |
| **hy-reviewer** | **Qwen4** | **PASS (F4 als Präzisionsfehler)** | **~49 min** |

Qwen4 ist in beiden Läufen gründlich (verifiziert Zahlen exakt), aber langsam
und **nicht deterministisch** im Verdict. Pro ist schnell + präzise, übersieht
aber Querschnittsbefunde. Das stützt die Hybrid-These: der gründliche lokale
Reviewer ergänzt die schnellen Cloud-Rollen.
