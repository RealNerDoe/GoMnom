# ADR 0009: Authentifizierung

- **Status:** Angenommen
- **Datum:** 2026-12-02

## Entscheidung

- Mitglieder melden sich bei GoMnom selbst an (Konten in der Datenbank), nie über eine Messenger-Identität.
- **Passkeys (WebAuthn)** sind die Standard-Anmeldung, mehrere pro Konto. **Passwörter** (Argon2id) sind der Fallback. **OIDC** (Authorization Code mit PKCE) ist optional für Betreiber mit eigenem Identity Provider; Konten werden nur ausdrücklich durch einen angemeldeten Nutzer verknüpft, nie automatisch über die E-Mail-Adresse.
- Sessions nutzen ein `__Host-`-Cookie (`Secure`, `HttpOnly`, `SameSite=Lax`, damit Deep Links aus Benachrichtigungen funktionieren), werden bei Anmeldung und Rollenwechsel erneuert und gleiten auf eigenen Geräten bis zu 30 Tage. Kritische Aktionen verlangen eine frische Anmeldung.
- Schreibzugriffe mit Cookie-Anmeldung brauchen ein CSRF-Token im Header und eine Same-Origin-Prüfung. Anfragen mit Bearer-Token akzeptieren nie Cookies (getrennte Middleware).
- Der erste Owner wird nur per CLI angelegt; es gibt keinen Web-Einrichtungsassistenten und standardmäßig keine öffentliche Selbstregistrierung.
- **Keine Magic Links** in Benachrichtigungen: Link-Vorschauen in Messengern und Mail-Scanner rufen Links automatisch auf und würden Einmal-Tokens verbrauchen.
- **Kein Abstimmen im Messenger**: Das würde Messenger-Identitäten zur Autorisierung machen.
- Agenten und Integrationen nutzen Bearer-Tokens mit Scopes, an einen Haushalt gebunden (Präfix `gmn_`, nur der Hash wird gespeichert, widerrufbar, mit Ablauf).
