# ADR 0005: Lizenz, SPDX-Header und Inhaltslizenzen

- **Status:** Angenommen
- **Datum:** 2026-12-02

## Entscheidung

- Der Code steht unter der **Mozilla Public License 2.0**. Ihr dateibezogenes Copyleft hält Änderungen an GoMnom-Dateien offen und erlaubt zugleich die Kombination mit Code unter anderen Lizenzen.
- Jede Quelldatei beginnt mit einem SPDX-Kommentar: `SPDX-License-Identifier: MPL-2.0` (Go, TypeScript, Vue, JavaScript, SQL, YAML, CSS, Shell, Dockerfile, Makefile, HTML). Ausnahmen: JSON-Dateien (keine Kommentare), erzeugte Dateien, binäre Assets und Markdown-Dokumentation, die durch die Lizenz des Repositorys abgedeckt sind.
- Urhebervermerk: „Copyright The GoMnom Authors“ in der README. Keine Copyright-Zeilen pro Datei.
- Beiträge nutzen das Developer Certificate of Origin (`git commit -s`); es gibt kein CLA.
- **Seed-Rezepte**, die mit GoMnom ausgeliefert werden, werden für das Projekt geschrieben und unter **CC0 1.0** veröffentlicht, damit Haushalte sie frei nutzen und ändern können. Rezepte von fremden Websites werden nie committet.
- **Abhängigkeiten** müssen mit MPL-2.0 vereinbar sein (MIT, BSD, Apache-2.0, ISC, MPL). GPL/AGPL-Komponenten dürfen nur als separat betriebene Dienste genutzt, nie eingebunden werden.
- Container-Images tragen `org.opencontainers.image.licenses=MPL-2.0` und `org.opencontainers.image.source` sowie eine SBOM mit den Lizenzen der Drittkomponenten.
