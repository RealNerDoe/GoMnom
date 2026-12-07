# ADR 0004: Trunk-Branch `canon` und Releases

- **Status:** Angenommen
- **Datum:** 2026-12-02

## Kontext

Es gibt eine einzige unterstützte Release-Linie. Langlebige Versionsbranches würden Pflegeaufwand ohne Nutzen erzeugen.

## Entscheidung

- **`canon`** ist der einzige langlebige Branch und der Standard-Branch („kanonisch“: der maßgebliche Stand).
- Gearbeitet wird in kurzlebigen Branches (`feat/…`, `fix/…`, `docs/…`, `chore/…`), die per Pull Request nach grüner CI gemergt werden.
- **Releases sind signierte Tags** auf `canon` ohne `v`-Präfix: `0.3.0`, `1.0.0-rc1`, `1.0.0`.
- Jeder Push auf `canon` veröffentlicht `ghcr.io/realnerdoe/gomnom:edge` und `:sha-<commit>` zum Testen, dazu `nerdoe/gomnom:edge` auf Docker Hub.
- Ein Release-Tag veröffentlicht `X.Y.Z`, `X.Y`, `X` (ab 1.0) und `latest` auf GHCR und Docker Hub; Vorabversionen erhalten nur ihren exakten Tag.
- Ein Wartungsbranch wird nur dann aus einem Tag erzeugt, wenn eine Korrektur für eine ältere Linie wirklich gebraucht wird.

## Konsequenzen

- Keine Versionsbranches, die umgestellt oder umgehängt werden müssen.
- Wer Stabilität will, folgt einem Versions-Tag; `edge` dient nur zum Testen.
