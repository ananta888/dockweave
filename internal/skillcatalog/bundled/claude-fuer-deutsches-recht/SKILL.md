---
name: claude-fuer-deutsches-recht
description: >
  Unterstuetzt deutsche Rechtspraxis mit dem Upstream-Katalog "Claude fuer deutsches Recht" (315 Plugins, 3198 Skills): Rechtsgebiet klaeren, passendes Plugin aus dem Katalog waehlen, Plugin-Skills bei Bedarf aus dem gepinnten Release laden und nach den verbindlichen Regeln fuer Methodik, Zitierweise, Mandatsgeheimnis und Dokumentformate anwenden. Fuer Arbeits-, Gesellschafts-, Insolvenz-, Datenschutz-, Prozess-, Verwaltungs- und Steuerrecht; keine Rechtsberatung, Quellen stets verifizieren.
---

# Claude für deutsches Recht (Standard-Skill)

Dieser Standard-Skill bündelt die verbindlichen Arbeitsregeln, den vollständigen Plugin-Katalog und die Lizenzhinweise der öffentlichen Sammlung [`Klotzkette/claude-fuer-deutsches-recht`](https://github.com/Klotzkette/claude-fuer-deutsches-recht) für deutsche Rechtspraxis. Die Sammlung umfasst **315 Plugins mit 3198 Skills** (Arbeits-, Gesellschafts-, Insolvenz-, Datenschutz-, Prozess-, Verwaltungs-, Steuer- und weitere Rechtsgebiete).

Wichtig: Dies ist ein technisches Experiment und **keine Rechtsberatung**. Prüfe Rechtsstand, Tatsachen, Fristen, Berechnungen und Quellen anhand der Originale, bevor du ein Ergebnis verwendest. Bei echtem Mandatsmaterial sind anwaltliche Verschwiegenheit (§§ 203/204 StGB, § 43e BRAO), DSGVO, Auftragsverarbeitung, internationale Datenübermittlungen und die KI-Verordnung eigenverantwortlich zu prüfen; teste zuerst mit erfundenen Fällen.

## Verbindliche Regeln

Lies vor der Arbeit mindestens:

- [references/claude-rules.md](references/claude-rules.md) — Sprache, Methodik, Quellen-/Zitierpflichten, Gliederung und Formatstandard des Upstream-Repositories.
- [references/zitierweise.md](references/zitierweise.md) — harte Sperren gegen Blindzitate und erfundene Fundstellen.
- [references/methodik-buergerliches-recht.md](references/methodik-buergerliches-recht.md) — Gutachtenstil/Urteilsstil, Anspruchsprüfung, Auslegung.
- [references/leitentscheidungen-anker.md](references/leitentscheidungen-anker.md) — kuratierte Leitentscheidungs-Anker (nur als Sucheinstieg, keine Live-Verifikation).

Kernregeln:

1. **Sprache:** Standardmäßig Deutsch; Englisch nur auf Wunsch oder bei etablierten Begriffen.
2. **Zitierweise:** Keine erfundenen Aktenzeichen, Fundstellen oder Kommentar-/Aufsatz-Blindzitate. Rechtsprechung nur mit Gericht, Entscheidungsform, Datum, Aktenzeichen und prüfbarer Quelle. Literatur nur aus bereitgestellten oder verifizierten Quellen.
3. **Vollständigkeit:** Verträge, Schriftsätze, Vermerke und Mandantenbriefe werden vollständig ausformuliert (keine Skelett-/Stichwortentwürfe); Platzhalter klar markieren, nichts wegkürzen.
4. **Format:** Soweit technisch möglich Times New Roman 11 pt und ausschließlich dezimale Gliederung (`1`, `1.1`, `1.1.1`); keine nicht erzeugte Formatierung behaupten. Bei Markdown/Chat einen getrennten Exporthinweis nennen.
5. **Mandatsschutz:** Keine echten Mandatsdaten in fremde Dienste oder ungeprüfte Werkzeuge geben; Sicherheits- und Berufsrecht vorab prüfen.

## Workflow

1. **Auftrag und Unterlagen klären:** Rolle, gewünschtes Ergebnis, Fristen und vorhandene Unterlagen erfassen. Frage nur nach entscheidenden fehlenden Tatsachen; keine unnötigen Rückfragen oder langen Theorieteile.
2. **Rechtsgebiet und Plugin wählen:** Nutze [references/plugin-catalog.md](references/plugin-catalog.md) (oder die maschinenlesbare Liste [references/plugins.json](references/plugins.json)). Wähle das fachlich passende Plugin, zum Beispiel:
   - Arbeitsrecht: `arbeitsrecht`, `arbeitsrecht-kuendigungsschutzklagewerkstatt`
   - Verträge/Unternehmen: `vertragserstellung`, `corporate-kanzlei`, `agb-werkstatt`
   - Insolvenz/Sanierung: `fachanwalt-insolvenz-sanierungsrecht`
   - Datenschutz/Compliance: `datenschutzrecht`, `compliance-abteilung-grosskonzern`
   - Verfahren/Schriftsätze: `schriftsatz-versandwerkstatt`, `forderungsmanagement-klagewerkstatt`
   - Allgemeine Kanzlei/Routing: `kanzlei-allgemein`
   Bei unklarer Zuordnung nutze ein allgemeines Einstiegs-Plugin oder frage kurz nach dem Rechtsgebiet.
3. **Plugin-Inhalt beschaffen:** Das Upstream-Repository ist ein Marketplace; die eigentlichen Skill-Dateien werden nicht mit diesem Standard-Skill gebündelt. Lade ein einzelnes Plugin gezielt und sicher mit:

   ```sh
   python3 scripts/fetch_plugin.py <Plugin-Name> --out <Zielordner>
   ```

   Das Skript prüft den Namen gegen den Katalog, lädt das gepinnte Release-ZIP (`v500.00.0`) von GitHub, lehnt Pfad-Traversal/Symlinks ab und begrenzt Größe und Dateizahl. Mit `--list` werden die Plugins aufgelistet. Alternativ kannst du das Plugin im Upstream-Repository bzw. über die Release-Assets beziehen. Wenn kein Netzwerk verfügbar ist oder der Download scheitert, sage ehrlich, welche Dateien fehlen, und arbeite nur mit den bereitgestellten Unterlagen; erfinde keine Plugin-Inhalte und behaupte keinen erfolgreichen Download.
4. **Skills anwenden:** Lies die `README.md` des Plugins sowie den Hauptskill unter `skills/<name>/SKILL.md` und die darin referenzierten Dateien (`references/`, `assets/`). Folge dem Hauptworkflow des Plugins; lade Spezialskills nur bei Bedarf. Wende zusätzlich die Regeln aus `references/claude-rules.md` und `references/zitierweise.md` an, auch wenn eine Upstream-Datei älter ist. Optional können heruntergeladene Plugins/Referenzen mit dem Standard-Skill `rag-example` lokal indexiert und durchsucht werden (Details in dessen `SKILL.md`).
5. **Ergebnis liefern:** Kurze Schlussfolgerung voranstellen, dann rechtliche Prüfung/Begründung, Handlungsempfehlung, Risiken/offene Punkte und ein Quellenverzeichnis mit verifizierten Nachweisen. Weise auf fehlende Belege und Unsicherheiten hin; keine Rechtsberatung als gesicherte Zusage darstellen.

## Provenance und Lizenz

Die übernommenen Regeln, Referenzen, Katalog- und Lizenzdateien stammen aus `Klotzkette/claude-fuer-deutsches-recht` (Stand `v500.00.0` / Basisversion `v500.0.0`, Branch `main`). Eigene Beiträge des Upstream-Projekts stehen nach Wahl unter **Apache-2.0 OR MIT**; die Vorlage `anthropics/claude-for-legal` steht unter Apache-2.0. Die vollständigen Hinweise liegen in [LICENSE](LICENSE), [LICENSE-APACHE](LICENSE-APACHE), [LICENSE-MIT](LICENSE-MIT) und [NOTICE](NOTICE). Für übernommenes Material gelten zusätzlich die Hinweise in den jeweiligen Upstream-Dateien.
