# ADR 0013: MCP-Endpunkt über HTTPS

- **Status:** Angenommen
- **Datum:** 2026-12-07

## Kontext

GoMnom brachte einen MCP-Server nur als `gomnom mcp --url <Instanz>` mit. Er spricht stdio: Der MCP-Client startet ihn als lokalen Prozess (praktisch als Docker-Container), und er ruft die HTTP-API mit dem Token eines Service-Accounts auf. Das funktioniert für Claude Code und andere Desktop-Clients, aber:

- **Web-Clients können keine lokalen Prozesse starten.** ChatGPT und Claude im Browser erreichen MCP-Server nur über HTTPS und melden sich per OAuth an; ein eingefügtes Bearer-Token nehmen sie nicht.
- Selbst für Claude Code ist Docker dazwischen ein Umweg: ein Image laden, ein Container pro Sitzung, Netzwerkeinstellungen für lokale Instanzen.
- Langlebige Tokens in Client-Konfigurationen zu kopieren ist der schwächste Teil der Einrichtung.
- Der Agent konnte nur geplante Aufträge abarbeiten. Rezepte aus einem Chat heraus vorzuschlagen und anzulegen („drei Kürbisgerichte, die wir noch nicht haben“) ging nicht, obwohl das der wichtigste Anwendungsfall ist.

## Entscheidung

### Endpunkt und Werkzeuge

- GoMnom stellt MCP selbst unter **`/mcp`** bereit, über **Streamable HTTP**. Jede Anfrage bekommt genau ein JSON-Objekt als Antwort; es gibt keine Sitzungen und keine vom Server geöffneten Streams (`GET` und `DELETE` antworten mit 405). Ausgehandelt werden die Protokollstände 2024-11-05 bis 2025-11-25.
- Werkzeuge:
  - Aufträge wie bisher: `claim_job`, `get_result_schema`, `heartbeat_job`, `complete_job`, `fail_job`;
  - Rezepte und Katalog: `search_recipes`, `get_recipe`, `search_ingredients`, `add_recipe`.
- `tools/list` zeigt nur die Werkzeuge, die die Rechte des Tokens erlauben.
- Jedes Werkzeug läuft als interner Aufruf der REST-API mit dem Token des Aufrufers. Rechte, Rollen, Prüfungen und Protokoll sind damit genau die der API; die MCP-Schicht hat keine eigenen Regeln, außer dass `add_recipe` für jede Zeile eine Katalogzutat verlangt. (Seit 1.0.0-rc13 nimmt `add_recipe` wie der URL-Import auch Zeilen außerhalb des Katalogs an; sie bleiben nicht zugeordnet, und das Ergebnis des Werkzeugs nennt sie.)
- Über MCP angelegte Rezepte landen in der Rezeptsammlung des Haushalts, markiert als vom Agenten angelegt (Herkunft `agent`), und kommen ab der nächsten Abstimmung in Frage. Eine laufende Abstimmung ändert sich nicht.
- Der stdio-Server `gomnom mcp` bleibt und bietet dieselben Werkzeuge.

### Anmeldung

GoMnom ist sein eigener OAuth-2.1-Autorisierungsserver:

- **Erkennung:** Protected Resource Metadata (RFC 9728) unter `/.well-known/oauth-protected-resource` und `…/mcp`, Authorization Server Metadata (RFC 8414). Eine Anfrage ohne Token bekommt 401 mit `resource_metadata`.
- **Clients:** Jeder Client gilt als öffentlicher Client mit PKCE (`token_endpoint_auth_method: none`), egal was er angibt; ein mitgeschicktes Geheimnis wird ignoriert (RFC 7591 überlässt das dem Server). Unbrauchbare Rücksprung-Adressen und Grant-Typen in den Metadaten werden ignoriert, nicht abgelehnt. Ein Client ist auf einem von zwei Wegen bekannt:
  - Client-ID-Metadatendokumente: Die Client-ID ist eine https-Adresse; das Dokument wird mit dem SSRF-sicheren Fetcher geladen und einen Tag lang zwischengespeichert;
  - dynamische Registrierung (RFC 7591): mit Rate-Limit, höchstens 1000 Clients; Clients ohne Verbindung werden nach 30 Tagen entfernt.
- **Rücksprung-Adressen:** https oder http auf Loopback (dort darf der Port wechseln, RFC 8252); keine eigenen Schemata, keine Fragmente.
- **Ablauf:** Authorization Code mit PKCE (nur S256), `state`, `iss` in der Antwort (RFC 9207). Der Resource Indicator (RFC 8707) wird geprüft, wenn er mitkommt.
  - `/oauth/authorize` speichert die Anfrage zehn Minuten und schickt den Browser zur Zustimmungsseite `/connect` der PWA, bei Bedarf über die Anmeldung.
  - Probleme mit dem Client oder seiner Rücksprung-Adresse werden dort angezeigt, nie weitergeleitet.
- **Zustimmung:** Die Person wählt **einen Haushalt** und die Rechte.
  - Angeboten werden `recipes:read`, `recipes:write`, `jobs:claim` und `jobs:complete`.
  - Die Auftragsrechte brauchen Owner oder Admin.
  - Die Seite sagt, dass der Name von der App selbst stammt, und zeigt, wohin es zurückgeht.
- **Im Namen der Person:** Eine verbundene App handelt als die Person, die zugestimmt hat, in diesem Haushalt, mit den bestätigten Rechten, nie über die Rolle der Person hinaus.
  - Die Rolle wird bei jedem Aufruf geprüft. Wer Owner oder Admin verliert, verliert sofort die Auftragswerkzeuge; wer den Haushalt verlässt, beendet die Verbindung.
  - Das Aktivitätsprotokoll nennt Person und App (`via`).
- **Tokens:**
  - Codes gelten fünf Minuten und nur einmal; ein wiederholter Code widerruft die Verbindung.
  - Zugangs-Tokens (`gmo_…`) gelten eine Stunde und nur für `/mcp`; die REST-API lehnt sie ab.
  - Refresh-Tokens (`gmr_…`) gelten 30 Tage und werden bei jeder Nutzung ersetzt; ein wiederverwendetes altes widerruft die Verbindung.
  - Der Widerruf folgt RFC 7009.
  - Gespeichert werden nur Hashes (Migration 0020).
- **Verbundene Apps:** Jede Person sieht und trennt ihre eigenen unter *Konto*. Owner und Admins sehen und trennen die des Haushalts unter *Integrationen*. Die Verbindungen gehören zum Datenexport des Kontos.
- **Tokens von Service-Accounts** (`gmn_…`) funktionieren an `/mcp` weiter als Bearer-Tokens, damit Claude Code und Agenten auf Servern sich ohne Browser verbinden können.

### Betrieb

- **Standardmäßig an**, wenn `GOMNOM_PUBLIC_BASE_URL` https ist (oder eine Loopback-Adresse für lokale Tests) und eine PWA die Zustimmungsseite ausliefert. `GOMNOM_MCP_HTTP_ENABLED=false` schaltet ihn ab.
- An `/mcp` wird `Origin` geprüft (DNS-Rebinding). Es gibt Rate-Limits pro Token (Werkzeugaufrufe) und pro Adresse (Registrierung, Token-Endpunkt).
- Die HTTP-Metriken tragen die Routen `mcp` und `POST /oauth/token` sowie die übrigen OAuth-Routen.
- `GET /api/v1/system/info` meldet den Endpunkt als `mcpUrl`; die PWA zeigt ihn unter *Integrationen*.
- Der Service Worker beantwortet `/oauth/`, `/mcp` und `/.well-known/` nie aus seinem Cache.

## Konsequenzen

- ChatGPT, Claude im Browser und Claude Code verbinden sich nur mit der Adresse; Rezepte lassen sich aus einem Chat heraus vorschlagen und anlegen. Die Einrichtung beschreibt [ai-apps.md](../ai-apps.md).
- GoMnom bekommt einen Autorisierungsserver und damit neue Angriffsfläche: Rücksprung-Adressen, PKCE, Token-Bindung, Zustimmung und Widerruf. Sie sind durch Tests abgedeckt (`internal/httpapi/mcp_test.go`, `internal/service/oauth_test.go`, `web/e2e/mcp.spec.ts`) und gehören zu jedem künftigen Sicherheitsreview. Die bestehende OIDC-Anmeldung (ADR 0009) bleibt unberührt; dort ist GoMnom Client, hier Server.
- Reverse Proxies müssen `/mcp`, `/oauth/` und `/.well-known/` an GoMnom durchreichen; ein Proxy für den ganzen Host tut das bereits. Weil der Endpunkt einfaches JSON antwortet, braucht es keine Einstellungen für Streaming.
- Weitere Werkzeuge (z. B. Wochenplan oder Einkaufsliste lesen) können später denselben Endpunkt nutzen; jedes braucht ein eigenes Recht und eine eigene Entscheidung.
