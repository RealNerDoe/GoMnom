# ADR 0003: Spec-first OpenAPI mit Codegenerierung

- **Status:** Angenommen
- **Datum:** 2026-12-02

## Kontext

Die API ist die zentrale Schnittstelle: PWA, lokaler KI-Agent und Drittsysteme nutzen sie. Handgeschriebene Server und Clients laufen der Dokumentation davon.

## Entscheidung

- `api/openapi.yaml` (OpenAPI 3.1) wird zuerst geschrieben und ist verbindlich.
- Der Go-Server-Code wird mit **oapi-codegen v2** (`std-http-server`, `strict-server`, `models`) nach `internal/httpapi/api.gen.go` erzeugt, auf Basis des `http.ServeMux` der Standardbibliothek. Das Werkzeug ist in `go.mod` fixiert (`go tool oapi-codegen`).
- TypeScript-Typen erzeugt **openapi-typescript** nach `web/src/api/schema.d.ts`; die PWA ruft die API über **openapi-fetch** auf.
- Erzeugte Dateien werden committet. Die CI erzeugt sie neu und schlägt bei jeder Abweichung fehl.
- Die Spec wird mit Redocly CLI (Regeln `recommended`) geprüft. Jede Operation gibt `security` ausdrücklich an; öffentliche Endpunkte nutzen `security: []`.
- oapi-codegen unterstützt OpenAPI 3.1 nur teilweise. Die Spec bleibt daher bei einer konservativen Teilmenge (keine Mehrfachtyp-Unions außer `[T, "null"]`, diskriminierte Unions mit `oneOf` + `const` nur wo nötig). Fehlt eine Funktion, kann ein Overlay das Dokument für die Generierung auf 3.0 herabstufen.
- Fehler sind RFC 9457 Problem Details mit Type-URIs `urn:gomnom:problem:<slug>`. 404 und 405 unterhalb von `/api/` werden in Problems umgewandelt, sodass API-Clients nie HTML oder Klartext erhalten.
- Die Validierung von Anfragen liegt im Domänencode und wird durch Vertragstests abgedeckt statt durch eine generische Validierungs-Middleware.

## Konsequenzen

- Eine API-Änderung ist immer zuerst eine Spec-Änderung, gefolgt von `make generate web-gen`.
- Das ausgelieferte Dokument liegt für Agenten und Integrationen unter `/api/v1/openapi.yaml`.
