# Datenschutz

GoMnom ist selbst gehostet: Alle Daten bleiben in der SQLite-Datenbank des Betreibers. Es gibt keine Telemetrie, kein Tracking und keine Ressourcen von Dritten in der App. Diese Seite beschreibt, was gespeichert wird, wer es sieht, was die Instanz verlässt und wie Mitglieder ihre Daten herausbekommen oder löschen. Sie beschreibt die Software; für den rechtmäßigen Betrieb (z. B. nach DSGVO) ist der Betreiber verantwortlich.

## Was gespeichert wird

| Daten                                                                                                                                                                                | Zweck                                          | Wer sie sieht                                                                                                           |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------- |
| Konto: E-Mail, Name, Sprache, Passwort-Hash (Argon2id), Passkeys (öffentliche Schlüssel), Authenticator-App (verschlüsseltes Geheimnis), Recovery-Codes (Hashes), OIDC-Verknüpfungen | Anmeldung                                      | das Mitglied; die E-Mail auch Owner und Admins seiner Haushalte                                                         |
| Sitzungen: Browser, Zeiten                                                                                                                                                           | Angemeldet bleiben                             | das Mitglied (*Konto*)                                                                                                  |
| Mitgliedschaften und Rollen                                                                                                                                                          | Haushalte                                      | der Haushalt                                                                                                            |
| Allergene und ausgeschlossene Zutaten je Konto (für alle Haushalte)                                                                                                                  | Harte Regel bei der Auswahl (Gesundheitsdaten) | nur das Mitglied; andere sehen, dass ein Rezept ausgeschlossen ist, nie wessen Regel                                    |
| Stimmen und Stichwahl                                                                                                                                                                | Wochenabstimmung                               | das Mitglied; während der Abstimmung sehen andere nur, wer fertig ist, danach nur Ergebnisse pro Gericht                |
| Abwesenheiten                                                                                                                                                                        | Portionen                                      | der Haushalt                                                                                                            |
| Bewertungen (Geschmack, Aufwand, Wiederholungswunsch) und private Kommentare                                                                                                         | Empfehlungen                                   | das Mitglied; der Haushalt sieht Zusammenfassungen ohne Namen; Kommentare bleiben privat                                |
| Ausdrückliche Vorlieben                                                                                                                                                              | Empfehlungen                                   | das Mitglied                                                                                                            |
| Rezepte, Pläne, Einkaufslisten, Vorrat, Preise                                                                                                                                       | Planung                                        | der Haushalt                                                                                                            |
| Rezept-Links (ADR 0015): Rezeptversion, Gültigkeit, wie oft genutzt; Token nur als Hash                                                                                              | Rezept teilen                                  | Owner und Admins; wer den Link hat und ein Konto auf der Instanz, sieht diese eine Rezeptversion und den Haushaltsnamen |
| Benachrichtigungseinstellungen, Push-Geräte (Endpunkt und Schlüssel des Browsers), Zustellprotokoll                                                                                  | Benachrichtigungen                             | das Mitglied                                                                                                            |
| KI-Aufträge und Verbrauch                                                                                                                                                            | Vorschläge                                     | der Haushalt                                                                                                            |
| Verbundene Apps: App-Name, Haushalt, Rechte, Zeiten; Tokens nur als Hashes                                                                                                           | KI-Apps (ADR 0013)                             | das Mitglied; Owner und Admins sehen die Verbindungen des Haushalts                                                     |
| Aktivitätsprotokoll (wer was geändert hat)                                                                                                                                           | Nachvollziehbarkeit                            | Owner und Admins; kontobezogene Einträge bleiben beim Betreiber                                                         |

Server-Logs enthalten IP-Adressen, Pfade und Request-IDs, aber nie Tokens, Passwörter oder Vorlieben. Backups enthalten alles oben Genannte; verschlüsselt aufbewahren.

## Was die Instanz verlässt

- **Web Push:** Nachrichten laufen über den Push-Dienst des Browsers (Google, Mozilla, Apple). Der Inhalt ist Ende-zu-Ende-verschlüsselt; der Dienst sieht nur Größe und Zeitpunkt. Nachrichten nennen Haushalt, Woche und Frist, nie Stimmen, Vorlieben oder Tokens.
- **E-Mail:** über den SMTP-Server des Betreibers, nur an bestätigte Adressen; gleiche Inhaltsregeln. Einladungs- und Bestätigungsmails enthalten ihren Link.
- **KI:** nur für Haushalte, die zustimmen. Ein lokaler Agent oder ein konfigurierter Anbieter erhält Woche, Ernährungsformen, Geräte, Portionen, Zeitziele, die Allergene aller Mitglieder zusammengefasst (ohne Namen), Titel gemochter und vorgeschlagener Rezepte, zusammengefasstes Feedback und den Zutatenkatalog. Nie Namen, E-Mail-Adressen, Stimmen, Kommentare oder IDs von Personen.
- **URL-Import:** Der Abruf einer Rezeptseite verrät der Seite die Adresse der Instanz.
- **Kalender-Feeds:** Wer die geheime URL kennt, liest die Gerichtsnamen der Pläne des Mitglieds.

## Export

- **Konto** (*Konto → Deine Daten*, `GET /api/v1/me/export`): alles über das Mitglied als JSON: Konto mit Allergenen und ausgeschlossenen Zutaten, Mitgliedschaften, Sitzungen, Passkey-Namen, ob und seit wann eine Authenticator-App eingerichtet ist, Stimmen, Abwesenheiten, Favoriten, Bewertungen mit Kommentaren, Vorlieben, Benachrichtigungseinstellungen, Geräte und Zustellungen, Kalender-Feeds, verbundene Apps, Aktivität. Geheimnisse (Hashes, Tokens, Schlüssel) bleiben draußen.
- **Haushalt** (Owner und Admins, *Haushaltsverwaltung → Allgemein → Haushaltsdaten*, `GET /api/v1/households/{id}/export`): Rezepte mit allen Versionen, Zyklen, Entscheidungen, Pläne, Einkaufslisten, Vorrat, Preise und Einstellungen; Mitglieder nur mit Name und Rolle; Bewertungen nur zusammengefasst. Keine E-Mail-Adressen, Stimmen, Kommentare oder Vorlieben der Mitglieder.

## Löschen

- **Konto** (*Konto → Konto löschen*, frische Anmeldung nötig): löscht das Konto mit Mitgliedschaften, Sitzungen, Passkeys, Authenticator-App, Stimmen, Bewertungen, Vorlieben, Geräten, Zustellungen, Kalender-Feeds und verbundenen Apps. Haushalte, in denen das Mitglied allein ist, werden mit allem darin gelöscht. Wer letzter Owner eines Haushalts mit weiteren Mitgliedern ist, überträgt zuerst den Besitz. Gemeinsame Inhalte (Rezepte, Pläne, Einkaufslisten) bleiben im Haushalt; sie behalten eine undurchsichtige Autoren-ID, die sich keiner Person mehr zuordnen lässt.
- **Haushalt** (Owner, frische Anmeldung): löscht den Haushalt mit allen Daten.
- **Betreiber:** `gomnom household delete --id … --name …`, `gomnom user disable --email …`.
- Gelöschte Daten bleiben in Backups, bis diese rotiert werden.

## Aufbewahrung

Sitzungen laufen nach 30 Tagen ohne Nutzung ab (höchstens 90 Tage). Bestätigungslinks gelten 24 Stunden, Einladungen ihre gewählte Gültigkeit. Zustellungen, KI-Aufträge, Aktivitätseinträge und alte Planversionen bleiben, solange der Haushalt besteht; von Mitgliedern gelöschte Rezepte sind ausgeblendet und verschwinden mit dem Haushalt.
