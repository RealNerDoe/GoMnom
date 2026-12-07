# Schnellstart

GoMnom in fünf Minuten auf dem eigenen Rechner ausprobieren, mit einem Mail-Fänger für Einladungen und Bestätigungen. Für eine echte Installation mit Domain und HTTPS siehe [Betrieb](operations.md).

Voraussetzung: Docker mit Compose.

## 1. Verzeichnis und Einstellungen

```bash
mkdir -p ~/gomnom-test && cd ~/gomnom-test
curl -fsSLO https://raw.githubusercontent.com/RealNerDoe/GoMnom/canon/compose.yaml
mkdir -p volumes/gomnom
cat > .env <<'ENV'
GOMNOM_IMAGE=nerdoe/gomnom:edge
GOMNOM_PUBLIC_BASE_URL=http://localhost:8080
GOMNOM_SMTP_HOST=mailpit
GOMNOM_SMTP_PORT=1025
GOMNOM_SMTP_TLS=none
GOMNOM_SMTP_FROM=GoMnom <gomnom@localhost>
ENV
```

- `edge` ist der neueste Entwicklungsstand; für alles, was bleiben soll, ein Release festlegen (z. B. `nerdoe/gomnom:1.0.0`).
- Der Container läuft als UID/GID 1000 und schreibt nach `volumes/gomnom`. Hat dein Benutzer eine andere ID, `GOMNOM_UID=…` und `GOMNOM_GID=…` ergänzen (siehe `id -u`, `id -g`).
- `GOMNOM_SIGNUP_ENABLED=true` erlaubt, dass Menschen selbst Konten anlegen.

## 2. Starten

```bash
docker compose --profile dev up -d    # GoMnom und Mailpit
docker compose logs -f gomnom         # auf "gomnom started" warten, dann Strg+C
```

## 3. Erstes Konto

```bash
read -rsp 'Passwort (mind. 12 Zeichen): ' pw; echo
printf '%s\n' "$pw" | docker compose exec -T gomnom /gomnom user create-owner \
  --email du@example.org --name Du --household Zuhause --locale de --password-stdin; unset pw
```

## 4. Ausprobieren

- App: <http://localhost:8080>. `localhost` gilt als sicherer Kontext, Passkeys und Web Push funktionieren also ohne HTTPS.
- Mails: <http://localhost:8025> (Mailpit) zeigt Bestätigungs- und Einladungsmails.
- Startrezepte hinzufügen, den Zeitplan setzen (Zahnrad neben dem Haushalt → *Einstellungen*) und ein zweites Mitglied einladen (*Mitglieder → Jemanden einladen*); den Link aus Mailpit in einem privaten Fenster öffnen.

## Aktualisieren und aufräumen

```bash
docker compose pull && docker compose --profile dev up -d   # neueres Image
docker compose --profile dev down                            # stoppen
rm -rf volumes                                               # Testdaten löschen
```
