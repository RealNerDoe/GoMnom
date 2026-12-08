# ADR 0014: System-Maintainer auf eigenem Port

- **Status:** Angenommen
- **Datum:** 2026-12-08

## Kontext

Betreiber verwalten eine Instanz nur über die CLI im Container (`gomnom user …`, `gomnom household …`, siehe [Rollen](../roles.md)). Das reicht für eine Familie, aber nicht mehr für eine Instanz mit vielen Haushalten:

- Jede Auskunft („Wer ist in welchem Haushalt?“, „Ist das Konto gesperrt?“) braucht Shell-Zugriff auf den Server.
- `user list` und `household list` zeigen nur Anzahlen, nicht, wer in welchem Haushalt welche Rolle hat.
- Es gibt keinen Überblick über Speicher, KI-Verbrauch, fehlgeschlagene Aufträge oder den Zustand von Push und E-Mail.

Gleichzeitig verspricht GoMnom, dass nur Mitglieder die Daten eines Haushalts sehen ([Datenschutz](../privacy.md)), und der Betreiber steht außerhalb aller Haushaltsrollen. Eine Verwaltungsoberfläche darf dieses Versprechen nicht aufweichen und darf kein neuer Weg sein, über die Haushaltsoberfläche an erweiterte Rechte zu kommen.

## Entscheidung

### Eigener Dienst, eigener Port

- Der Maintainer-Bereich ist ein **eigener HTTP-Server im selben Prozess** mit eigenem Listener: `GOMNOM_MAINTAINER_LISTEN_ADDR`, zum Beispiel `:8081` im Container. **Ohne den Wert ist er aus**; das ist der Standard.
- GoMnom startet nicht, wenn die Adresse mit `GOMNOM_LISTEN_ADDR` oder `GOMNOM_METRICS_LISTEN_ADDR` übereinstimmt. Vorbild ist der eigene Listener für Metriken.
- Die beiden Server **teilen keine Routen**: Der Maintainer-Listener liefert weder die PWA noch `/api/v1`, `/mcp` oder `/oauth/` aus, und der normale Listener kennt keine Maintainer-Pfade. Gemeinsam ist nur die Service-Schicht, und auch die nur über eigene, eng geschnittene Funktionen (`service.Maintainer…`).
- Empfohlen ist, den Port **nicht öffentlich** zu machen: im Compose-Beispiel nur an `127.0.0.1` gebunden, erreichbar per SSH-Tunnel, VPN oder aus dem Heimnetz. Wer ihn über einen Reverse Proxy veröffentlicht, nimmt einen eigenen Hostnamen und schränkt die Quelladressen ein; die Doku beschreibt beides.

### Eigene Identitäten

- Maintainer sind **keine Haushaltskonten**. Sie stehen in einer eigenen Tabelle `maintainers` ohne Verbindung zu `users` und melden sich nur am Maintainer-Port an.
- Angelegt, aufgelistet, entfernt und zurückgesetzt werden sie **nur per CLI**: `gomnom maintainer create|list|remove|reset --name …`. Es gibt keinen Weg, über eine Weboberfläche einen Maintainer anzulegen oder ein Konto hochzustufen.
- Anmeldung mit **Passwort (Argon2id) und TOTP, beides Pflicht**. TOTP statt Passkey, weil der Port oft über `http://` im Heimnetz erreicht wird, wo WebAuthn nicht verfügbar ist. Passkeys können später dazukommen. Die TOTP-Prüfung ist dieselbe wie für Konten (ADR 0016).
- Rate-Limit und Sperre nach wiederholten Fehlversuchen pro Name und pro Adresse.

### Sitzungen und Browser-Schutz

- Eigene Sitzungstabelle, eigenes Cookie `gomnom_maintainer` (`HttpOnly`, `SameSite=Strict`, `Secure` bei https). Leerlauf 30 Minuten, höchstens 8 Stunden.
- Cookies trennen nicht nach Port: Der Browser schickt die Cookies der PWA auch an den Maintainer-Port und umgekehrt. Deshalb **ignoriert jeder Server die Cookies des anderen**; Sitzungen der PWA gelten am Maintainer-Port nie, und Maintainer-Sitzungen gelten nie an der PWA.
- Seiten auf demselben Host mit anderem Port zählen für `SameSite` als dieselbe Site. Jedes Formular trägt daher ein **CSRF-Token**, und jede ändernde Anfrage braucht einen `Origin`, der genau der Maintainer-Adresse entspricht.
- Strikte Content Security Policy (`default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'`).

### Oberfläche

- **Serverseitig gerenderte Seiten** (`html/template`) mit Formularen, ohne JavaScript und ohne Bundle der PWA. Weniger Code und keine gemeinsame Angriffsfläche mit der PWA.
- Die Seiten sind kein Teil der OpenAPI-Spezifikation (ADR 0003): Sie haben keine externen Clients, und eine JSON-API wäre zusätzliche Fläche ohne Nutzen. Wird später eine Maschinen-Schnittstelle gebraucht, bekommt sie eine eigene Spezifikation.
- Zweisprachig (Deutsch, Englisch) nach der Sprache des Browsers.

### Was Maintainer sehen und tun

- **Konten:** E-Mail, Name, Status, Anlagedatum, letzte Anmeldung, Haushalte mit Rolle. Sperren und entsperren.
- **Haushalte:** Name, Mitglieder mit Rolle, Anzahl der Rezepte, Anlagedatum, letzte Aktivität, KI-Verbrauch im laufenden Monat. Löschen mit Bestätigung durch den genauen Namen, wie in der CLI.
- **Instanz:** Version, Datenbankgröße, Zustand von SMTP und Web Push, offene und fehlgeschlagene KI-Aufträge, verbundene KI-Apps (Anzahl je App, ohne Inhalte).
- **Statistik über Rezepte**, nur als Zahlen über alle Haushalte: Anzahl, häufigste Tags, häufigste Import-Domains, Herkunft (manuell, Import, Agent, geteilt). **Ein Wert erscheint nur, wenn mindestens fünf Haushalte zu ihm beitragen**; kleinere Gruppen werden als „weitere“ zusammengefasst.

### Was Maintainer bewusst nicht können

- **Keine Inhalte** der Haushalte: keine Rezepte, Pläne, Abstimmungen, Einkaufslisten, Bewertungen, Allergien, Ausschlüsse oder Notizen.
- **Kein Anmelden als** eine Person (Impersonation) und kein Zugriff auf Sitzungen oder Tokens.
- **Keine Rollen in Haushalten** vergeben oder ändern und keine E-Mail-Adressen ändern.
- **Keine Passwörter setzen.** Dafür bleibt `gomnom user set-password` in der CLI; eine Person mit Passkey oder Wiederherstellungscodes hilft sich selbst.

### Protokoll und Benachrichtigung

- Jede Anmeldung und jede Aktion steht in einem eigenen **Maintainer-Protokoll** (Tabelle `maintainer_audit`): wer, was, wann, von welcher Adresse. Die Maintainer-Oberfläche zeigt es; es lässt sich nicht bearbeiten.
- Wird ein Konto gesperrt oder entsperrt oder ein Haushalt gelöscht, bekommen die Betroffenen eine E-Mail (falls SMTP eingerichtet ist), und die Aktion steht in ihrem Aktivitätsprotokoll als „durch die Instanzverwaltung“.
- Die HTTP-Metriken tragen eine eigene Route `maintainer`, ohne Pfade mit IDs.

### Erwogene Alternativen

- **Ein Merkmal an einem normalen Konto, Verwaltung in der PWA:** abgelehnt. Jede Schwäche in der PWA, in Sitzungen oder in der Rollenprüfung würde direkt zu Instanzrechten führen.
- **Eigener Prozess oder eigenes Binary:** abgelehnt. SQLite erlaubt nur einen Schreiber pro Datei (ADR 0002), und ein zweiter Container verdoppelt Betrieb und Updates. Ein eigener Listener im selben Prozess trennt den Netzwerkzugang genauso.
- **JSON-API mit eigener Vue-Oberfläche:** abgelehnt, weil mehr Code und eine größere Angriffsfläche ohne Gewinn für wenige Nutzer.

## Konsequenzen

- Instanzen mit vielen Haushalten lassen sich ohne Shell betreuen. Kleine Instanzen ändern nichts; ohne `GOMNOM_MAINTAINER_LISTEN_ADDR` gibt es den Bereich nicht.
- Neue Angriffsfläche: Anmeldung mit TOTP, Sitzungen, CSRF, die Trennung der Cookies und die Rechtegrenze der Maintainer-Funktionen. Sie brauchen eigene Tests (Service, HTTP, ein E2E-Ablauf) und gehören zu jedem künftigen Sicherheitsreview, insbesondere der Nachweis, dass keine Route des normalen Listeners Maintainer-Funktionen erreicht und umgekehrt.
- Neue Migration für `maintainers`, Maintainer-Sitzungen und `maintainer_audit`. Bestehende Tabellen ändern sich nicht.
- Container-Image und Compose-Beispiel bekommen den zusätzlichen Port, standardmäßig nur an `127.0.0.1` veröffentlicht.
- [Rollen](../roles.md), [Datenschutz](../privacy.md) und [Betrieb](../operations.md) beschreiben die neue Rolle, was sie sieht und wie man den Port absichert.
- Die kleine CLI-Ergänzung `gomnom user list --households` (Konten mit Haushalten und Rollen) ist unabhängig davon und kann vorher kommen.
