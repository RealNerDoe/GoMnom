# FAQ

Fragen aus dem Betrieb von GoMnom, mit kurzen Antworten und Links zu den Details.

## Anmeldung und Sicherheit

### Was passiert, wenn ich `GOMNOM_TOTP_KEY` nicht setze?

Die Zwei-Faktor-Anmeldung ([ADR 0016](adr/0016-two-factor-authentication.md)) funktioniert trotzdem. Der Schlüssel verschlüsselt die Geheimnisse der Authenticator-Apps; ohne eigenen Schlüssel kümmert sich GoMnom selbst darum:

1. Beim Start sucht GoMnom einen gespeicherten Schlüssel in der Datenbank (Tabelle `instance_secrets`, Name `totp_key`), wie beim Web-Push-Schlüssel.
2. Gibt es keinen, erzeugt GoMnom einmalig einen zufälligen 32-Byte-Schlüssel, speichert ihn dort und schreibt ins Log: `generated a key for TOTP secrets and stored it in the database; set GOMNOM_TOTP_KEY_FILE to keep it apart from backups`.
3. Jeder weitere Start nutzt denselben Schlüssel. Neustarts, Upgrades und das Wiederherstellen eines Backups ändern daran nichts.

Der Nachteil: Schlüssel und verschlüsselte Geheimnisse liegen in derselben Datenbank und damit gemeinsam in jedem Backup. Wer ein Backup in die Hände bekommt, kann die Geheimnisse entschlüsseln. Passwörter bleiben geschützt (Argon2id-Hashes); kennt jemand aber das Passwort einer Person, liefert ihm ein gestohlenes Backup auch deren zweiten Faktor.

Für eine Instanz im Heimnetz mit verschlüsselten Backups kann das vertretbar sein. Sonst gleich zu Beginn einen eigenen Schlüssel setzen, bevor jemand eine App einrichtet:

```bash
openssl rand -base64 32 > secrets/gomnom_totp_key   # lesbar für GOMNOM_UID, z. B. chown 1000:1000 und chmod 600
```

und als `GOMNOM_TOTP_KEY_FILE` übergeben (siehe [Geheimnisse](operations.md#geheimnisse) und die [Beispiel-.env](dotenv.md)). Eine Kopie getrennt von den Backups aufbewahren: Ohne den Schlüssel sind alle eingerichteten Authenticator-Apps unbrauchbar.

### Was passiert, wenn ich `GOMNOM_TOTP_KEY` später setze oder ändere?

Ab dann nutzt GoMnom nur noch den eingestellten Schlüssel und ignoriert den aus der Datenbank. Vorher eingerichtete Authenticator-Apps lassen sich nicht mehr entschlüsseln; das Log meldet beim Start, wie viele Einrichtungen betroffen sind (`TOTP setups cannot be decrypted with the current key`).

Die Betroffenen melden sich per Passkey oder Recovery-Code an und richten die App unter *Konto → Anmeldung und Sicherheit* neu ein. Haben sie beides nicht, entfernt der Betreiber die App mit `gomnom user reset-2fa --email <E-Mail>`; die Person meldet sich dann mit dem Passwort an und richtet sie neu ein.

### Wie übernehme ich den erzeugten Schlüssel aus der Datenbank, ohne neu einzurichten?

Den erzeugten Schlüssel als eigenen übernehmen; dann bleiben alle Einrichtungen gültig. Einen Befehl dafür gibt es nicht, und das Image enthält weder Shell noch `sqlite3`. Es geht deshalb mit `sqlite3` auf dem Host, bei gestopptem Container (Pfade für das Compose-Setup):

```bash
docker compose stop gomnom
umask 077
sqlite3 volumes/gomnom/gomnom.db "SELECT value FROM instance_secrets WHERE name = 'totp_key';" > secrets/gomnom_totp_key
```

1. Prüfen, dass die Datei eine Zeile Base64 enthält, und sie `GOMNOM_UID` geben (z. B. `chown 1000:1000`).
2. Als Secret einbinden und `GOMNOM_TOTP_KEY_FILE` setzen (siehe [Geheimnisse](operations.md#geheimnisse)).
3. GoMnom starten und das Log prüfen: Es darf keine Meldung über nicht entschlüsselbare TOTP-Einrichtungen geben. Zur Sicherheit einmal mit einer Authenticator-App anmelden.
4. Erst dann den Schlüssel aus der Datenbank entfernen, damit neue Backups ihn nicht mehr enthalten:

   ```bash
   docker compose stop gomnom
   sqlite3 volumes/gomnom/gomnom.db "DELETE FROM instance_secrets WHERE name = 'totp_key';"
   docker compose start gomnom
   ```

Ältere Backups enthalten den Schlüssel weiterhin. Löschen oder so sicher aufbewahren wie den Schlüssel selbst.

### Jemand hat seine Authenticator-App verloren und keine Recovery-Codes. Was nun?

Mit einem Passkey des Kontos kann sich die Person weiter anmelden und die App selbst entfernen oder ersetzen. Sonst führt der Betreiber `gomnom user reset-2fa --email <E-Mail>` aus (mit Compose: `docker compose exec gomnom /gomnom user reset-2fa --email <E-Mail>`). Die Person bekommt eine E-Mail, meldet sich mit dem Passwort an und richtet die App neu ein.
