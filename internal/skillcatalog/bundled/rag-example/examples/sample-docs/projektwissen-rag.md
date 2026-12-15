# RAG-Beispiel: Projektwissen

Dieses Dokument beschreibt den RAG-Beispielworkflow.

1. Der Index zerlegt Dateien in überlappende Chunks und speichert Pfad, Zeilenbereich und Überschrift.
2. Die Suche bewertet Chunks lokal mit BM25. Optional kann ein Embeddings-Endpunkt für hybride Suche genutzt werden.
3. Der Agent erhält einen Kontextblock mit Quellenangaben, generiert die Antwort und zitiert die Belege als [1], [2].
4. Nicht belegte Aussagen dürfen nicht als durch den Kontext belegt dargestellt werden; fehlende Belege sind klar zu kennzeichnen.
