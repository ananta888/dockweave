# DeepSeek Flash team benchmark (2026-12-07)

`bench.py` coding/goal/review tasks through the DeepSeek team
(Lead + Developer on `deepseek-flash`, Reviewer on `deepseek-v4-pro`).
Reference: `inkling-2-mini-2026-12-06` (Lokales Team mit Inkling).

## Ergebnis (korrigiert)

**10 von 10 Code-Tasks grün.** Alle direkten Code-Tasks liefen im ersten Anlauf durch
(je ~26–37 s); `intervals` und `lru` kamen über die Lead-Goal-Delegation (3 Child-Issues).

| Metrik | DeepSeek Flash (Developer) | Inkling 2 Mini (Referenz) |
|---|---|---|
| Code-Tasks bestanden | **10/10** | 10/10 |
| Direkte Code-Task-Dauer | **26–37 s** | 38–322 s |
| Lead-Goal (intervals+lru) | ~90 s Delegation + Kinder | 710 s |
| Review-Task | 126 s (Pro) | – (Decision-basiert) |

Flash ist auf den Coding-Tasks **~2–10× schneller** als Inkling bei gleicher
Pass-Quote (10/10) — erwartbar, da Flash als Hosted-API ohne lokales VRAM-Offloading läuft.

## Korrekturhinweis (Lead-Goal)

Der erste Lauf schlug beim Lead-Goal fehl (Lead blieb `blocked`, keine Kinder), weil die
Prozess-Agent-`env` bei der Workspace-Umstellung **ersetzt statt gemergt** wurde und damit
`DOCKWEAVE_PAPERCLIP_ROLES` verloren ging — der Wrapper fiel auf die Default-Rollen
(`backend`/`frontend`/`platform`) zurück und der Lead delegierte an nicht existierende Rollen.
Nach Wiederherstellung der env delegierte Flash korrekt an `developer`/`reviewer`
(intervals ✓, lru ✓). Das ist ein Setup-Fehler, **kein Modell-Problem**.

## Nicht vergleichbar: Decision-Tasks

`triage` (Bug-Severity/Security) und `shapes` (Bildklassifikation) benötigen Inklings
lokalen Decision-Server (`decide`/`decide_image`); DeepSeek hat kein Decision-Tool und die
beiden Tasks liefen erwartungsgemäß ins Leere (`in_progress`). Für einen Modellvergleich der
Coding-/Review-Qualität entfallen sie.

## Fazit

- **DeepSeek Flash** ist als Developer klar schneller und qualitativ gleichauf auf den
  deterministischen Coding-Tasks.
- Die **Lead-Orchestrierung** funktioniert, sobald die Rollen-Datei korrekt ankommt.
- Für die vollständige Abdeckung (Decision/Vision) bleibt das lokale Inkling-Team nötig;
  die beiden Teams ergänzen sich (schnelle Cloud-Codierung vs. lokale Decision/Vision).

## Raw

- Score: `deepseek-flash-pro-2026-12-07.json` (Code 10/10 nach Korrektur).
- Reviewer-Vergleich (ananta): `deepseek-v4-pro-2026-12-07.md`.
