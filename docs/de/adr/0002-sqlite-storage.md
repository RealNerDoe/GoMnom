# ADR 0002: SQLite mit Schreib- und Lese-Pool

- **Status:** Angenommen
- **Datum:** 2026-12-02

## Kontext

GoMnom wird selbst betrieben, oft auf kleinen Rechnern wie einem Raspberry Pi, und darf keine externe Datenbank voraussetzen. Korrektheit zählt mehr als Durchsatz: Stimmen, Finalisierungen und Job-Leases müssen genau einmal wirken, auch über Neustarts hinweg.

## Entscheidung

- **SQLite** über den reinen Go-Treiber `modernc.org/sqlite` (kein cgo, statisches Binary, einfaches Cross-Compiling für arm64).
- Pragmas: `journal_mode=WAL`, `foreign_keys=ON`, `busy_timeout=10000`, `synchronous=NORMAL`; Tabellen nutzen `STRICT`.
- **Zwei Pools auf einer Datei:** ein Schreib-Pool mit genau einer Verbindung, der jede Transaktion mit `BEGIN IMMEDIATE` beginnt, und ein Lese-Pool (2–8 Verbindungen) mit `query_only=1`. Ein einzelner Schreiber serialisiert alle Schreibzugriffe im Prozess und vermeidet Lock-Upgrades; WAL lässt Lesezugriffe parallel laufen, ohne Schreibzugriffe zu blockieren.
- **Keine Netzwerk-I/O in Schreibtransaktionen.** Externe Wirkungen (Benachrichtigungen, Provider-Aufrufe) laufen über eine transaktionale Outbox und danach.
- **Genau einmal durch Constraints**, nicht durch Sperren: Zustandsübergänge sind Compare-and-Set-Updates (`UPDATE … WHERE status = ?`), Entscheidungen haben eindeutige Schlüssel, sodass eine Wiederholung das gespeicherte Ergebnis liest, statt es zu wiederholen.
- **Migrationen:** eingebettete, geordnete Dateien `NNNN_name.sql`, angewendet von einem kleinen eigenen Runner. Jede angewendete Migration wird mit SHA-256-Prüfsumme gespeichert; eine geänderte oder fehlende Migration und eine Datenbank, die neuer als das Binary ist, verhindern den Start. Vor der Migration einer bestehenden Datenbank wird ein Backup geschrieben. Migrationen, die Tabellen neu aufbauen, beginnen mit `-- gomnom:no-foreign-keys`; sie laufen ohne Fremdschlüsselprüfung (die sich innerhalb einer Transaktion nicht ändern lässt) und müssen vor dem Commit `PRAGMA foreign_key_check` bestehen.
- **Backups** nutzen `VACUUM INTO` (konsistent im laufenden Betrieb, Rechte 0600). Die Wiederherstellung prüft Integrität und Schemaversion und behält die ersetzte Datei.
- **Ein Prozess pro Datenbank**, erzwungen durch ein `flock` auf `<db>.lock`. Migrate und Restore nehmen dieselbe Sperre.

## Konsequenzen

- Horizontale Skalierung ist nicht möglich; sie ist kein Ziel.
- In-Memory-Datenbanken werden nicht unterstützt (die beiden Pools sähen unterschiedliche Datenbanken); Tests nutzen temporäre Dateien.
- Schreibende Transaktionen müssen kurz bleiben.
