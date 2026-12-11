# KI-Apps anbinden (ChatGPT, Claude, Claude Code)

GoMnom hat einen MCP-Endpunkt. Darüber kann eine KI-App wie ChatGPT, Claude oder Claude Code mit deinem Haushalt arbeiten:

- **Rezepte vorschlagen und anlegen**: Die App sucht in eurer Sammlung, schlägt Neues vor und legt es mit Zutaten aus dem Katalog an. Neue Rezepte kommen ab der nächsten Abstimmung in Frage; eine laufende Abstimmung ändert sich nicht.
- **Rezepte und den Zutatenkatalog lesen**, z. B. um Doppelte zu vermeiden.
- **Wochenplan und Einkaufsliste lesen**, z. B. um Preise für das zu recherchieren, was wirklich gekauft wird, und **pro Posten eintragen, wo es ihn gibt**: Die Liste zeigt die Posten dann nach Markt gruppiert.
- **Nährwerte und Preise pflegen**: Zutaten ohne Werte finden, Nährwerte mit Grundlage und Quelle eintragen, Einkäufe vom Kassenbon erfassen oder recherchierte Referenzpreise setzen.
- **KI-Aufträge abarbeiten** (nur Owner und Admins): Rezeptvorschläge für die Abstimmung, eine bessere Reihenfolge für den Wochenplan, freie Zutatenzeilen dem Katalog zuordnen.

Die App handelt **in deinem Namen**, in **einem** Haushalt und nur mit den Rechten, die du beim Verbinden bestätigst, nie mit mehr, als deine Rolle erlaubt. Sie kann nie abstimmen, Mitglieder verwalten oder dein Konto ändern. GoMnom prüft alles, was sie liefert: Zutaten, Allergene, Ernährungsregeln, Geräte.

## Voraussetzungen

- Die Instanz läuft über HTTPS und `GOMNOM_PUBLIC_BASE_URL` ist gesetzt. Dann ist der Endpunkt automatisch an. Abschalten lässt er sich mit `GOMNOM_MCP_HTTP_ENABLED=false`.
- Die Adresse steht unter Zahnrad → *Integrationen* → *MCP-Adresse*, z. B. `https://meals.example.org/mcp`.
- Für KI-Aufträge muss die KI im Haushalt eingeschaltet sein: Zahnrad → *KI* → **KI für diesen Haushalt einschalten**.

## So läuft das Verbinden

1. Du trägst die MCP-Adresse in der App ein (siehe unten).
2. Die App öffnet GoMnom im Browser. Wenn du nicht angemeldet bist, meldest du dich an.
3. Du siehst, welche App sich verbinden will und wohin es danach zurückgeht. Du wählst den Haushalt und die Rechte. Rechte, nach denen die App nicht gefragt hat (etwa solche aus einer neueren GoMnom-Version), stehen darunter, nicht angehakt; hake sie an, wenn die App sie bekommen soll.

   ![Zustimmungsseite](../images/getting-started/de/10-connect.png)

4. Mit **Verbinden** geht es zurück zur App. Ab jetzt arbeitet sie ohne erneute Anmeldung.

Bestätige nur Anfragen, die du gerade selbst gestartet hast. Den Namen gibt die App selbst an; verlässlich ist die Adresse, zu der es zurückgeht.

## ChatGPT

1. In ChatGPT die Einstellungen öffnen und bei *Apps und Konnektoren* (Connectors) unter *Erweitert* den **Entwicklermodus** einschalten. In Team- und Firmenkonten muss das zuerst ein Admin erlauben.
2. Einen eigenen MCP-Server bzw. Konnektor anlegen: Name `GoMnom`, Adresse `https://meals.example.org/mcp`, Authentifizierung **OAuth**.
3. ChatGPT öffnet die Zustimmungsseite von GoMnom; danach steht GoMnom im Chat zur Verfügung.

OpenAI benennt die Menüs öfter um und legt fest, welche Tarife eigene MCP-Server nutzen und dort auch schreiben dürfen. Maßgeblich ist die Hilfe von OpenAI zum Entwicklermodus. Nach einem GoMnom-Update mit neuen Werkzeugen im Konnektor auf **Aktualisieren** klicken.

## Claude (Web und Desktop)

Einstellungen → *Konnektoren* → **Benutzerdefinierten Konnektor hinzufügen**, Adresse `https://meals.example.org/mcp` eintragen und verbinden. Die Anmeldung läuft wie oben.

## Claude Code

```bash
claude mcp add --transport http gomnom https://meals.example.org/mcp
```

Dann in Claude Code `/mcp` aufrufen, `gomnom` wählen und anmelden; der Browser öffnet die Zustimmungsseite. Mit `-s user` steht GoMnom in allen Projekten zur Verfügung, mit `-s project` landet die Adresse (ohne Token) in `.mcp.json` des Projekts.

**Ohne Browser**, z. B. für einen Agenten auf einem Server: einen Service-Account anlegen (Zahnrad → *Integrationen* → *Neuer Service-Account*) und das Token mitschicken:

```bash
claude mcp add --transport http gomnom https://meals.example.org/mcp \
  --header "Authorization: Bearer gmn_…"
```

![Neuer Service-Account](../images/getting-started/de/09-service-account.png)

Ein Service-Account gehört dem Haushalt, nicht einer Person. Für Aufträge braucht er **Agent: Rezept-Aufträge übernehmen** (`jobs:claim`) und **Agent: Ergebnisse liefern** (`jobs:complete`), für Rezepte **Rezepte lesen** und **Rezepte anlegen**, für den Katalog **Nährwerte pflegen** (`nutrition:write`), **Einkäufe erfassen** (`prices:write`) und **Referenzpreise pflegen** (`prices:estimate`). Über *Bearbeiten* auf der Integrationsseite lassen sich Rechte später ohne neues Token ergänzen oder entfernen. Das Token wird nur einmal angezeigt; in `.mcp.json` gehört es nicht, dort `${GOMNOM_TOKEN}` schreiben und das Token in der Shell setzen.

**Ganz lokal** (Instanz ohne HTTPS oder Endpunkt abgeschaltet): Das Image bringt den MCP-Server auch für stdio mit, Claude Code startet ihn dann als Container:

```bash
claude mcp add --env GOMNOM_MCP_TOKEN=gmn_… --transport stdio gomnom \
  -- docker run -i --rm -e GOMNOM_MCP_TOKEN nerdoe/gomnom:1.0.0-rc10 mcp --url https://meals.example.org
```

## Beispiele

> Schlag mir drei vegetarische Gerichte mit Kürbis vor, die es bei uns noch nicht gibt, und leg sie in GoMnom an.

> Mach aus diesem Rezept ein GoMnom-Rezept: …

> Gibt es offene GoMnom-Aufträge? Dann bearbeite sie.

Für bessere Ergebnisse mit Claude Code gibt es den Skill [`skills/meal-planning/SKILL.md`](../../skills/meal-planning/SKILL.md). Kopier den Ordner `skills/meal-planning` nach `~/.claude/skills/`.

## Werkzeuge

| Werkzeug                   | Recht             | Was es tut                                                                                                 |
| -------------------------- | ----------------- | ---------------------------------------------------------------------------------------------------------- |
| `search_recipes`           | `recipes:read`    | Rezepte des Haushalts nach Text und Tag suchen                                                             |
| `get_recipe`               | `recipes:read`    | Ein Rezept mit Zutaten, Schritten, Allergenen und Ernährungsformen                                         |
| `search_ingredients`       | `recipes:read`    | Zutaten im Katalog finden (deutsch, englisch, Synonyme)                                                    |
| `add_recipe`               | `recipes:write`   | Neues Rezept anlegen; jede Zeile braucht eine Zutat aus dem Katalog                                        |
| `get_mealplan`             | `calendar:read`   | Den beschlossenen Wochenplan einer Woche (per Woche oder Datum)                                            |
| `get_shopping_list`        | `shopping:read`   | Die Einkaufsliste einer Woche: was zu kaufen ist, auf Packungen gerundet, Vorrat abgezogen, mit Preisen    |
| `assign_stores`            | `shopping:write`  | Pro Posten eintragen, wo er gekauft wird (Markt, Produktnotiz); erneut aufrufbar, abgehakte Posten bleiben |
| `list_ingredients`         | `recipes:read`    | Zutaten mit Nährwerten und Preisen, gefiltert nach dem, was fehlt                                          |
| `get_ingredient_data`      | `recipes:read`    | Nährwerte, Beobachtungen und Referenzpreis einer Zutat                                                     |
| `set_ingredient_nutrition` | `nutrition:write` | Nährwerte des Haushalts pro 100 g mit Grundlage und Quelle setzen                                          |
| `add_price_observation`    | `prices:write`    | Einen echten Einkauf erfassen, etwa vom Kassenbon                                                          |
| `set_reference_price`      | `prices:estimate` | Einen recherchierten oder geschätzten Referenzpreis setzen                                                 |
| `claim_job`                | `jobs:claim`      | Den ältesten wartenden KI-Auftrag übernehmen                                                               |
| `get_result_schema`        | `jobs:claim`      | Das Schema für das Ergebnis eines Auftrags                                                                 |
| `heartbeat_job`            | `jobs:claim`      | Die Bearbeitungszeit eines Auftrags verlängern                                                             |
| `complete_job`             | `jobs:complete`   | Das Ergebnis liefern; GoMnom prüft es und meldet Fehler zur Korrektur                                      |
| `fail_job`                 | `jobs:complete`   | Einen Auftrag mit Begründung zurückgeben                                                                   |

Eine App sieht nur die Werkzeuge, für die sie Rechte hat. Die Katalog-Werkzeuge schreiben höchstens 500 Änderungen pro Verbindung und Tag; jede Änderung steht mit dem Namen der App im Aktivitätsprotokoll. Details: [ADR 0018](adr/0018-catalog-data.md).

## Verbindung trennen

- Jede Person: *Konto* → *Verbundene Apps* → **Trennen**.
- Owner und Admins: Zahnrad → *Integrationen* → *Verbundene Apps* zeigt alle Verbindungen des Haushalts.

Eine Verbindung endet auch, wenn die Person den Haushalt verlässt oder ihr Konto löscht. Verliert sie die Rolle Owner oder Admin, funktionieren die Auftragswerkzeuge sofort nicht mehr.

## Sicherheit

- Anmeldung nach OAuth 2.1 mit PKCE. Die App bekommt nie dein Passwort.
- Zugangs-Tokens gelten eine Stunde und nur für `/mcp`, nicht für die übrige API. Refresh-Tokens gelten 30 Tage und werden bei jeder Nutzung ersetzt; wird ein altes noch einmal benutzt, endet die Verbindung.
- Rücksprung-Adressen müssen HTTPS sein oder auf dem eigenen Rechner liegen (`localhost`).
- Jede Verbindung und jede Änderung steht im Aktivitätsprotokoll mit Person und App. Details: [ADR 0013](adr/0013-remote-mcp-endpoint.md).

## Probleme

| Meldung                                 | Ursache und Lösung                                                                                |
| --------------------------------------- | ------------------------------------------------------------------------------------------------- |
| `404` unter `/mcp`                      | Endpunkt aus: `GOMNOM_PUBLIC_BASE_URL` mit `https://` setzen, `GOMNOM_MCP_HTTP_ENABLED` prüfen.   |
| „Die App konnte nicht verbunden werden“ | Die App hat eine Rücksprung-Adresse geschickt, die nicht registriert ist. In der App neu starten. |
| „Anfrage abgelaufen“                    | Die Zustimmung muss innerhalb von zehn Minuten erfolgen. In der App neu verbinden.                |
| `claim_job` findet nie etwas            | KI im Haushalt aus oder gerade kein Auftrag fällig.                                               |
| Werkzeug meldet `403`                   | Das Recht fehlt oder die Rolle reicht nicht (Aufträge: Owner oder Admin). Neu verbinden.          |
