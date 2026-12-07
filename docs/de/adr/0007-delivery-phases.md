# ADR 0007: Umsetzung in Phasen und Veröffentlichung der Images

- **Status:** Angenommen
- **Datum:** 2026-12-02

## Entscheidung

- Der vollständige geplante Umfang wird umgesetzt; es gibt kein reduziertes MVP. Das Risiko eines langen Wegs bis 1.0 begrenzt eine strikte Reihenfolge der Phasen (0 Fundament · 1 Identität und Haushalte · 2 Rezepte und Katalog · 3 Zyklus und Abstimmung · 4 Planung und Kalender · 5 Einkauf und Vorrat · 6 KI · 7 Benachrichtigungen · 8 Bewertungen und Empfehlungen · 9 Härtung und 1.0).
- Jede Phase ist ein vertikales Inkrement (API, Logik, Speicherung, PWA-Ansicht, Tests) und endet mit einer Vorabversion `0.N.0`.
- Funktionen, die sich erst mit echten Daten lohnen (z. B. der Empfehlungsmix), werden hinter Schaltern pro Haushalt ausgeliefert.
- Generische Abstraktionen folgen der ersten funktionierenden konkreten Umsetzung, nicht umgekehrt.
- Der Fortschritt steht in `docs/implementation-status.md`.
- **Images** werden pro Commit einmal für amd64 und arm64 gebaut und mit SBOM und Provenance veröffentlicht. GHCR erhält jeden `canon`-Build (`edge`, `sha-…`) und alle Releases; Docker Hub erhält Release-Tags und `edge`.
