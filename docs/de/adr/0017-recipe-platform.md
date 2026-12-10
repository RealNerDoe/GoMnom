# ADR 0017: Anbindung an eine Rezeptplattform

- **Status:** Vorgeschlagen
- **Datum:** 2026-12-10

## Kontext

Geplant ist eine eigene Webplattform, die Rezepte anbietet; zunächst erzeugt und kuratiert mit KI, später eventuell auch mit Einreichungen von Nutzern. Dort registrieren sich Leute. Von der Plattform aus wollen sie ein Rezept mit einem Klick an ihren GoMnom-Haushalt schicken und, wenn mehrere verbunden sind, den Haushalt auswählen.

GoMnom wird selbst betrieben und läuft oft im Heimnetz, hinter einem Router oder einem VPN. Ein Server im Internet erreicht die meisten Instanzen nicht, die Instanzen erreichen aber das Internet. Außerdem verspricht GoMnom, dass Haushaltsdaten auf der Instanz bleiben und es keine Telemetrie gibt ([Datenschutz](../privacy.md)).

Die Plattform ist ein eigenes Projekt mit eigenem Repository und eigenem Betrieb. Diese ADR beschreibt nur die Seite von GoMnom: verbinden, empfangen, importieren und trennen.

## Entscheidung

### Aus, solange nicht eingestellt

- Neue Einstellung **`GOMNOM_RECIPE_PLATFORM_URL`** (https; standardmäßig leer). Ohne sie gibt es die Funktion nicht: keinen Menüpunkt, keinen Endpunkt, keine Verbindung nach außen. So kann GoMnom 1.1 erscheinen, bevor die Plattform läuft.
- Ist sie gesetzt, entscheidet jeder Haushalt selbst. Verbinden dürfen Owner und Admins (`household:update`).

### Verbinden: OAuth im Browser

- GoMnom ist ein **öffentlicher OAuth-Client** der Plattform (Authorization Code mit PKCE, OAuth 2.1). *Haushalt → Integrationen → Rezeptplattform → Verbinden* schickt den Browser zur Plattform. Wer dort angemeldet ist, bestätigt; sonst meldet man sich **auf der Seite der Plattform selbst** an. Danach kehrt der Browser zur Instanz zurück, die den Code gegen Tokens tauscht.
- Das funktioniert im Heimnetz, weil der Browser sowohl die Plattform als auch die Instanz erreicht.
- GoMnom **fragt nie nach dem Passwort der Plattform**. Ein Formular für Plattform-Zugangsdaten in GoMnom wurde verworfen: Auf Instanzen, die jemand anderes betreibt, ginge das Passwort durch fremde Hände, es gewöhnt Leute daran, Passwörter in fremde Seiten einzugeben, es scheitert an Zwei-Faktor-Anmeldung auf der Plattform, und OAuth 2.1 kennt diesen Weg nicht mehr.
- Für Instanzen ohne PWA (`GOMNOM_UI_ENABLED=false`) ist der **Gerätecode** (RFC 8628) der Ausweichweg: Die CLI zeigt einen Code, der auf der Plattform bestätigt wird.
- Beim Verbinden bekommt der Haushalt auf der Plattform eine Bezeichnung (Standard: der Haushaltsname, änderbar). Sie zeigt die Plattform bei der Auswahl des Ziels.
- Eine Verbindung pro Haushalt. Das Token darf nur den eigenen Eingang des Haushalts auf der Plattform lesen und den Empfang bestätigen; die Plattform kann nichts in GoMnom schreiben.

### Empfangen: GoMnom holt ab

- Die Plattform führt einen **Eingang pro verbundenem Haushalt** (eine Tabelle mit den Zuständen ausstehend, zugestellt, bestätigt).
- GoMnom hat eine Hintergrundschleife im selben Prozess, wie Scheduler und KI-Worker. Für jeden verbundenen Haushalt hält sie eine HTTPS-Anfrage offen (**Long Polling**, etwa 60 Sekunden): Liegt etwas an, antwortet die Plattform sofort, sonst fragt GoMnom erneut. Bei Fehlern wartet sie bis zu einige Minuten. Nötig ist nur Port 443 nach außen; kein Broker, kein weiterer Container.
- Zustellung **mindestens einmal**: GoMnom bestätigt erst, wenn das Rezept gespeichert ist, und erkennt eine wiederholte Zustellung an Rezept-ID und Version der Plattform, sodass nichts doppelt entsteht.
- Ein Message Broker wie RabbitMQ zwischen Plattform und Instanzen wurde verworfen: ein aus dem Internet erreichbarer Broker mit Zugangsdaten pro Instanz ist mehr Angriffsfläche und Betrieb, AMQP-Ports sind in Heim- und Firmennetzen oft gesperrt, und für wenige Rezepte pro Tag und Haushalt reicht eine Tabelle.

### Importieren

- Jedes empfangene Rezept wird wie ein Import geprüft und als **unabhängige Kopie** im Haushalt gespeichert (Herkunft `platform`), mit Quelle (Link zur Plattform) und Lizenz sowie einem Hinweis, wenn es von KI erzeugt wurde.
- Zutaten: Eingebaute bleiben; andere werden über den Namen zugeordnet oder zu nicht zugeordneten Zeilen, wie beim Teilen ([ADR 0015](0015-recipe-sharing.md)). Es entstehen keine Zutaten.
- Die Kopie folgt den Regeln des Haushalts wie jedes Rezept, insbesondere Allergien und Ausschlüssen.
- Grenzen pro Verbindung: Rezeptgröße wie beim Import, höchstens 50 Rezepte pro Tag; darüber hinaus warten die Zustellungen.
- Das Aktivitätsprotokoll erfasst Verbinden, Trennen und jedes empfangene Rezept.

### Trennen

- In GoMnom: *Trennen* widerruft das Token bei der Plattform (RFC 7009) und löscht es lokal.
- Auf der Plattform: Wird die Verbindung dort widerrufen, beantwortet sie die nächste Anfrage mit `401`; GoMnom zeigt die Verbindung dann als getrennt.
- Wird der Haushalt gelöscht, verschwindet die Verbindung; GoMnom versucht, das Token zu widerrufen.

### Speicherung und Geheimnisse

- Neue Tabelle `platform_links`: Haushalt, Bezeichnung, Kontoname auf der Plattform zur Anzeige, verschlüsselte Refresh- und Access-Tokens, Zustand, verbunden seit, letzter Kontakt, letzter Fehler.
- Die Tokens werden mit dem Instanzschlüssel verschlüsselt, der auch die TOTP-Geheimnisse schützt ([ADR 0016](0016-two-factor-authentication.md)); die Doku nennt ihn dann den geheimen Schlüssel der Instanz.
- Die IDs empfangener Rezepte werden pro Haushalt für die Erkennung von Doppelten aufbewahrt.

### Was die Plattform erfährt

- Dass ein Haushalt verbunden ist, unter der Bezeichnung vom Verbinden, und welches Konto ihn verbunden hat.
- Die IP-Adresse der Instanz und die Zeiten ihrer Anfragen.
- Welche Rezepte geschickt wurden und dass sie angekommen sind.
- **Sonst nichts**: Keine Rezepte, Pläne, Bewertungen oder Mitglieder des Haushalts verlassen die Instanz. [Datenschutz](../privacy.md) beschreibt das.

### Ohne Internet

- Die Plattform bietet jedes Rezept als Datei im Importformat von GoMnom an; *Rezepte → Importieren* liest sie ein.
- Öffentliche Rezeptseiten mit schema.org-Daten lassen sich wie bisher per URL importieren.

### Schnittstellen

- Neue Endpunkte in der OpenAPI-Spezifikation (ADR 0003): Zustand der Verbindung des Haushalts, Verbinden starten (liefert die Adresse bei der Plattform), Callback, Trennen.
- Die API der Plattform (Metadaten des Autorisierungsservers, Eingang, Empfangsbestätigung, Widerruf) bekommt eine eigene, versionierte Spezifikation im Projekt der Plattform; GoMnom nennt die unterstützte Version und lehnt unpassende mit einer klaren Meldung ab.

## Konsequenzen

- Rezepte lassen sich mit einem Klick von der Plattform an den eigenen Haushalt schicken, auch bei Instanzen im Heimnetz.
- GoMnom bekommt seine erste optionale, ausgehende Verbindung zu einem zentralen Dienst. Sie ist standardmäßig aus, gilt pro Haushalt und beschränkt sich auf das Empfangen von Rezepten.
- Neue Angriffsfläche: der Callback, gespeicherte Tokens und importierte Inhalte. Empfangene Rezepte sind nicht vertrauenswürdige Eingaben und durchlaufen dieselbe Prüfung wie jeder Import. Tests auf allen Ebenen; Teil jedes Sicherheitsreviews.
- Die Plattform muss existieren und ihre API stabil halten; ohne sie bleibt die Funktion verborgen.
- Die Maintainer-Statistiken (ADR 0014) zählen empfangene Rezepte über die Herkunft `platform`.
- [Rollen](../roles.md), [Datenschutz](../privacy.md), [Betrieb](../operations.md) und die [Beispiel-.env](../dotenv.md) beschreiben die Einstellung, das Recht und was die Plattform erfährt.

## Verworfene Alternativen

- **Die Plattform schickt in die Instanz:** verworfen. Die meisten Instanzen sind aus dem Internet nicht erreichbar, und die Plattform hielte Schreibrecht auf jeden verbundenen Haushalt.
- **Plattform-Zugangsdaten in GoMnom:** verworfen (siehe *Verbinden*).
- **Message Broker (RabbitMQ):** verworfen (siehe *Empfangen*).
- **Nur Links und URL-Import, keine Verbindung:** bleibt als Ausweichweg; braucht kein Konto, aber auch kein Senden mit einem Klick.
