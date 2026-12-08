# ADR 0016: Zwei-Faktor-Anmeldung

- **Status:** Angenommen
- **Datum:** 2026-12-08

## Kontext

GoMnom kennt drei Anmeldewege (ADR 0009): Passkeys als Standard, Passwörter als Fallback und optional OIDC. Dazu kommen Wiederherstellungscodes für den Notfall.

- Ein **Passkey** ist schon ein starker Faktor: Er ist an das Gerät gebunden, lässt sich nicht abfischen und verlangt meist Fingerabdruck, Gesicht oder PIN.
- Bei **OIDC** entscheidet der Identity Provider des Betreibers über weitere Faktoren.
- Ein **Passwort** allein ist der schwache Weg. Es kann wiederverwendet, erraten oder abgefischt werden. Gerade Owner und Admins, die Mitglieder, Tokens und KI-Apps verwalten, melden sich aber oft per Passwort an, etwa auf Geräten ohne Passkey-Unterstützung.

Mit vielen Haushalten auf einer Instanz (ADR 0014) wiegt ein übernommenes Konto schwerer. Es fehlt ein zweiter Faktor für die Anmeldung per Passwort.

## Entscheidung

### Was als zweiter Faktor gilt

- **TOTP** (RFC 6238, 6 Ziffern, 30 Sekunden, SHA-1 für die Kompatibilität mit gängigen Authenticator-Apps). Pro Konto höchstens ein TOTP-Gerät.
- **Ein Passkey** des Kontos, als zweiter Schritt nach dem Passwort.
- **Ein Wiederherstellungscode**, einmalig, wie bisher.
- **Nicht** angeboten werden SMS und Codes per E-Mail: SMS ist leicht umzuleiten, und Codes per Mail schützen nicht, wenn das Postfach übernommen ist. Mail-Scanner und Link-Vorschauen sind ein weiterer Grund (ADR 0009, keine Magic Links).

### Wann der zweite Faktor verlangt wird

- **Passwort-Anmeldung** eines Kontos mit bestätigtem TOTP: immer. Ein Passkey allein macht die Passwort-Anmeldung nicht zweistufig, damit bestehende Konten ihr Verhalten nicht ungefragt ändern; ist TOTP eingerichtet, gilt ein Passkey des Kontos als zweiter Schritt.
- **Passkey-Anmeldung:** nie. Der Passkey erfüllt beide Faktoren.
- **OIDC-Anmeldung:** nie. Dafür ist der Identity Provider zuständig.
- **Anmeldung mit Wiederherstellungscode:** nie. Der Code ersetzt beide Faktoren, gilt nur einmal und ist für den Fall gedacht, dass Passkey und Authenticator fehlen.
- **Frische Anmeldung für kritische Aktionen** (`/auth/reauthenticate`): Wer sich per Passwort bestätigt, braucht ebenfalls den zweiten Faktor.

### Ablauf der Anmeldung

1. `POST /auth/password-login` prüft das Passwort. Ist ein zweiter Faktor eingerichtet, antwortet der Server mit `401` und dem Problemtyp `second-factor-required`. Die Antwort enthält eine **ausstehende Anmeldung** (Token, nur als Hash gespeichert, fünf Minuten gültig, an das Konto gebunden) und die möglichen Faktoren.
2. Die PWA fragt nach dem Code oder dem Passkey und schickt ihn mit dem Token an `POST /auth/second-factor`.
3. Erst dann entsteht die Sitzung. Vorher gibt es kein Cookie und keinen Zugriff.

- Höchstens fünf Versuche pro ausstehender Anmeldung, danach ist sie ungültig. Zusätzlich greift das bestehende Rate-Limit für Anmeldungen pro Konto und pro Adresse.
- Ein TOTP-Code gilt im aktuellen Zeitfenster und in je einem davor und danach. Der zuletzt verwendete Zeitschritt wird gespeichert; **derselbe Code wird nie zweimal angenommen**.
- Die Antwort auf ein falsches Passwort unterscheidet sich nicht danach, ob ein zweiter Faktor eingerichtet ist. Man erfährt also nicht, ob ein Konto 2FA nutzt, ohne das Passwort zu kennen.

### Einrichten und Entfernen

- Unter *Konto* → *Sicherheit*. Einrichten und Entfernen verlangen eine **frische Anmeldung**.
- Beim Einrichten erzeugt der Server das Geheimnis. Die PWA zeigt es als QR-Code (lokal erzeugt, kein externer Dienst) und als Text. Aktiv wird es erst, wenn ein gültiger Code bestätigt wurde.
- Hat das Konto noch keine Wiederherstellungscodes, werden beim Einrichten zehn erzeugt und einmal angezeigt.
- Einrichten und Entfernen stehen im Aktivitätsprotokoll und lösen eine E-Mail an die Person aus (falls SMTP eingerichtet ist).
- **Betreiber** können einen verlorenen zweiten Faktor nur per CLI zurücksetzen: `gomnom user reset-2fa --email …`. Das wird protokolliert, und die Person bekommt eine E-Mail. Maintainer (ADR 0014) können das bewusst nicht, aus demselben Grund, aus dem sie keine Passwörter setzen.

### Pflicht für Konten

- Neue Einstellung **`GOMNOM_REQUIRE_2FA`**: `off` (Standard), `managers` (Owner und Admins in mindestens einem Haushalt) oder `all`.
- Als erfüllt gilt die Pflicht, wenn das Konto **ein bestätigtes TOTP** oder **kein Passwort** hat (nur Passkey oder OIDC): Dann bleibt kein schwacher Weg über das Passwort. Ein Konto mit Passwort und nur einem Passkey braucht trotzdem TOTP, weil seine Passwort-Anmeldung sonst einstufig bliebe.
- Wer die Pflicht nicht erfüllt, kommt nach der Anmeldung nur auf die Seite zum Einrichten. Die Sitzung erlaubt bis dahin nur diese Seite, das Abmelden und die Abfrage des eigenen Kontos; alle übrigen Aufrufe antworten mit `403` und `second-factor-setup-required`.
- Die Pflicht wird bei **jeder Anfrage** gegen den aktuellen Stand geprüft und gilt damit sofort auch für laufende Sitzungen: wenn der Betreiber sie einschaltet, wenn jemand Owner oder Admin wird oder wenn TOTP entfernt wird.
- Haushalte können die Pflicht nicht selbst festlegen. Ein Konto kann in mehreren Haushalten sein, und ein Haushalt soll keine Regeln für das ganze Konto setzen.

### Speicherung

- Neue Tabelle `totp_credentials`: Konto, verschlüsseltes Geheimnis, zuletzt verwendeter Zeitschritt, eingerichtet am, bestätigt am.
- Das TOTP-Geheimnis lässt sich nicht hashen, weil der Server es zum Prüfen braucht. Es wird mit **AES-256-GCM** verschlüsselt. Der Schlüssel kommt aus **`GOMNOM_TOTP_KEY`** (besser `GOMNOM_TOTP_KEY_FILE`). Fehlt er, erzeugt GoMnom beim ersten Start einen und speichert ihn in der Datenbank, wie den VAPID-Schlüssel. Das schützt dann nicht gegen eine gestohlene Datenbank oder Sicherung; die Doku empfiehlt deshalb einen getrennt abgelegten Schlüssel.
- Ein Wechsel des Schlüssels macht alle TOTP-Einrichtungen ungültig. Betroffene melden sich per Passkey oder Wiederherstellungscode an und richten TOTP neu ein. GoMnom meldet beim Start, wenn TOTP-Einrichtungen mit dem aktuellen Schlüssel nicht lesbar sind.
- Ausstehende Anmeldungen werden wie andere kurzlebige Einträge regelmäßig aufgeräumt.
- Der Datenexport des Kontos nennt, ob und seit wann TOTP eingerichtet ist, nie das Geheimnis.

## Konsequenzen

- Anmeldungen per Passwort lassen sich mit einem zweiten Faktor absichern. Wer Passkeys oder OIDC nutzt, merkt davon nichts.
- Betreiber können 2FA für Owner und Admins oder für alle verlangen, ohne Passkey-Nutzer zu stören.
- Die Anmeldung per Passwort wird zweistufig. Die PWA, die E2E-Tests für die Anmeldung und die Doku (*Erste Schritte*, [Rollen](../roles.md), [Datenschutz](../privacy.md), [Betrieb](../operations.md)) müssen das abbilden.
- Neue Angriffsfläche: ausstehende Anmeldungen, Wiederholungen von Codes, das Zurücksetzen per CLI und die Verschlüsselung der Geheimnisse. Sie brauchen Tests und gehören zu jedem Sicherheitsreview.
- Eine neue Migration für `totp_credentials` und die ausstehenden Anmeldungen. Bestehende Tabellen ändern sich nicht.
- Der Maintainer-Bereich (ADR 0014) nutzt dieselbe TOTP-Prüfung, aber eigene Tabellen und eigene Geheimnisse.
