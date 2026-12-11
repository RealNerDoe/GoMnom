# Betrieb

Wie man GoMnom für einen Haushalt oder eine kleine Gruppe betreibt: Installation, Reverse Proxy, Raspberry Pi, Überwachung, Backups und Upgrades. Die Konfigurationsschlüssel stehen in der [README](README.md#konfiguration).

## Voraussetzungen

- Docker mit Compose oder eine andere Container-Laufzeit. Ein Container, keine externe Datenbank.
- Etwa 50 MiB Arbeitsspeicher im Ruhezustand, etwas mehr beim Passwort-Hashing (Argon2id, 19 MiB pro Anmeldung, höchstens zwei gleichzeitig).
- Eine Domain mit HTTPS für Passkeys und Web Push auf Smartphones. Im LAN funktioniert die Passwort-Anmeldung auch über HTTP.

## Installation mit Compose

```bash
mkdir gomnom && cd gomnom
curl -fsSLO https://raw.githubusercontent.com/RealNerDoe/GoMnom/canon/compose.yaml
mkdir -p deploy && curl -fsSL -o deploy/Caddyfile https://raw.githubusercontent.com/RealNerDoe/GoMnom/canon/deploy/Caddyfile
cat > .env <<'ENV'
GOMNOM_IMAGE=nerdoe/gomnom:1
GOMNOM_DOMAIN=meals.example.org
GOMNOM_PUBLIC_BASE_URL=https://meals.example.org
ENV
mkdir -p volumes/gomnom && sudo chown 1000:1000 volumes/gomnom
docker compose --profile proxy up -d
read -rsp 'Passwort (mind. 12 Zeichen): ' pw; echo
printf '%s\n' "$pw" | docker compose exec -T gomnom /gomnom user create-owner \
  --email du@example.org --name Du --household Zuhause --locale de --password-stdin; unset pw
```

Danach anmelden, die Startrezepte hinzufügen, den Zeitplan des Haushalts setzen und die anderen einladen (*Mitglieder → Jemanden einladen*).

- Die Daten liegen in `./volumes/gomnom`; der Container läuft als `GOMNOM_UID:GOMNOM_GID` (Standard 1000:1000) mit schreibgeschütztem Dateisystem und ohne Capabilities.
- Images: `nerdoe/gomnom` (Docker Hub) und `ghcr.io/realnerdoe/gomnom`, beide multi-arch (amd64, arm64) mit SBOM und Provenance. Eine Hauptversion (`:1`) oder eine genaue Version (`:1.0.0`) festlegen; bis `1.0.0` erschienen ist, den Release Candidate festlegen (z. B. `:1.0.0-rc11`), denn `:1` gibt es noch nicht. `edge` folgt dem Entwicklungszweig.

## Reverse Proxy

Das Profil `proxy` startet Caddy mit automatischem HTTPS (Ports 80 und 443 müssen erreichbar sein). Mit einem anderen Proxy:

- auf Port 8080 weiterleiten und `X-Forwarded-For` sowie `X-Forwarded-Proto` mitgeben;
- `GOMNOM_TRUSTED_PROXIES` auf die Adresse des Proxys setzen, sonst stimmen Client-Adressen (Rate Limits) und HTTPS-Erkennung nicht;
- `text/event-stream`-Antworten nicht puffern (Live-Einkaufsliste): nginx `proxy_buffering off;` für `/api/v1/households/*/events`, Traefik braucht nichts;
- auch `/mcp`, `/oauth/` und `/.well-known/oauth-*` weiterleiten (KI-Apps, [ai-apps.md](ai-apps.md)); ein Proxy für den ganzen Host tut das;
- den Metrik-Listener nie öffentlich machen.

### nginx, zum Beispiel in Plesk

GoMnom ohne das Profil `proxy` starten (`docker compose up -d`); es lauscht dann nur auf `127.0.0.1:8080` (`GOMNOM_HOST_PORT` ändert den Port). Der Standard für `GOMNOM_TRUSTED_PROXIES` aus der `compose.yaml` (`172.16.0.0/12`) deckt die Docker-Netze ab, über die nginx verbindet. Das Zertifikat kommt aus dem Panel (Let's Encrypt); in die nginx-Direktiven der Domain (Plesk: *Apache & nginx Settings → Additional nginx directives*) kommt:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

- Meldet Plesk ein doppeltes `location /`, den Proxy-Modus zu Apache ausschalten oder `location ~ ^/` verwenden.
- GoMnom sendet für Live-Updates `X-Accel-Buffering: no`, nginx puffert sie also nicht.
- Komprimierung (gzip, Brotli) ist kein Problem: nginx macht ETags dabei schwach (`W/"v3"`), GoMnom wertet sie als dieselbe Version.
- Danach prüfen: Ein Passkey lässt sich unter *Konto* nur anlegen, wenn `X-Forwarded-Proto` ankommt; die Logs sollten echte Client-Adressen zeigen, nicht bei jeder Anfrage dieselbe Docker-Adresse.

## Geheimnisse

Jede Einstellung akzeptiert auch `<KEY>_FILE` mit dem Pfad einer Datei **im Container**, die den Wert enthält; ein Zeilenumbruch am Ende wird entfernt. Das gilt etwa für `GOMNOM_SMTP_PASSWORD`, `GOMNOM_OIDC_CLIENT_SECRET`, `GOMNOM_AI_API_KEY`, `GOMNOM_VAPID_PRIVATE_KEY` und `GOMNOM_TOTP_KEY`, zum Beispiel mit einem Compose-Secret:

```yaml
services:
  gomnom:
    environment:
      GOMNOM_SMTP_PASSWORD_FILE: /run/secrets/smtp_password
    secrets: [smtp_password]

secrets:
  smtp_password:
    file: ./secrets/smtp_password   # lesbar für GOMNOM_UID, z. B. chown 1000:1000 und chmod 600
```

Entweder den Wert oder `_FILE` setzen: beides zugleich, auch ein leeres `GOMNOM_SMTP_PASSWORD=` in der `.env`, bricht den Start mit einer Fehlermeldung ab.

`GOMNOM_TOTP_KEY` verschlüsselt die Geheimnisse der Authenticator-Apps ([ADR 0016](adr/0016-two-factor-authentication.md)). Ohne ihn erzeugt GoMnom beim ersten Start einen Schlüssel und legt ihn in der Datenbank ab; ein gestohlenes Backup enthält dann beides. Einen erzeugen mit `openssl rand -base64 32`, als Secret außerhalb des Datenvolumes ablegen und eine Kopie getrennt von den Backups aufbewahren. Geht der Schlüssel verloren oder wird er gewechselt, meldet das Log beim Start, wie viele Einrichtungen nicht lesbar sind; die Betroffenen melden sich per Passkey oder Recovery-Code an (oder per `gomnom user reset-2fa`) und richten die App neu ein. Einen erzeugten Schlüssel aus der Datenbank übernehmen, ohne neu einzurichten: [FAQ](faq.md#wie-übernehme-ich-den-erzeugten-schlüssel-aus-der-datenbank-ohne-neu-einzurichten).

## Raspberry Pi

- Ein 64-Bit-System verwenden (Raspberry Pi OS 64-bit, Debian arm64); das arm64-Image läuft auf Pi 3, 4 und 5.
- `volumes/` besser auf eine SSD oder einen guten USB-Stick legen als auf die SD-Karte: SQLite schreibt im WAL-Modus häufig, aber wenig.
- Arbeitsspeicher ist kein Thema (siehe Lasttest unten); ein Pi Zero 2 W reicht für einen Haushalt, ist bei der Anmeldung aber langsam.
- Ohne öffentliche Domain: im LAN über HTTP betreiben (ohne Passkeys und ohne Push auf Smartphones) oder einen Tunnel nutzen (z. B. Tailscale, Cloudflare Tunnel) und `GOMNOM_PUBLIC_BASE_URL` auf dessen Adresse setzen.

## Überwachung

`GOMNOM_METRICS_LISTEN_ADDR=:9090` setzen und diesen Port im eigenen Netz mit Prometheus abfragen:

```yaml
scrape_configs:
  - job_name: gomnom
    static_configs: [{ targets: ["gomnom:9090"] }]
```

| Metrik                                                                                                              | Bedeutung                               |
| ------------------------------------------------------------------------------------------------------------------- | --------------------------------------- |
| `gomnom_build_info`                                                                                                 | Version und Schema                      |
| `gomnom_http_requests_total`, `gomnom_http_request_duration_seconds`                                                | Anfragen nach Route und Status, Latenz  |
| `gomnom_ai_jobs_total`, `gomnom_ai_provider_requests_total`, `gomnom_ai_tokens_total`, `gomnom_ai_cost_cents_total` | KI-Aufträge und Provider-Nutzung        |
| Go-Laufzeit- und Prozessmetriken                                                                                    | Speicher, Goroutinen, Dateideskriptoren |

Sinnvolle Alarme: 10 Minuten ohne erfolgreichen Abruf; 5xx-Anteil über ein paar Prozent; steigende `gomnom_ai_provider_requests_total{outcome="error"}`. `/healthz` (Prozess) und `/readyz` (Datenbank und Schema) dienen Container-Healthchecks; das Image hat einen `HEALTHCHECK`.

Logs gehen als JSON nach stdout (`GOMNOM_LOG_FORMAT=text` für Menschen). Sie enthalten Request-IDs und Client-Adressen, nie Tokens oder Passwörter.

## Backups

- Vor jeder Migration schreibt GoMnom ein Backup nach `GOMNOM_BACKUP_DIR` (Standard `volumes/gomnom/backups`).
- Regelmäßige Backups im laufenden Betrieb, z. B. täglich per Cron:

  ```bash
  docker compose exec -T gomnom /gomnom backup /data/backups/gomnom-$(date +%F).db
  find volumes/gomnom/backups -name 'gomnom-*.db' -mtime +14 -delete
  ```

  Backups sind konsistent (SQLite `VACUUM INTO`) und enthalten personenbezogene Daten, auch Allergien: verschlüsselt außer Haus kopieren (z. B. restic, borg).
- Wiederherstellen: `docker compose stop gomnom`, dann `docker compose run --rm gomnom restore --force /data/backups/<Datei>`, dann wieder starten. Migrationen laufen beim Start.
- Die CI stellt in jedem Build ein Backup des vorigen Releases wieder her (`scripts/upgrade-test.sh`), Backups überstehen also Upgrades. Die eigene Wiederherstellung ab und zu auf einem zweiten Rechner testen.

## Upgrades

```bash
docker compose pull && docker compose up -d
```

- Migrationen laufen beim Start nach einem automatischen Backup. Vor Hauptversionen die Release Notes lesen.
- Downgrades werden nicht unterstützt: Das Schema geht nur vorwärts. Zurück geht es, indem man das vor der Migration geschriebene Backup mit dem älteren Image wiederherstellt.
- Push-Abos überstehen Upgrades, solange der VAPID-Schlüssel bleibt (er liegt in der Datenbank oder in `GOMNOM_VAPID_PRIVATE_KEY_FILE`). Dasselbe gilt für Authenticator-Apps und `GOMNOM_TOTP_KEY`.

## Hosting für mehrere Haushalte

- `GOMNOM_SIGNUP_ENABLED=true` lässt Menschen selbst ein Konto mit eigenem Haushalt anlegen; sonst entstehen Konten nur über Einladungen und `gomnom user create-owner`.
- Quoten: `GOMNOM_QUOTA_HOUSEHOLDS_PER_USER`, `GOMNOM_QUOTA_MEMBERS_PER_HOUSEHOLD`, `GOMNOM_QUOTA_RECIPES_PER_HOUSEHOLD`.
- Betreiber-CLI: `gomnom user list|disable|enable`, `gomnom household list|delete`, `gomnom user set-password`, `gomnom user reset-2fa`.
- `GOMNOM_REQUIRE_2FA=managers` (oder `all`) verlangt von allen, die einen Haushalt verwalten und sich per Passwort anmelden, eine Authenticator-App.
- Rate Limits: 20 Anmeldungen pro Minute und Adresse (danach eine pro Minute); 5 Versuche pro Konto, gezählt vor der Prüfung und nach einer erfolgreichen Anmeldung zurückgesetzt, danach einer alle 5 Minuten. Wer eine E-Mail-Adresse kennt, kann die Passwort-Anmeldung dieses Kontos deshalb für einige Minuten blockieren; Passkeys und Single Sign-on funktionieren weiter. Das ist der Preis dafür, dass sich Passwörter praktisch nicht erraten lassen; URL-Importe pro Haushalt 30 am Stück, danach einer alle 10 Sekunden (`GOMNOM_URL_IMPORT_BURST`, `GOMNOM_URL_IMPORT_INTERVAL`); Grenzen für Testnachrichten und Bestätigungsmails (pro Mitglied), Einladungsmails (pro Mitglied und Haushalt) und Passwortänderungen (5 sofort pro Konto, danach eine alle 15 Minuten).

## Lasttest

`scripts/loadtest/run.sh <Image> [CPUs] [Speicher] [Nutzer]` startet das Image mit Ressourcengrenzen, bereitet einen Haushalt mit veröffentlichtem Plan vor und lässt k6-Nutzer Abstimmung, Plan, Einkaufsliste, Rezepte, Vorrat und Bewertungen lesen und Einträge abhaken (etwa eine Anfrage alle 125 ms pro Nutzer).

| Budget                  | Nutzer | Anfragen/s | p95 lesen | p95 schreiben | Fehler | Speicher |
| ----------------------- | ------ | ---------- | --------- | ------------- | ------ | -------- |
| 1 CPU (x86), 1 GiB      | 20     | 147        | 8 ms      | 4 ms          | 0 %    | 43 MiB   |
| 0,25 CPU (x86), 512 MiB | 50     | 113        | 690 ms    | 1,4 s         | 0 %    | –        |

Ein Haushalt erzeugt wenige Anfragen pro Minute; selbst der Viertelkern verkraftet weit mehr als viele Haushalte gleichzeitig. Diese Läufe nähern einen Pi mit CPU-Grenzen auf einem x86-Rechner an; Messungen auf echter Raspberry-Pi-Hardware stehen noch aus.
