# ADR 0001: Namen und Konventionen

- **Status:** Angenommen
- **Datum:** 2026-12-02

## Kontext

Frühe Planungsdokumente nutzten mehrere Arbeitsnamen. Werkzeuge, Konfiguration und Images brauchen vor dem ersten Release einheitliche Bezeichner, und manche Registries haben eigene Regeln (GHCR verlangt kleingeschriebene Image-Namen).

## Entscheidung

| Element                          | Wert                                                             |
| -------------------------------- | ---------------------------------------------------------------- |
| Projektname                      | GoMnom                                                           |
| Go-Modul                         | `github.com/RealNerDoe/GoMnom` (Schreibweise wie das Repository) |
| Binary und Befehlsverzeichnis    | `gomnom`, `cmd/gomnom/`                                          |
| Konfigurationspräfix             | `GOMNOM_`                                                        |
| Datenbankdatei                   | `/data/gomnom.db` im Container                                   |
| Images                           | `ghcr.io/realnerdoe/gomnom`, `nerdoe/gomnom` (Docker Hub)        |
| Session-Cookie (später)          | `__Host-gomnom_session`                                          |
| Präfix für Agent-Tokens (später) | `gmn_` (macht geleakte Tokens für Secret-Scanner erkennbar)      |
| Problem-Type-URIs                | `urn:gomnom:problem:<slug>`                                      |

Code, Kommentare, Bezeichner und Commit-Messages sind englisch; Commits folgen Conventional Commits. Texte für Nutzer gibt es auf Deutsch und Englisch. Dokumentation: eine englische README im Root sowie `docs/en` und `docs/de` mit identischer Struktur.

## Konsequenzen

- Image-Namen werden in Workflows und Compose ausdrücklich kleingeschrieben, statt sie aus dem Repository-Namen abzuleiten.
- Der Modulpfad mit Großbuchstaben ist gültig; der Go-Modul-Proxy maskiert ihn intern.
