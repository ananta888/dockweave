# Claude für deutsches Recht · Standard-Skill

Gebündelter Standard-Skill für DockWeave auf Basis von
[`Klotzkette/claude-fuer-deutsches-recht`](https://github.com/Klotzkette/claude-fuer-deutsches-recht)
(Release `v500.00.0`, Basisversion `v500.0.0`).

## Was ist enthalten

- `SKILL.md` — Einstieg, Kernregeln und Workflow für deutsche Rechtspraxis.
- `references/claude-rules.md` — verbindliche Upstream-Arbeitsregeln (Sprache,
  Methodik, Zitierweise, Format- und Ausformulierungspflichten).
- `references/zitierweise.md`, `references/methodik-buergerliches-recht.md`,
  `references/leitentscheidungen-anker.md` — gekürzte Kernreferenzen im
  Originalstand des Upstream-Repositories.
- `references/plugin-catalog.md` und `references/plugins.json` — vollständiger
  Katalog der 315 Plugins mit Quellpfaden, Versionen und Beschreibungen.
- `scripts/fetch_plugin.py` — lädt ein einzelnes Plugin aus dem gepinnten
  GitHub-Release, prüft es gegen den Katalog und entpackt es mit Schutz gegen
  Pfad-Traversal und Symlinks.
- `LICENSE`, `LICENSE-APACHE`, `LICENSE-MIT`, `NOTICE` — Lizenz- und
  Herkunftshinweise des Upstream-Projekts (Apache-2.0 OR MIT; Vorlage
  `anthropics/claude-for-legal` unter Apache-2.0).

Das Upstream-Repository umfasst zusätzlich umfangreiche Testakten, PDFs und
weitere Materialien, die nicht in dieses Standard-Skill eingebettet sind.
Plugins werden bei Bedarf über das Skript oder direkt aus dem Upstream-Release
bezogen. Es handelt sich um ein technisches Experiment, keine Rechtsberatung.

## Aktualisierung

Die Dateien wurden aus dem Upstream-Branch `main` übernommen. Bei einem
Upstream-Update Katalog/Referenzen aktualisieren, das gepinnte Release in
`scripts/fetch_plugin.py` prüfen und die Tests in `internal/skillcatalog`
ausführen.
