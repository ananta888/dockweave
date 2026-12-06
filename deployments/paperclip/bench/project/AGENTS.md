# Benchmark-Projekt

Kleine, deterministisch geprüfte Aufgaben für ein Agenten-Team.

- `tasks/<name>.py`: eine Aufgabe pro Modul. Der Docstring ist die Spezifikation; ersetze das
  `raise NotImplementedError` durch eine Implementierung.
- `tests/test_<name>.py`: die Tests. **Nicht ändern** – das Gate prüft ihre Prüfsummen.
- `data/`: Eingaben für Decision-Aufgaben, `results/`: deine Ergebnisdateien (JSON).
- Prüfen: `python3 -m unittest tests.test_<name>` für eine Aufgabe, `python3 check.py` für alles (das ist auch das
  Gate, das nach `STATUS: DONE` automatisch läuft; nur wenn es grün ist, gilt die Aufgabe als erledigt).
- Nur die Standardbibliothek von Python verwenden, keine Pakete installieren.
