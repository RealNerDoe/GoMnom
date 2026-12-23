# GoMnom-Dokumentation

GoMnom ist ein selbst gehosteter Dienst für gemeinsame Essensplanung. Ein einzelnes Go-Binary liefert REST-API und PWA aus und betreibt den Scheduler; die Daten liegen in einer SQLite-Datei.

**Inhalt:** [Architektur](#architektur) · [Konfiguration](#konfiguration) · [Betrieb mit Docker Compose](#betrieb-mit-docker-compose) · [CLI](#cli) · [Anmeldung](#anmeldung) · [Integrationen](#integrationen-und-api-tokens) · [Backup und Wiederherstellung](#backup-und-wiederherstellung) · [API](#api) · [Entwicklung](#entwicklung) · [Entscheidungen](#architekturentscheidungen)

**Weiteres:** [Erste Schritte](getting-started.md) (Rundgang mit Screenshots) · [Schnellstart](quickstart.md) (lokal ausprobieren) · [Betrieb](operations.md) (Installation, Proxy, Raspberry Pi, Überwachung, Backups, Upgrades, Lasttest) · [Beispiel-.env](dotenv.md) · [FAQ](faq.md) · [Datenschutz](privacy.md) · [Barrierefreiheit](accessibility.md)

## Architektur

```text
PWA (Vue 3) ────┐
Lokaler Agent ──┼──> REST-API /api/v1 ──> Anwendungskern ──> SQLite (WAL)
Drittsysteme ───┘          │                    │
                           │                    └──> Outbox ──> Web Push / E-Mail
                  Health, Metriken        Scheduler (Fristen)
```

- **Ein Prozess, eine Datei.** Modularer Go-Monolith; SQLite mit einem Schreib-Pool aus genau einer Verbindung und einem Lese-Pool im Query-only-Modus (ADR 0002). Eine Dateisperre verhindert, dass zwei Prozesse dieselbe Datenbank nutzen.
- **API-first.** `api/openapi.yaml` ist der verbindliche Vertrag. Server-Code (Go) und Client-Typen (TypeScript) werden daraus erzeugt; die CI schlägt bei Abweichungen fehl (ADR 0003).
- **PWA eingebettet.** Der Vite-Build wird ins Binary kompiliert. Mit `GOMNOM_UI_ENABLED=false` existiert keine einzige UI-Route (Headless-Modus).
- **KI ist Arbeiter, keine Instanz.** Rezeptgenerierung läuft als Jobs mit Lease, die ein lokaler Agent (Claude-Code-Skill) oder ein konfigurierter Provider erledigt; Ergebnisse werden wie jede nicht vertrauenswürdige Eingabe geprüft.

Fortschritt je Phase: [implementation-status.md](../implementation-status.md).

## Konfiguration

Die Konfiguration kommt aus Umgebungsvariablen. Zusätzlich wird eine optionale Dotenv-Datei gelesen (`GOMNOM_ENV_FILE`, Standard `.env`); die echte Umgebung hat Vorrang. Jeder Schlüssel akzeptiert auch `<KEY>_FILE` mit dem Pfad zu einer Datei, die den Wert enthält (für Geheimnisse). Ungültige Werte verhindern den Start mit einer Meldung, die den Schlüssel nennt; unbekannte `GOMNOM_*`-Schlüssel werden als Warnung protokolliert, außer denen, die Docker Compose aus derselben `.env` liest (`GOMNOM_IMAGE`, `GOMNOM_DOMAIN`, `GOMNOM_HOST_PORT`, `GOMNOM_UID`, `GOMNOM_GID`).

Eine vollständige, kommentierte `.env` mit allen Schlüsseln und den Änderungen je Version: [Beispiel-.env](dotenv.md).

Haushaltseinstellungen (Zeitpläne, Geräte, Ernährung, Benachrichtigungsziele) liegen in der Datenbank und werden in der PWA gepflegt, nicht hier.

| Variable                             | Standard                                      | Beschreibung                                                                                                                                                                                                                                                                                                           |
| ------------------------------------ | --------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GOMNOM_LISTEN_ADDR`                 | `:8080`                                       | HTTP-Adresse.                                                                                                                                                                                                                                                                                                          |
| `GOMNOM_PUBLIC_BASE_URL`             | –                                             | Öffentliche URL für Links in Benachrichtigungen und Mails (nötig für Bestätigungs- und Einladungsmails) und als Relying Party der Passkeys. Absolute `http(s)`-URL ohne Query.                                                                                                                                         |
| `GOMNOM_UI_ENABLED`                  | `true`                                        | PWA ausliefern. `false` entfernt alle UI-Routen (Manifest, Service Worker, Assets, SPA-Fallback); API, Health und Scheduler laufen weiter. Keine Sicherheitsgrenze.                                                                                                                                                    |
| `GOMNOM_DB_PATH`                     | `data/gomnom.db` (`/data/gomnom.db` im Image) | SQLite-Datenbankdatei.                                                                                                                                                                                                                                                                                                 |
| `GOMNOM_BACKUP_DIR`                  | `<DB-Verzeichnis>/backups`                    | Ziel der automatischen Backups vor Migrationen.                                                                                                                                                                                                                                                                        |
| `GOMNOM_DEFAULT_TIMEZONE`            | `Europe/Berlin`                               | IANA-Zeitzone für neue Haushalte.                                                                                                                                                                                                                                                                                      |
| `GOMNOM_AI_MODE`                     | `external_agent`                              | `disabled`, `external_agent` oder `internal_provider`.                                                                                                                                                                                                                                                                 |
| `GOMNOM_NOTIFICATIONS_ENABLED`       | `true`                                        | Globaler Schalter für ausgehende Benachrichtigungen.                                                                                                                                                                                                                                                                   |
| `GOMNOM_LOG_LEVEL`                   | `info`                                        | `debug`, `info`, `warn`, `error`.                                                                                                                                                                                                                                                                                      |
| `GOMNOM_LOG_FORMAT`                  | `json`                                        | `json` oder `text`.                                                                                                                                                                                                                                                                                                    |
| `GOMNOM_TRUSTED_PROXIES`             | –                                             | Kommagetrennte IPs/CIDRs von Reverse Proxys, deren `X-Forwarded-For`/`-Proto` vertraut wird. Ohne Angabe gilt die direkte Gegenstelle.                                                                                                                                                                                 |
| `GOMNOM_METRICS_LISTEN_ADDR`         | –                                             | Eigener Listener für Prometheus `/metrics`; leer = aus. Niemals öffentlich erreichbar machen.                                                                                                                                                                                                                          |
| `GOMNOM_SHUTDOWN_TIMEOUT`            | `20s`                                         | Wartezeit für laufende Anfragen beim Beenden.                                                                                                                                                                                                                                                                          |
| `GOMNOM_OIDC_ISSUER_URL`             | –                                             | OpenID-Connect-Issuer (z. B. `https://id.example.org`); leer = OIDC aus. `https` Pflicht außer für localhost.                                                                                                                                                                                                          |
| `GOMNOM_OIDC_CLIENT_ID`              | –                                             | Beim Provider registrierte Client-ID (Pflicht mit Issuer).                                                                                                                                                                                                                                                             |
| `GOMNOM_OIDC_CLIENT_SECRET`          | –                                             | Client-Secret; besser `GOMNOM_OIDC_CLIENT_SECRET_FILE`. Leer für öffentliche Clients (nur PKCE).                                                                                                                                                                                                                       |
| `GOMNOM_OIDC_DISPLAY_NAME`           | `Single sign-on`                              | Beschriftung des Anmelde-Buttons, z. B. `Pocket ID`.                                                                                                                                                                                                                                                                   |
| `GOMNOM_OIDC_SCOPES`                 | `openid email profile`                        | Angefragte Scopes (`openid` ist immer enthalten).                                                                                                                                                                                                                                                                      |
| `GOMNOM_URL_IMPORT_ENABLED`          | `true`                                        | Import von Rezepten aus Webseiten erlauben.                                                                                                                                                                                                                                                                            |
| `GOMNOM_URL_IMPORT_ALLOWED_NETWORKS` | leer                                          | Kommagetrennte CIDRs, die der URL-Import erreichen darf, obwohl sie nicht öffentlich sind, z. B. `192.168.1.20/32` für einen Rezeptserver im LAN. Alle anderen privaten, Loopback- und Link-Local-Adressen bleiben immer gesperrt.                                                                                     |
| `GOMNOM_URL_IMPORT_BURST`            | `30`                                          | URL-Importe pro Haushalt am Stück (z. B. zum Befüllen des Archivs).                                                                                                                                                                                                                                                    |
| `GOMNOM_URL_IMPORT_INTERVAL`         | `10s`                                         | Nach dem Stück ein weiterer URL-Import pro Haushalt je Intervall. Verhindert, dass GoMnom Rezeptseiten überflutet; die Seiten können viele Abrufe trotzdem selbst bremsen oder ablehnen.                                                                                                                               |
| `GOMNOM_AI_PROVIDER`                 | `openai`                                      | Direkter Provider im Modus `internal_provider`: `openai` (jeder OpenAI-kompatible Server wie Ollama, llama.cpp, vLLM) oder `anthropic`.                                                                                                                                                                                |
| `GOMNOM_AI_BASE_URL`                 | –                                             | Endpunkt des Providers, z. B. `http://ollama:11434/v1`; leer für die öffentliche API des Providers.                                                                                                                                                                                                                    |
| `GOMNOM_AI_API_KEY`                  | –                                             | Schlüssel des Providers; besser `GOMNOM_AI_API_KEY_FILE`. Für einen lokalen Server nicht nötig.                                                                                                                                                                                                                        |
| `GOMNOM_AI_MODEL`                    | – (`claude-opus-5-5` für `anthropic`)         | Modellname; Pflicht für `openai` im Modus `internal_provider`.                                                                                                                                                                                                                                                         |
| `GOMNOM_AI_TIMEOUT`                  | `90s`                                         | Timeout pro Provider-Anfrage.                                                                                                                                                                                                                                                                                          |
| `GOMNOM_AI_MAX_RETRIES`              | `2`                                           | Wiederholungen bei Timeouts, 429 und 5xx (mit Backoff).                                                                                                                                                                                                                                                                |
| `GOMNOM_AI_MAX_OUTPUT_TOKENS`        | `16000`                                       | Ausgabegrenze pro Anfrage.                                                                                                                                                                                                                                                                                             |
| `GOMNOM_AI_PRICE_INPUT_CENTS`        | `0`                                           | Preis in Cent pro Million Eingabe-Tokens, für Budgets und Metriken (0 für lokale Modelle).                                                                                                                                                                                                                             |
| `GOMNOM_AI_PRICE_OUTPUT_CENTS`       | `0`                                           | Preis in Cent pro Million Ausgabe-Tokens.                                                                                                                                                                                                                                                                              |
| `GOMNOM_AI_MAX_REQUESTS_PER_MONTH`   | `300`                                         | Anfragen an den Provider pro Haushalt und Kalendermonat im Modus `internal_provider`, unabhängig von Preisen; `0` = keine Grenze. Begrenzt Kosten auch ohne eingestellte Preise.                                                                                                                                       |
| `GOMNOM_SMTP_HOST`                   | –                                             | SMTP-Server für E-Mail; leer = keine E-Mail (Einladungen dann nur als Link).                                                                                                                                                                                                                                           |
| `GOMNOM_SMTP_PORT`                   | `587`                                         | SMTP-Port.                                                                                                                                                                                                                                                                                                             |
| `GOMNOM_SMTP_TLS`                    | `starttls`                                    | `starttls` (Pflicht, Port 587), `tls` (Port 465) oder `none` (nur für lokale Testserver wie Mailpit).                                                                                                                                                                                                                  |
| `GOMNOM_SMTP_USERNAME`               | –                                             | SMTP-Benutzer; leer = ohne Anmeldung.                                                                                                                                                                                                                                                                                  |
| `GOMNOM_SMTP_PASSWORD`               | –                                             | SMTP-Passwort; besser `GOMNOM_SMTP_PASSWORD_FILE`.                                                                                                                                                                                                                                                                     |
| `GOMNOM_SMTP_FROM`                   | –                                             | Absender, z. B. `GoMnom <gomnom@example.org>`; Pflicht mit Host.                                                                                                                                                                                                                                                       |
| `GOMNOM_FRONTEND_URL`                | –                                             | Externe PWA für Links in Benachrichtigungen, wenn diese Instanz headless läuft. Ohne sie (und ohne UI mit öffentlicher URL) enthalten Nachrichten keine Links.                                                                                                                                                         |
| `GOMNOM_VAPID_PRIVATE_KEY`           | erzeugt                                       | Web-Push-Schlüssel (base64url); besser `_FILE`. Ohne Angabe wird beim ersten Start einer erzeugt und in der Datenbank gespeichert. Ein Wechsel macht alle Push-Abos ungültig.                                                                                                                                          |
| `GOMNOM_VAPID_SUBJECT`               | öffentliche URL oder `mailto:` des Absenders  | Kontakt für Push-Dienste (`mailto:` oder `https://`).                                                                                                                                                                                                                                                                  |
| `GOMNOM_SIGNUP_ENABLED`              | `false`                                       | Jeder darf ein Konto mit eigenem Haushalt anlegen (Hosting). Aus: Konten nur über Einladungen und die CLI.                                                                                                                                                                                                             |
| `GOMNOM_MCP_HTTP_ENABLED`            | `true`                                        | MCP-Endpunkt `/mcp` mit OAuth für KI-Apps (ChatGPT, Claude, Claude Code; [ADR 0013](adr/0013-remote-mcp-endpoint.md)). Nur aktiv mit https-`GOMNOM_PUBLIC_BASE_URL` (oder Loopback) und PWA.                                                                                                                           |
| `GOMNOM_QUOTA_HOUSEHOLDS_PER_USER`   | `10`                                          | Haushalte pro Konto; `0` = unbegrenzt.                                                                                                                                                                                                                                                                                 |
| `GOMNOM_QUOTA_MEMBERS_PER_HOUSEHOLD` | `20`                                          | Mitglieder pro Haushalt; `0` = unbegrenzt.                                                                                                                                                                                                                                                                             |
| `GOMNOM_QUOTA_RECIPES_PER_HOUSEHOLD` | `5000`                                        | Rezepte pro Haushalt; `0` = das eingebaute Maximum (5000).                                                                                                                                                                                                                                                             |
| `GOMNOM_REQUIRE_2FA`                 | `off`                                         | Zweiten Faktor verlangen ([ADR 0016](adr/0016-two-factor-authentication.md)): `off`, `managers` (Owner und Admins mindestens eines Haushalts) oder `all`. Konten mit Passwort brauchen dann eine Authenticator-App; Konten ohne Passwort (nur Passkey oder OIDC) erfüllen es schon. Geprüft bei jeder Anfrage.         |
| `GOMNOM_TOTP_KEY`                    | erzeugt                                       | Schlüssel für die Geheimnisse der Authenticator-Apps: 32 Byte als Base64 oder 64 Hex-Zeichen (`openssl rand -base64 32`); besser `_FILE`, getrennt von Backups. Ohne ihn erzeugt GoMnom beim ersten Start einen und speichert ihn in der Datenbank. Ein Wechsel macht alle eingerichteten Authenticator-Apps ungültig. |
| `GOMNOM_ENV_FILE`                    | `.env`                                        | Dotenv-Datei; eine fehlende Standarddatei wird ignoriert, eine fehlende explizit angegebene ist ein Fehler.                                                                                                                                                                                                            |

## Betrieb mit Docker Compose

```bash
cp .env.example .env
docker compose up -d                    # http://127.0.0.1:8080
docker compose --profile proxy up -d    # zusätzlich Caddy mit HTTPS für GOMNOM_DOMAIN
docker compose logs -f gomnom
```

- Die Daten liegen in `./volumes/gomnom` (Bind-Mount). Der Container läuft als `GOMNOM_UID:GOMNOM_GID` (Standard 1000:1000) mit schreibgeschütztem Root-Dateisystem und ohne Capabilities.
- Das Profil `proxy` startet Caddy, das ein Let's-Encrypt-Zertifikat für `GOMNOM_DOMAIN` holt; Port 80 und 443 müssen erreichbar sein. `GOMNOM_TRUSTED_PROXIES` ist standardmäßig auf das Docker-Netz gesetzt, damit Client-Adresse und HTTPS korrekt erkannt werden. Teilen sich weitere Container dieses Netz, auf die Adresse von Caddy einschränken: Jede vertraute Gegenstelle kann die Client-Adresse setzen, die die Rate Limits sehen.
- `GOMNOM_IMAGE` wählt das Image (bis 1.0 standardmäßig `ghcr.io/realnerdoe/gomnom:edge`). `docker compose up -d --build` baut aus dem Quellcode.
- Images: `ghcr.io/realnerdoe/gomnom` (`edge` und `sha-…` aus `canon`, Versionen aus Release-Tags) und `nerdoe/gomnom` auf Docker Hub (Release-Tags und `edge`). Beide sind Multi-Arch (amd64, arm64) mit SBOM und Provenance. Docker Hub (Images und Beschreibung aus `.github/dockerhub/`) wird nur bedient, solange die Repository-Variable `DOCKERHUB_ENABLED` auf `true` steht; dazu gehören die Secrets `DOCKERHUB_USERNAME` und `DOCKERHUB_TOKEN`.

## CLI

```text
gomnom run                     Server starten (Standard)
gomnom migrate                 ausstehende Migrationen anwenden und beenden
gomnom backup <datei>          konsistentes Backup, auch im laufenden Betrieb
gomnom restore [--force] <datei>
                               Datenbank ersetzen (Server muss gestoppt sein)
gomnom user create-owner --email <E-Mail> --name <Name> [--household <Name>]
                  [--timezone <TZ>] [--locale de|en] --password-stdin
                               Benutzer mit neuem Haushalt anlegen
gomnom user set-password --email <E-Mail> --password-stdin
                               Passwort zurücksetzen, überall abmelden
gomnom user reset-2fa --email <E-Mail>
                               verlorene Authenticator-App entfernen (die Person bekommt eine E-Mail)
gomnom user list               Konten auflisten
gomnom user disable|enable --email <e-mail>
                               Konto sperren (meldet es ab) oder entsperren
gomnom household list          Haushalte mit Mitgliedern und Rezepten auflisten
gomnom household delete --id <id> --name <exact name>
                               Haushalt mit allen Daten löschen
gomnom mcp --url <instance>    MCP-Server für Agenten (token in GOMNOM_MCP_TOKEN)
gomnom seed --household <id>   vegetarische Starterrezepte hinzufügen
gomnom nutrition import …       Nährwerte pro 100 g (CSV, --basis official|manufacturer|estimated) importieren
gomnom healthcheck             /healthz prüfen (für den Container-HEALTHCHECK)
gomnom version
```

In Compose: `docker compose exec gomnom /gomnom <befehl>`.


## Navigation

- **Haupt-Tabs**: Übersicht, Abstimmung, Wochenplan, Einkauf, Bewertungen. Jedes Mitglied wählt, welche davon erscheinen und in welcher Reihenfolge (*Konto → Navigation*); der erste Tab ist seine Startseite, ausgeblendete Seiten bleiben über Links erreichbar. Die Reihenfolge gehört zum Konto und gilt auf allen Geräten.
- **Haushaltsverwaltung** (Zahnrad neben der Haushaltsauswahl): *Küche* mit Rezepten, Zutaten und Vorrat, *Haushalt* mit Allgemein, Mitgliedern, Ernährungsziel, Empfehlungen, Benachrichtigungen, KI und für Owner und Admins Integrationen und Aktivität. Alles dort gehört zum gewählten Haushalt.
- **Benutzermenü** (der Avatar oben rechts): *Konto* (Anmeldung, Benachrichtigungen, Kalender-Feed, Daten, Navigation), *Allergien und Unverträglichkeiten* (pro Haushalt, nur das Mitglied selbst sieht und ändert sie), Sprache, Abmelden.
- Was welche Rolle (Owner, Admin, Mitglied) darf: [roles.md](roles.md).
- Seitennamen in diesem Dokument (*Mitglieder*, *KI*, *Integrationen*, …) beziehen sich auf dieses Menü.

## Rezepte und Zutaten

- Der eingebaute Zutatenkatalog (`seed/catalog.json`, CC0) wird beim Start geladen. Haushalte legen eigene Zutaten an; eingebaute sind schreibgeschützt.
- Rezepte sind versioniert: Jede Änderung speichert eine neue Version, ältere bleiben lesbar (`/recipes/{id}/versions/{n}`).
- Zeilen ohne Treffer im Katalog bleiben als *nicht zugeordnet* erhalten und werden zur Prüfung angezeigt; solange es solche Zeilen gibt, ist die Eignung für Ernährungsformen `unknown`. Rezepte, die nicht zur Abstimmung kommen, gibt es in zwei Arten. *Ausgeschlossene* verstoßen gewollt gegen eine Regel (Ernährungsweise des Haushalts, Allergene oder ausgeschlossene Zutaten eines Mitglieds, fehlendes Gerät): Die Rezeptliste blendet sie hinter einem Hinweis mit „Einblenden“ aus. *Unvollständigen* fehlen nur Angaben (nicht zugeordnete Zeilen, sodass Ernährungsweise und Allergene nicht prüfbar sind): Sie bleiben mit rotem Rand in der Liste, und die Übersicht listet sie unter „Handlung erforderlich“ mit Link zum Rezept. Die Regel eines Mitglieds wird nie dem Mitglied zugeordnet.
- **Rezepte zum Nachschlagen**: Jedes Mitglied kann im Rezept-Editor „In Abstimmungen vorschlagen“ ausschalten, etwa für Kuchen, Soßen oder Festtagsgerichte (`PUT`/`DELETE /recipes/{id}/vote-exclusion`, keine neue Version). Vorschläge aus dem Archiv, KI-Vorschläge und Wiederholungen lassen das Rezept dann aus, eine Wiederholungsregel ruht; als Abstimmungshindernis wird es nicht aufgeführt. Eigentümer und Admins können es trotzdem von Hand zu einer Abstimmung hinzufügen. Die Liste kennzeichnet solche Rezepte mit „Nicht in Abstimmungen“ und filtert danach (`inVotes`); Export und Import behalten die Markierung.
- Rund 30 vegetarische Starterrezepte (CC0) lassen sich in der PWA (Eigentümer und Admins) oder mit `gomnom seed --household <id>` hinzufügen.
- Rezepte lassen sich aus Webseiten mit schema.org-Daten importieren (`POST /recipes/import-url`). Der Server ruft nur öffentliche http(s)-Adressen auf Port 80/443 ab, prüft jeden Redirect und die aufgelöste Adresse jeder Verbindung und begrenzt Seiten auf 2 MiB und 10 Sekunden. Importierte Rezepte bleiben privat im Haushalt, die Seite wird als Quelle gespeichert.
- Preise pflegt jeder Haushalt in seiner Währung (Owner und Admins wählen sie unter *Allgemein → Preise*, jeder ISO-4217-Code; Beträge werden in der kleinsten Einheit gespeichert, etwa Cent, und nie umgerechnet). Es gibt zwei Arten ([ADR 0018](adr/0018-catalog-data.md)):
  - **Beobachtungen**: was der Haushalt bezahlt hat, mit Datum, Laden und Quelle (mit Verlauf). Bis 90 Tage gelten sie als *aktuell*, bis 365 Tage als *veraltet* (weiter genutzt, aber markiert); beide Grenzen sind pro Haushalt einstellbar.
  - **Referenzpreis**: ein recherchierter oder geschätzter Preis pro Zutat mit Quelle und Region. Er gilt, wenn keine Beobachtung nutzbar ist, und landet nie im Verlauf.
- Nährwerte pro 100 g (mit gesättigten Fettsäuren) haben immer eine Grundlage: *amtlich* (Nährwertdatenbank), *Hersteller* (Packungsangabe) oder *geschätzt*; amtliche und Herstellerwerte brauchen einen prüfbaren Nachweis. GoMnom liefert Werte für alle 151 eingebauten Zutaten mit ([`seed/nutrition.csv`](../../seed/nutrition.csv)), aus USDA FoodData Central (gemeinfrei) und dem Bundeslebensmittelschlüssel 4.0 des Max Rubner-Instituts (CC BY 4.0); jeder Wert nennt Quelle und Nachweis, die Bedingungen stehen in [`seed/LICENSE`](../../seed/LICENSE). Der Betreiber kann sie pro Zutat ersetzen (`gomnom nutrition import --source "Eigenes Labor" --as-of 2026-04 --basis official datei.csv`); ein Import wird von späteren Updates der mitgelieferten Daten nie überschrieben. Eigene Werte des Haushalts haben Vorrang vor beidem.
- `GET /recipes/{id}/estimate` liefert Kosten und Nährwerte pro Portion mit Währung, Abdeckung („Preise für 9 von 10 Zutaten“, pro Nährwert) und der Aufteilung der Kosten auf aktuelle, veraltete und Referenzpreise. Was sich nicht berechnen lässt, ist `null` (unbekannt), nie 0, und die verantwortlichen Zeilen werden genannt. Schätzungen, keine medizinischen Aussagen.
- Preise, Referenzpreise und Nährwerte darf jedes Mitglied pflegen; jede Änderung steht mit altem und neuem Wert, Person und App im Aktivitätsprotokoll.
- `GET /recipes/export` und `POST /recipes/import` übertragen Rezepte zwischen Haushalten und Instanzen (alles oder nichts, bis 200 pro Anfrage).
- **Rezept teilen** ([ADR 0015](adr/0015-recipe-sharing.md)): Owner und Admins erzeugen auf der Rezeptseite einen Link auf die aktuelle Version (einmalig, gültig 1, 7, 14 oder 30 Tage, widerrufbar, auf Wunsch ohne Quelle). Wer auf der Instanz angemeldet ist und ihn öffnet, sieht dieses eine Rezept und speichert eine unabhängige Kopie in einem seiner Haushalte oder lehnt ab; beides beendet den Link sofort. Die Kopie hat die Herkunft `shared` und zeigt „Geteilt von <Haushalt>“. Haushaltseigene Zutaten werden über den Namen zugeordnet oder zu nicht zugeordneten Zeilen; sonst ist vom teilenden Haushalt nichts sichtbar, und er sieht nur, ob ein Link angenommen oder abgelehnt wurde, nicht von wem. Das Token steht im URL-Fragment (`/share#gms_…`) und landet so nie in Server-Logs.

## Wochenzyklus und Abstimmung

- Die Ernährungsweise des Haushalts ist eine Stufe: keine Einschränkung, pescetarisch, vegetarisch oder vegan (jedes vegane Gericht ist vegetarisch, jedes vegetarische pescetarisch). Glutenfrei und laktosefrei kommen dazu; jedes Gericht muss alles erfüllen. Profile mit mehreren Stufen behalten die strengste (Migration 0027), die die Abstimmung ohnehin angewendet hat.
- Für jeden Haushalt plant der Server die nächste Woche in einem Zyklus: Vorschläge kommen aus dem Archiv (zuerst harte Regeln: Ernährungsweise und Unverträglichkeiten des Haushalts, Allergien der Mitglieder, Geräte; nichts aus den letzten drei Wochen; fällige Lieblingsgerichte zuerst und markiert), die Abstimmung öffnet und schließt zu den Fristen des Haushalts, danach werden die Gewinner gewählt.
- Stimmen: Liebling (2), gern (1), neutral (0), lieber nicht (−1), Veto (schließt aus; höchstens 3 pro Person und Zyklus). Eine fehlende Stimme zählt 0, wird aber getrennt von „neutral“ angezeigt. Während der Abstimmung sieht jeder, wer fertig ist, nie wie andere abgestimmt haben.
- Gleichstände entscheidet die niedrigste Einzelstimme, dann weniger „lieber nicht“, dann mehr „Liebling“; ein verbleibender Gleichstand an der Grenze wird gelost oder ab drei Abstimmenden per Stichwahl („wähle m aus n“) entschieden. Jede Entscheidung wird mit Stufe und Losergebnis gespeichert und nie neu gelost.
- Sind alle fertig, schließt die Abstimmung früher. War der Server während des gesamten Abstimmungsfensters aus, wird nachträglich keine Abstimmung eröffnet; die Vorschläge werden gelost und der Zyklus weist darauf hin.
- Eigentümer und Admins können eine Woche überspringen (auch im Voraus), eine laufende Abstimmung abbrechen, Vorschläge hinzufügen oder entfernen, nach einem zu kleinen Archiv neu starten und bei einem Zyklus, der Aufmerksamkeit braucht, die Gewinner selbst festlegen (mit Begründung, auditiert). Lassen Vetos weniger Kandidaten als Slots übrig, kommen sofort Ersatzvorschläge aus dem Archiv; ohne Ersatz braucht der Zyklus Aufmerksamkeit, noch vor der Frist.

## Wochenplan

- Ist eine Abstimmung entschieden, verteilt der Planer die Gewinner auf die Koch-Slots des Haushalts: Geräte müssen am Tag verfügbar sein (Geräte des Haushalts und Tageseinschränkungen wie „montags kein Ofen“), Reste bleiben innerhalb ihrer Haltbarkeit (Obergrenze des Haushalts, Standard 2 Tage; Reis 1 Tag), schnellere Gerichte kommen an Tage mit Aufwandsgrenze. Vorgekocht wird einmal für alle abgedeckten Tage. Gibt es keine gültige Verteilung, braucht der Zyklus Aufmerksamkeit, statt einen Gewinner auszutauschen.
- Portionen richten sich danach, wer zu Hause isst: Mitglieder tragen Tage ein, an denen sie nicht da sind; ein veröffentlichter Plan bekommt dann eine neue Version mit angepassten Portionen. Eigentümer und Admins können Gerichte zwischen Slots verschieben; jede Änderung ist eine neue Version, ältere bleiben lesbar.
- Eigentümer und Admins können einen Kochtermin absagen, etwa wenn der Haushalt essen geht, auch nachträglich für einen vergangenen Tag, an dem niemand gekocht hat. Bei einem Vorkoch-Termin wählen sie: am nächsten Tag für die verbleibenden Tage kochen (sofern dieser nicht vorbei ist) oder ganz absagen (samt Reste-Tagen). Die Einkaufsliste passt sich an, alle im Haushalt werden benachrichtigt (Ereignis `plan.cooking_canceled`, standardmäßig per Push), und die Absage lässt sich zurücknehmen, solange das Gericht nicht gekocht wurde. Ein abgesagtes Gericht gilt als nicht gegessen und kann gleich wieder vorgeschlagen werden.
- Jedes Mitglied kann einen persönlichen Kalender-Feed anlegen: eine geheime iCal-URL für Kalender-Apps mit den Gerichtsnamen der Pläne rund um heute, sonst nichts. Wer die URL kennt, kann sie lesen; neu anlegen ersetzt die URL, widerrufen beendet sie sofort.

## Einkaufsliste und Vorrat

- Jede Planversion berechnet die Einkaufsliste der Woche: exakte Mengen aus den skalierten Rezepten, je Zutat normalisiert (g, ml, Stück), abzüglich Vorrat, auf Packungen aufgerundet, wo der Katalog sie kennt, in der Reihenfolge eines Gangs durch den Laden. Zeilen, die sich nicht addieren lassen (Freitext, Einheiten ohne Umrechnung), landen in einem Prüfbereich; nichts fällt weg. Bekannte Preise ergeben eine Kostenschätzung; fehlende Preise bleiben unbekannt.
- Abgehakte und manuelle Einträge überstehen Planänderungen. Braucht eine Planänderung mehr als abgehakt, zeigt der Eintrag einen Konflikt, bis ihn jemand bestätigt; nicht mehr benötigte Einträge werden als überflüssig markiert. Name und Menge manueller Einträge sind versioniert: eine veraltete Änderung wird abgelehnt (412).
- Die Liste funktioniert offline: Die PWA hält die letzte Kopie und sammelt Änderungen, die beim Wiederverbinden der Reihe nach gesendet werden; Konflikte entscheidet der Server und zeigt sie an, nichts wird still überschrieben. Andere Geräte folgen innerhalb von Sekunden über Server-Sent Events (`/households/{id}/events`), mit Polling als Rückfall. Alles auf dem Gerät Gespeicherte wird beim Abmelden gelöscht.
- Nennen Rezepte eine Position anders als die Katalogzutat (z. B. „Vollkornreis“, zugeordnet zu „Reis“), sagen Einkaufsliste und Vorrats-Check das: „im Rezept: Vollkornreis“. Mehrzahl und Synonyme der Zutat zählen nicht.
- Beim Abhaken einer Katalogzutat bietet die Liste an, den Preis zu notieren: Die Menge kommt aus der Liste (nach dem Aufrunden auf Packungen), als Laden der, in dem in der letzten Stunde ein Preis gespeichert wurde (wo man gerade steht), sonst der Markt der Position oder der zuletzt benutzte, und die Märkte der Woche sind einen Tipp entfernt; das Datum ist heute; nur der Preis wird getippt. Das blockiert die Liste nie, lässt sich überspringen, und ein Schalter unter der Liste schaltet es auf dem Gerät ab. Der Preis gilt als echter Einkauf (Beobachtung); offline wartet er in der Warteschlange und wird mit `Idempotency-Key` gesendet, sodass eine Wiederholung ihn nie doppelt speichert.
- **Vorrat prüfen** vor dem Einkauf: Sobald ein Plan veröffentlicht ist, weist die Übersicht darauf hin, und die Einkaufsliste bietet den Abgleich oben an. Jede Zutat der Woche zeigt ihren Bedarf; *Reicht* setzt den Bestand mindestens auf diesen Bedarf, *Nichts da* auf null, oder man trägt die genaue Menge ein. Die Antworten landen im Vorrat, die Liste (und spätere Wochen) werden sofort kürzer; nur online.
- Der Vorrat führt Bestand je Zutat und Einheit mit optionalem Mindestbestand; darunter erscheint ein Eintrag unter *Nachkaufen*. *Gekocht* im Kochmodus zieht die Zutaten eines Gerichts einmal pro Kochen ab (nie unter null, protokolliert). *Als Text kopieren* exportiert die Liste für einen Messenger.
- Service-Accounts mit `shopping:read` können die Liste lesen, z. B. für ein Küchendisplay.
- **Wo kaufen** ([ADR 0019](adr/0019-store-per-item.md)): Jeder Posten kann für diese Woche einen Markt und eine Produktnotiz tragen, meist von einer KI-App nach der Preisrecherche gesetzt (`assign_stores`, Recht `shopping:write`). Liste und kopierter Text sind dann nach Markt gruppiert; abgehakte Posten behalten ihren. Über die Woche hinaus wird nichts aufbewahrt.

## Bewertungen und Empfehlungen

- Sobald jemand ein Gericht als gekocht markiert hat (Kochmodus), kann es jedes Mitglied, das an dem Tag mitgegessen hat, 14 Tage lang bewerten: Geschmack 1–5, Aufwand (leicht, normal, zu hoch), wieder kochen (ja, vielleicht, nein) und ein privater Kommentar; alles optional und überspringbar. Eine Bewertung pro Person und Kochen: Restetage erzeugen keine zweite. Um 20:00 am Kochtag bekommen die Mitesser eine Bewertungsanfrage (Ruhezeiten gelten).
- Mitglieder sehen ihre eigenen Bewertungen; der Haushalt sieht pro Rezept nur Zusammenfassungen (Durchschnitt, Anzahl, Aufwand und Wiederholungswünsche) ohne Namen. Kommentare bleiben privat und gehen nie an eine KI.
- *Vorlieben* zeigen ausdrückliche Vorlieben und Abneigungen (Tags, Zutaten) neben dem, was die Bewertungen nahelegen (Richtung neutral geglättet; eine Abneigung braucht mindestens drei schlechte Bewertungen, ein einzelner misslungener Abend ist keine). Ausdrückliche Vorlieben beeinflussen Vorschläge nur sanft; Allergien, Ernährungsformen und andere harte Regeln ändern sich durch Feedback nie.
- Die Bestandsauswahl (Ranking V2) lässt zuerst weg, was in den letzten drei Wochen gegessen wurde und was jemand in den letzten acht Wochen nicht wieder wollte. Den Rest bewertet sie nach geglätteter Zufriedenheit (neutraler Prior 3 von 5, Gewicht 2), dem am wenigsten zufriedenen Mitglied (Fairness), Wiederholungswünschen und dem Abstand zur letzten Verwendung, und sie zieht mit Abschlag für gemeinsame Tags, Geräte und Hauptzutat. Rezepte, die ein Mitglied unter der Fairness-Schwelle bewertet, bleiben draußen, solange genug andere übrig sind.
- Ab einer einstellbaren Zahl bewerteter Rezepte (Standard 8) folgt die Abstimmung dem Mix aus bewährten Rezepten, Variationen davon und neuen (Standard 40/40/20, pro Klasse nach größtem Rest verteilt, also ±1 je Klasse; fehlen Kandidaten eines Anteils, füllen die anderen auf). Darunter wird ein diverser Kaltstart gezogen. Owner und Admins ändern Gewichte, Mix, Schwelle und Fairness-Untergrenze unter *Haushalt → Empfehlungen*; jedes Speichern ist eine neue Version. Jeder Bestandsvorschlag zeigt, warum er vorgeschlagen wurde.
- Die KI-Generierung bekommt das Feedback des Haushalts zusammengefasst: gut und schlecht bewertete Gerichte, „nicht wieder“-Titel sowie gemochte oder gemiedene Stile, ohne Namen oder Kommentare.

## Ernährungsziel

Owner und Admins können unter *Haushalt → Ernährungsziel* eine Zielverteilung für die geplanten Mahlzeiten festlegen. Standardmäßig ist sie aus.

- **Verteilung**: Protein, Fett und Kohlenhydrate als Anteile an der Energie (4, 9 und 4 kcal pro Gramm), zusammen 100 %. Vorlagen: *Ausgewogen* 20/30/50 (in Anlehnung an DGE/EFSA, Standard), *Proteinbetont* 30/30/40, *Low Carb* 25/45/30, oder eine eigene Verteilung.
- **Pro Portion**: Ballaststoffe mindestens 10 g, Salz höchstens 2 g, Zucker höchstens 15 g (jeweils 0 = aus). 10 g und 2 g sind etwa ein Drittel der Tageswerte von 30 g und 6 g. Ballaststoffe zählen absolut und nicht pro 1000 kcal, weil der Tagesbedarf nicht mit weniger Kalorien sinkt.
- **Lebensmittelgruppen** statt Vitaminzahlen (die je nach Sorte, Lagerung und Zubereitung stark schwanken): an wie vielen Tagen pro Woche das Abendessen Gemüse (ab 80 g pro Portion), Hülsenfrüchte (ab 40 g), Fisch (ab 50 g) oder Fleisch und Wurst inklusive Geflügel (ab 30 g) enthält. Standard: Gemüse jeden Tag, Hülsenfrüchte und Fisch mindestens einmal, Fleisch und Wurst höchstens zweimal. Vegetarische und vegane Haushalte sehen keine Fisch- und Fleischziele, pescetarische keine Fleischziele. Zugeordnet sind die mitgelieferten Zutaten (Kartoffeln zählen wie bei der DGE nicht als Gemüse); eigene Zutaten haben noch keine Gruppe.
- **Toleranz** in Prozentpunkten, nicht relativ: Standard ±5 pro Woche und ±10 pro Tag (jeweils 0–25; der Tag mindestens so locker wie die Woche). Ein Tag ist meist ein einzelnes Gericht, maßgeblich ist die Woche.
- **Wirkung**: Das Ziel ist nur ein Hinweis, nie eine harte Regel. Die Bestandsauswahl bekommt einen Score-Term „passt zum Ernährungsziel“ (Verteilung, Ballaststoffe, Salz, Zucker, Gemüse) (Gewicht unter *Empfehlungen*, Standard 0,15; unbekannte Nährwerte zählen neutral). Die KI-Generierung bekommt die Verteilung als weiches Ziel. Der Wochenplan zeigt Ist und Soll für die Woche und je Tag sowie die Lebensmittelgruppen. Der Planer tauscht deswegen nie ein Gericht aus.
- **Berechnung**: Die Woche summiert die Gramm aller gegessenen Portionen inklusive Reste. Mahlzeiten ohne vollständige Nährwerte zählen nicht mit, die Abdeckung („bekannt für 5 von 7 Mahlzeiten“) wird angezeigt. Ausgewertet wird beim Abruf, neue Nährwerte wirken also sofort. Alles sind Schätzungen, keine medizinische Ernährungsempfehlung. Frühstück und Snacks plant GoMnom nicht.

## Benachrichtigungen

Mitglieder werden per **Web Push** (pro Gerät, aus der PWA) und **E-Mail** (SMTP) benachrichtigt, über nichts anderes (E13). Nachrichten nennen Haushalt, Woche und Frist, nie Stimmen, Vorlieben oder Tokens.

- **Ereignisse**: Abstimmung offen, Erinnerung (12 Stunden vor Ende, nur an Mitglieder, die noch nicht fertig sind), Stichwahl offen, Wochenplan steht, Plan braucht eine Entscheidung, KI-Vorschläge fehlen; Bewertungsanfragen folgen mit den Bewertungen. Owner und Admins wählen pro Ereignis Push und/oder E-Mail und ob es an alle oder nur an Owner und Admins geht (*Haushaltsverwaltung → Benachrichtigungen*).
- **Mitglieder** (*Konto*): Push pro Gerät einschalten, Geräte sehen und entfernen, E-Mail-Adresse bestätigen (ein Link, der nur die Adresse bestätigt und nicht anmeldet, 24 Stunden gültig), E-Mail abschalten, Ruhezeiten setzen, eine Testnachricht senden und die letzten Zustellungen sehen. Unbestätigte Adressen bekommen keine Benachrichtigungen.
- **Ruhezeiten** (Ortszeit des Haushalts) verschieben eine Zustellung bis zu ihrem Ende; nichts geht verloren.
- **Zustellung** läuft getrennt vom Planungszyklus: Ein ausgefallener Mailserver oder Push-Dienst hält nie eine Abstimmung oder einen Plan auf. Jedes Ereignis wird zu einer Zustellung pro Mitglied und Gerät; eine Wiederholung erzeugt keine Duplikate. Fehlgeschlagene Zustellungen werden mit Backoff wiederholt (bis zu fünf Versuche). Ein Push-Abo, das der Push-Dienst als erloschen meldet (404/410), wird entfernt; andere Geräte sind nicht betroffen. Stoppt der Server zwischen Senden und Speichern, kann eine Nachricht doppelt ankommen.
- **Links** führen in die PWA: auf `GOMNOM_PUBLIC_BASE_URL`, wenn die UI an ist, sonst auf `GOMNOM_FRONTEND_URL`. Ohne beides enthalten Nachrichten keine Links (Push kann die App trotzdem öffnen, wenn die UI hier ausgeliefert wird).
- **Einladungen** lassen sich auch per E-Mail verschicken; der Link steht dann nur in der Mail. Bestätigungs- und Einladungsmails brauchen `GOMNOM_PUBLIC_BASE_URL`: Ihre Links entstehen nie aus dem `Host`-Header der Anfrage, den ein Client bestimmt. Höchstens 30 offene Einladungen pro Haushalt und 10 Einladungsmails pro Stunde je Mitglied und je Haushalt.
- Push-Endpunkte kommen aus Browsern; GoMnom sendet nur an öffentliche `https`-Adressen. iOS und iPadOS stellen Web Push nur PWAs auf dem Home-Bildschirm zu.
- Für die Entwicklung startet `docker compose --profile dev up -d` Mailpit (Oberfläche unter `http://127.0.0.1:8025`); `GOMNOM_SMTP_*` dann auf `mailpit:1025` mit `GOMNOM_SMTP_TLS=none` setzen.

## KI

KI ist optional und **für jeden Haushalt aus, bis Owner oder Admins sie auf der Seite *KI* einschalten** (E21). Sie macht nur Vorschläge; GoMnom prüft jedes Ergebnis und behält Abstimmungen, Berechtigungen, Ernährungsregeln und Einkaufsmengen für sich. KI-Ausgaben gelten als nicht vertrauenswürdige Daten.

- **Modi** (`GOMNOM_AI_MODE`): `external_agent` (Standard) legt Jobs an, die ein lokaler Agent über die API abholt; `internal_provider` betreibt zusätzlich einen Worker im Server, der einen direkten Provider aufruft (`GOMNOM_AI_*`); `disabled` legt keine Jobs an.
- **Jobs**: `recipe.generate` bringt neue oder wiederverwendete Rezepte in die Wochenabstimmung (*Rezepte pro Abstimmung* in den Einstellungen; den Rest füllt der Bestand); `mealplan.suggest_order` schlägt eine bessere Reihenfolge für einen veröffentlichten Plan vor, die Owner und Admins per Klick als neue Planversion übernehmen; `ingredient.suggest_mapping` schlägt Katalogzutaten für Freitextzeilen vor, die Mitglieder als neue Rezeptversion übernehmen.
- **Prüfung**: Neue Rezepte brauchen Katalog-IDs; Ernährung, Allergene der Mitglieder und Geräte prüft der Kern, nicht das Modell. Abgelehnte Ergebnisse kommen mit konkreten Fehlern zurück und dürfen pro Versuch dreimal korrigiert werden; ein Job hat drei Versuche.
- **Zuverlässigkeit**: Leases, Fristen und Versuche liegen in der Datenbank; ein Neustart setzt laufende Leases nicht zurück. Ein verspätetes Ergebnis (Frist vorbei, Abstimmung oder Plan weiter) wird verworfen und protokolliert. Ist der Agent offline oder fällt ein Provider aus, läuft in einen Timeout oder ist das Budget aufgebraucht, öffnet die Abstimmung wie gewohnt aus dem Bestand (oder der Zyklus braucht Aufmerksamkeit, wenn der Bestand zu klein ist).
- **Übertragene Daten**: die Woche, Ernährungsformen, Geräte, Portionen und Zeitziele des Haushalts, die Vereinigung der Allergene der Mitglieder (ohne Namen), Titel gemochter, kürzlich gegessener und vorgeschlagener Rezepte, Bestandskandidaten und der Zutatenkatalog. Nie Namen, E-Mail-Adressen, Stimmen oder IDs von Personen.
- **Budget**: Direkte Provider sind pro Haushalt und Kalendermonat (UTC) in Cent begrenzt, berechnet aus den konfigurierten Preisen, und über die Zahl der Anfragen (`GOMNOM_AI_MAX_REQUESTS_PER_MONTH`, Standard 300). Mit Preisen von 0 kann das Cent-Budget nicht ausgehen; GoMnom warnt dann beim Start für einen entfernten Provider, und nur die Anfragegrenze begrenzt die Kosten; jeder Aufruf wird mit Tokens, Kosten, Modell und Prompt-Version erfasst. Ergebnisse zeigen, wer sie erzeugt hat (Name des Agenten oder Provider, Modell und Prompt-Version). Metriken: `gomnom_ai_jobs_total`, `gomnom_ai_provider_requests_total`, `gomnom_ai_tokens_total`, `gomnom_ai_cost_cents_total`, `gomnom_ai_provider_request_seconds`.
- **KI-Apps**: ChatGPT, Claude und Claude Code verbinden sich per Adresse mit `/mcp`, handeln im Namen der Person, die zustimmt, und können auch Rezepte suchen und anlegen; Einrichtung in [ai-apps.md](ai-apps.md), Entwurf in [ADR 0013](adr/0013-remote-mcp-endpoint.md).
- **Lokaler Agent**: einen Service-Account mit `jobs:claim` und `jobs:complete` anlegen und [`skills/meal-planning/SKILL.md`](../../skills/meal-planning/SKILL.md) folgen (curl-Beispiele, Schemas, Regeln). Dieselbe API steht MCP-Clients über `gomnom mcp --url <Instanz>` zur Verfügung (Token in `GOMNOM_MCP_TOKEN`); Schritt für Schritt für Claude Code: [ai-apps.md](ai-apps.md).

## Anmeldung

- **Passkeys** (Fingerabdruck, Gesicht oder Geräte-PIN) sind die bevorzugte Anmeldung; Passwörter bleiben als Fallback. Jedes Mitglied verwaltet Passkeys und Recovery-Codes unter *Konto*.
- Passkeys brauchen einen sicheren Kontext und einen Hostnamen: HTTPS mit Domain oder `localhost` zum Testen. Über reines HTTP im LAN oder über eine IP-Adresse wie `http://192.168.1.10:8080` funktionieren sie nicht.
- Die WebAuthn-Relying-Party ist der Host aus `GOMNOM_PUBLIC_BASE_URL`; ohne diese Angabe gilt der Host der Anfrage. Ein späterer Domainwechsel macht bestehende Passkeys ungültig.
- **Recovery-Codes**: zehn Einmal-Codes pro Mitglied, nur einmal angezeigt. Sie melden an, wenn Passkeys und Passwort verloren sind, ohne Passwort und zweiten Faktor: Jeder Code ist eine vollständige Zugangsberechtigung, gedruckte Codes also wie einen Schlüssel aufbewahren. Danach sollte das Mitglied einen neuen Passkey anlegen.
- **Authenticator-App** (TOTP, [ADR 0016](adr/0016-two-factor-authentication.md)): Unter *Konto → Anmeldung und Sicherheit* kann ein Mitglied eine App wie Aegis, 2FAS oder einen Passwortmanager hinzufügen (QR-Code vom Server, 6 Ziffern, 30 Sekunden). Die Anmeldung per **Passwort** hat dann einen zweiten Schritt: einen Code aus der App, einen Passkey des Kontos oder einen Recovery-Code. Anmeldungen per Passkey, OIDC oder Recovery-Code fragen nie danach. Eine angefangene Anmeldung gilt fünf Minuten und fünf Versuche, ein Code wird nie zweimal angenommen, und falsche Codes zählen zum selben Limit wie falsche Passwörter. Beim Einrichten entstehen auch Recovery-Codes, falls es noch keine gibt; Einrichten und Entfernen schicken der Person eine E-Mail (mit SMTP).
- `GOMNOM_REQUIRE_2FA=managers|all` macht den zweiten Faktor zur Pflicht. Wer ein Passwort, aber keine Authenticator-App hat, kommt bis zur Einrichtung nur auf *Konto*; alles andere beantwortet die API mit `403 second-factor-setup-required`.
- Passkeys oder die Authenticator-App hinzufügen oder entfernen und Recovery-Codes erzeugen verlangt eine Anmeldung innerhalb der letzten zehn Minuten; die PWA fragt dann nach Passwort (mit Authenticator-App zusätzlich nach einem Code) oder Passkey.
- **OpenID Connect** (optional): Mit gesetzten `GOMNOM_OIDC_*`-Variablen bietet die Anmeldeseite „Mit <Name> anmelden“. GoMnom beim Provider als vertraulichen (oder öffentlichen PKCE-)Client registrieren, Redirect-URI `<öffentliche URL>/api/v1/auth/oidc/callback`. Mitglieder melden sich zuerst anders an und verknüpfen ihre Identität unter *Konto*; GoMnom ordnet Konten nie über die E-Mail-Adresse zu. Authorization Code Flow mit PKCE, an den Browser gebundener State, geprüfte Nonce und ID-Token-Signatur.
- **Neue Mitglieder** treten über Einladungslinks bei (*Mitglieder → Jemanden einladen*): einmal nutzbar, 1, 7 oder 30 Tage gültig, widerrufbar. Das Token steht im URL-Fragment (`/invite#…`) und landet so nie in Server- oder Proxy-Logs. Eingeladene ohne Konto legen es auf der Einladungsseite an; eine offene Registrierung gibt es nicht.
- Jede Änderung an der Anmeldung (Passwort, Passkeys, Recovery-Codes, Authenticator-App) und jede Anmeldung mit einem Recovery-Code meldet GoMnom der Person per E-Mail, wenn SMTP eingerichtet ist. Eine Passwortänderung, ein Zurücksetzen durch den Betreiber und das Sperren eines Kontos trennen außerdem die KI-Apps der Person ([ADR 0013](adr/0013-remote-mcp-endpoint.md)).
- Komplett ausgesperrt: Der Betreiber kann das Passwort mit `gomnom user set-password --email <e-mail>` zurücksetzen und eine verlorene Authenticator-App mit `gomnom user reset-2fa --email <e-mail>` entfernen.

## Integrationen und API-Tokens

Owner und Admins legen unter *Integrationen* **Service-Accounts** für den lokalen KI-Agenten oder andere Werkzeuge an. Jeder hat einen Namen, eine Auswahl an Scopes und ein Token `gmn_…`, das nur einmal angezeigt wird und nach 30, 90 oder 365 Tagen abläuft. Ein Token gehört dem Haushalt, nicht der Person, die es angelegt hat: Es gilt weiter, wenn sie den Haushalt verlässt oder die Admin-Rolle verliert. Nicht mehr benötigte Tokens beim Ausscheiden widerrufen.

```bash
curl -H "Authorization: Bearer gmn_…" https://meals.example.org/api/v1/service-accounts/me
```

- Ein Token handelt nur für seinen Haushalt und nur im Rahmen seiner Scopes: `household:read`, `recipes:read`, `recipes:write`, `nutrition:write`, `prices:write`, `prices:estimate`, `jobs:claim`, `jobs:complete`, `calendar:read`, `shopping:read`, `shopping:write`. Schreibzugriffe mit den drei Katalog-Scopes sind auf 500 pro Token und Tag begrenzt.
- Tokens handeln nie als Person: Konto-, Mitglieder-, Einladungs- und Abstimmungsoperationen antworten mit 403.
- Anfragen mit `Authorization: Bearer` ignorieren Cookies und brauchen kein CSRF-Token.
- *Bearbeiten* ändert Name und Scopes direkt; das Token bleibt gleich, entfernte Scopes wirken sofort nicht mehr. *Neues Token* ersetzt das Token sofort; das Löschen des Accounts widerruft es. Anlegen, Rotieren und Scope-Änderungen verlangen eine frische Anmeldung.
- Gespeichert werden nur ein SHA-256-Hash und ein kurzer Hinweis (`gmn_Ab3dE9…`). Das Präfix `gmn_` lässt Secret-Scanner geleakte Tokens erkennen.

## Backup und Wiederherstellung

- **Automatisch:** Bevor Migrationen auf eine bestehende Datenbank angewendet werden, schreibt GoMnom ein Backup nach `GOMNOM_BACKUP_DIR`.
- **Manuell:** `make backup` (Compose) oder `gomnom backup <datei>`. Backups nutzen SQLite `VACUUM INTO`, sind im laufenden Betrieb konsistent und werden mit Rechten `0600` angelegt. Sie enthalten personenbezogene Daten einschließlich Ernährungseinschränkungen: verschlüsselt aufbewahren.
- **Wiederherstellen:** Server stoppen, dann `gomnom restore --force <datei>`. Das Backup wird geprüft (`integrity_check`, Schemaversion nicht neuer als das Binary); die ersetzte Datenbank bleibt als `<db>.replaced-<zeit>` erhalten. Ausstehende Migrationen laufen beim nächsten Start.

Die Datenbankdatei nicht allein kopieren, während der Server läuft: Die WAL-Datei gehört dazu.
- **Upgrade-Test:** Die CI stellt ein Backup des vorigen Releases im neuen Build wieder her und prüft, dass es migriert und dieselben Daten liefert, auch alte Rezeptversionen (`scripts/upgrade-test.sh <Image> [vorige Version]`).
- Exporte und Kontolöschung: siehe [Datenschutz](privacy.md).

## API

- Basispfad `/api/v1`, JSON, Fehler als RFC 9457 Problem Details (`application/problem+json`).
- Das OpenAPI-Dokument liegt unter `/api/v1/openapi.yaml`.
- `X-Request-ID` wird übernommen (wenn wohlgeformt) oder erzeugt und erscheint in Logs und Fehlerantworten.
- `Idempotency-Key` bei Schreibzugriffen macht Wiederholungen 24 Stunden lang sicher; ein anderer Body mit demselben Schlüssel ergibt 422.
- Versionierte Ressourcen verlangen bei Änderungen `If-Match` (412 bei Abweichung, 428 wenn er fehlt).
- Listen nutzen opake Cursor: `?cursor=…&limit=…` (max. 200).
- `/healthz` (Liveness) und `/readyz` (Datenbank erreichbar und migriert) liegen außerhalb der versionierten API.

## Entwicklung

Voraussetzung: Docker mit buildx. Go und Node laufen in den offiziellen Images; Caches liegen in `./.cache`.

```bash
make help            # alle Targets
make test            # Go-Tests mit Race-Detector
make lint vuln       # golangci-lint, govulncheck
make web-install     # npm ci (einmalig)
make web-test web-lint web-typecheck api-lint
make generate web-gen  # Code aus api/openapi.yaml neu erzeugen
make drift           # Fehler, wenn erzeugter Code veraltet ist
make check           # alles oben
make build           # Container-Image gomnom:dev
make e2e             # Playwright gegen das Image, UI an und aus
make nutrition-data  # seed/nutrition.csv aus USDA und BLS neu erzeugen (nach Änderungen an seed/nutrition-mapping.csv oder nutrition-extra.csv)
```

Frontend mit Hot Reload: Server starten (`make up` oder `go run ./cmd/gomnom`), dann `npm run dev` in `web/`; Vite leitet `/api` an `GOMNOM_DEV_API` weiter (Standard `http://localhost:8080`).

Aufbau des Repositorys:

```text
cmd/gomnom/          Binary und CLI
api/                 OpenAPI-Vertrag, Codegen-Konfiguration
internal/config      Laden der Konfiguration
internal/storage     SQLite, Migrationen, Backup, Idempotency-Speicher
internal/httpapi     HTTP-Server, generierte API, Middleware
internal/webui       eingebettete PWA
internal/metrics     Prometheus-Kennzahlen
web/                 Vue-3-PWA, Unit- und E2E-Tests
deploy/              Caddyfile
docs/                Dokumentation (en/de), ADRs
```

## Architekturentscheidungen

| ADR                                                       | Thema                                                                |
| --------------------------------------------------------- | -------------------------------------------------------------------- |
| [0001](adr/0001-names-and-conventions.md)                 | Namen und Konventionen                                               |
| [0002](adr/0002-sqlite-storage.md)                        | SQLite mit Schreib- und Lese-Pool                                    |
| [0003](adr/0003-spec-first-openapi.md)                    | Spec-first OpenAPI mit Codegenerierung                               |
| [0004](adr/0004-trunk-branch-canon.md)                    | Trunk-Branch `canon` und Releases                                    |
| [0005](adr/0005-license-headers.md)                       | Lizenz, SPDX-Header, Inhaltslizenzen                                 |
| [0006](adr/0006-voting-rules.md)                          | Abstimmungs- und Auswahlregeln                                       |
| [0007](adr/0007-delivery-phases.md)                       | Umsetzung in Phasen, Veröffentlichung der Images                     |
| [0008](adr/0008-notification-channels.md)                 | Benachrichtigungskanäle: Web Push und E-Mail                         |
| [0009](adr/0009-authentication.md)                        | Authentifizierung                                                    |
| [0010](adr/0010-upgrade-test-published-releases.md)       | Upgrade-Test nur gegen veröffentlichte Releases                      |
| [0011](adr/0011-recipe-deletion-and-export-permission.md) | Rezepte löschen und Haushalt exportieren                             |
| [0012](adr/0012-personal-ingredient-exclusions.md)        | Persönliche Zutatenausschlüsse                                       |
| [0013](adr/0013-remote-mcp-endpoint.md)                   | MCP-Endpunkt über HTTPS                                              |
| [0014](adr/0014-system-maintainer.md)                     | System-Maintainer auf eigenem Port                                   |
| [0015](adr/0015-recipe-sharing.md)                        | Rezepte per Einladung teilen                                         |
| [0016](adr/0016-two-factor-authentication.md)             | Zwei-Faktor-Anmeldung                                                |
| [0017](adr/0017-recipe-platform.md)                       | Anbindung an eine Rezeptplattform                                    |
| [0018](adr/0018-catalog-data.md)                          | Herkunft von Nährwerten, Referenzpreise, Katalogpflege durch KI-Apps |
| [0019](adr/0019-store-per-item.md)                        | Wo kaufen: ein Markt pro Posten der Einkaufsliste                    |
