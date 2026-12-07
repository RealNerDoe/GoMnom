# ADR 0008: Benachrichtigungskanäle: Web Push und E-Mail

- **Status:** Angenommen
- **Datum:** 2026-12-02

## Kontext

Messenger überbringen nur Hinweise und Links; Abstimmung und alle Entscheidungen finden in der PWA statt. Geprüft wurden Web Push, E-Mail, Telegram, Slack, Matrix, ntfy, generische Webhooks, Signal, WhatsApp und Threema.

## Entscheidung

- Umgesetzt werden nur **Web Push** (VAPID, aus der PWA, ohne Drittanbieter-Konto) und **E-Mail** (SMTP des Betreibers).
- Die Zustellung läuft über die transaktionale Outbox mit Dedupe-Schlüssel; ein ausfallender Kanal blockiert nie Abstimmung oder Finalisierung.
- Nachrichten enthalten keine Präferenzen, Ernährungsdaten oder Tokens. Links sind normale Deep Links in die PWA; sie melden nie an.
- E-Mail-Adressen werden bestätigt, bevor sie Benachrichtigungen erhalten.
- Vorerst abgelehnt: Signal (keine offizielle Bot-API; nur über ein inoffizielles Gateway mit eigener Telefonnummer und Wartungsrisiko), WhatsApp (Geschäftskonto, Vorlagenfreigabe, Kosten pro Nachricht), Threema (kostenpflichtiges Gateway). Telegram, Slack, Matrix, ntfy und Webhooks sind technisch machbar und können später hinter derselben Sender-Schnittstelle ergänzt werden.

## Konsequenzen

- iOS und iPadOS zeigen Push-Benachrichtigungen nur für eine zum Home-Bildschirm hinzugefügte PWA; E-Mail ist der Fallback.
