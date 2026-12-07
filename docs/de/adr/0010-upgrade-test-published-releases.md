# ADR 0010: Upgrade-Test nur gegen veröffentlichte Releases

- **Status:** Vorgeschlagen
- **Datum:** 2026-12-07

## Kontext

Der CI-Schritt „backup and restore across an upgrade“ (`scripts/upgrade-test.sh`) startet das vorige Release aus `docker.io/nerdoe/gomnom:<tag>`, lässt es Daten und ein Backup schreiben und prüft, dass der getestete Build beides wiederherstellt und migriert. Als vorheriges Release gilt der neueste Release-Tag des Repos vor der getesteten Version.

Ein Tag existiert, sobald er gepusht ist; sein Image erscheint auf Docker Hub aber erst, wenn der Publish-Job des CI-Laufs für den Tag fertig ist, etwa 15 Minuten später. Jeder Pull Request, dessen CI in diesem Zeitfenster läuft, nimmt den neuen Tag, kann dessen Image nicht laden und schlägt fehl, obwohl an der Änderung nichts falsch ist. So ging es dem ersten Dependabot-Pull-Request direkt nach `1.0.0-rc1`; ein erneuter Lauf behob es.

## Entscheidung

- Der Upgrade-Test nimmt als vorheriges Release den neuesten Release-Tag vor der getesteten Version, **dessen Image veröffentlicht ist**. Das prüft er vor dem Laden mit `docker manifest inspect`.
- Tags ohne veröffentlichtes Image überspringt er mit einem Hinweis im Log (`upgrade test: 1.2.0 not published yet, using 1.1.0`).
- Hat kein früheres Release ein veröffentlichtes Image, wird der Test mit Hinweis übersprungen, wie schon heute, wenn es gar kein früheres Release gibt.
- Die Reihenfolge der Versionen bleibt: Release Candidates kommen vor ihrem Release (`1.0.0-rc1` < `1.0.0`).

## Konsequenzen

- Pull Requests schlagen nicht mehr fehl, weil gleichzeitig ein Release veröffentlicht wird; kein Neustarten von Hand.
- Ein Tag, dessen Publish-Job fehlgeschlagen ist, wird in Pull Requests stillschweigend übersprungen. Der Fehler ist aber schon als roter CI-Lauf des Tags selbst sichtbar, er bleibt also nicht verborgen.
- Solange `DOCKERHUB_ENABLED` nicht `true` ist, kommen keine neuen Images auf Docker Hub; der Test weicht dann auf ältere veröffentlichte Releases aus oder wird übersprungen. GHCR zu nutzen bräuchte eine Registry-Anmeldung im e2e-Job und bleibt bewusst außen vor.
- Erwogene Alternativen: von Hand neu starten (geht, verlangt aber bei jedem Release Aufmerksamkeit); im Test auf das Image warten (verzögert Pull Requests um bis zu 15 Minuten); Tags ignorieren, die jünger als eine feste Zeit sind (rät, statt zu prüfen).
