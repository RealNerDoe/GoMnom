# ADR 0018: Herkunft von Nährwerten, Referenzpreise und Katalogpflege durch KI-Apps

- **Status:** Vorgeschlagen
- **Datum:** 2026-12-11

## Kontext

GoMnom schätzt Nährwerte und Kosten pro Rezept, Portion und Woche. Beides hängt an Daten je Zutat:

- **Nährwerte** pro 100 g kommen für eingebaute Zutaten vom Betreiber (`gomnom nutrition import`) oder vom Haushalt, dessen Werte vorgehen. Sie tragen Quelle, Referenz und Stand, aber nicht, ob ein Wert offiziell ist, von einem Etikett stammt oder geschätzt ist.
- **Preise** sind Beobachtungen eines Haushalts: was er wo und wann bezahlt hat, mit Verlauf. Ohne Beobachtung sind die Kosten unbekannt. Beträge sind Euro-Cent; die API liefert schon `currency: "EUR"`.

Viele Haushalte haben bei beidem Lücken. Über MCP verbundene KI-Apps (ADR 0013) könnten sie füllen, können heute aber nur Zutaten suchen. Zwei Risiken stehen dem entgegen: Eine KI kann geschätzte Werte als Fakten ausgeben, und geschätzte Preise, als Beobachtungen gespeichert, würden den Preisverlauf verfälschen.

## Entscheidung

### Nährwerte: Grundlage und Urheber

- Jeder Satz Nährwerte bekommt eine **Grundlage**: `official` (eine Nährwertdatenbank wie USDA FoodData Central), `manufacturer` (das Etikett eines bestimmten Produkts) oder `estimated` (ein Durchschnitt ohne prüfbare Quelle).
- Die Grundlage ist getrennt davon, **wer die Werte eingetragen hat**: der Import des Betreibers, ein Mitglied oder eine KI-App (mit ihrem Namen). Beides wird gespeichert und angezeigt, etwa „offiziell laut KI-App *Assistent*, Quelle FDC 170000“. Eine von einer KI-App behauptete Grundlage erscheint als solche Behauptung; `official` und `manufacturer` verlangen eine Quellenangabe.
- Neuer Nährwert **gesättigte Fettsäuren** (`saturatedFat`, g pro 100 g). Energie in kJ wird aus kcal berechnet (× 4,184), nicht gespeichert.
- Der Import des Betreibers setzt die Grundlage mit `--basis` (Standard `official`).

### Preise: Beobachtungen und Referenzpreise

- **Preisbeobachtungen** bleiben, was sie sind: ein echter Einkauf mit Datum, Laden und Quelle. KI-Apps dürfen sie nur mit dem eigenen Scope `prices:write` erfassen (etwa aus einem Kassenbon).
- Neu sind **Referenzpreise**: pro Haushalt und Zutat ein aktueller Wert, recherchiert oder geschätzt, mit Grundlage (`researched` oder `estimated`), Quelle, Referenz, Stand und Urheber. Sie erscheinen nie im Preisverlauf; wird einer ersetzt, hält das Aktivitätsprotokoll den alten und den neuen Wert fest.
- Referenzpreise gibt es **nur pro Haushalt, nie für die ganze Instanz**. Jeder Haushalt entscheidet selbst, woher seine Preise kommen, zum Beispiel von seiner eigenen KI-App, die andere Dienste nutzt.
- **Kostenberechnung** pro Zutatenzeile: die neueste Beobachtung des Haushalts, wenn sie jünger ist als dessen Grenze, sonst der Referenzpreis, sonst unbekannt. Die Grenze ist eine Haushaltseinstellung, standardmäßig **12 Monate** (1 bis 60).
- Die Kostenanzeige zeigt die Zusammensetzung: aus Beobachtungen, aus Referenzpreisen, unbekannt. Etwa „5,42 € · 3,80 € aus beobachteten Preisen, 1,62 € aus Referenzpreisen; 70 % beobachtet“.

### Währung pro Haushalt

- Jeder Haushalt legt seine **Währung** fest (ISO-4217-Code, Standard `EUR`). Alle Beträge sind ganze Zahlen in der **kleinsten Einheit** dieser Währung (Cent bei EUR); die Zahl der Nachkommastellen kommt aus ISO 4217 (2 bei EUR, 0 bei JPY).
- Preise und Referenzpreise speichern die Währung, in der sie erfasst wurden. GoMnom **rechnet nicht um**: Nach einem Wechsel der Währung bleiben Werte in der alten Währung bei Berechnungen außen vor und sind in der Oberfläche markiert.
- Die API benennt Beträge neutral: aus `priceCents` wird `priceMinor`, daneben `currency`. Das ist eine inkompatible Änderung der API vor 1.0.0 und steht in den Release Notes.
- KI-Budgets der Instanz (`GOMNOM_AI_PRICE_*`) bleiben in Euro-Cent; sie betreffen den Betreiber, nicht den Haushalt.

### Rechte für KI-Apps

- Neue Scopes, aus, solange sie beim Verbinden (ADR 0013) oder für einen Service-Account nicht erteilt werden:
  - `nutrition:write`: Nährwerte des Haushalts setzen und entfernen.
  - `prices:write`: Preisbeobachtungen erfassen und entfernen.
  - `prices:estimate`: Referenzpreise setzen und entfernen.
- Lesen bleibt bei `recipes:read`; eigene Lese-Scopes gibt es nicht, damit bestehende Verbindungen behalten, was sie können.
- Keine Schalter pro MCP-Tool: Tools folgen den Scopes, `tools/list` zeigt nur erlaubte Tools, und der Server prüft jeden Aufruf erneut.
- Mitglieder behalten ihre Rechte in der PWA; jedes Mitglied darf wie bisher Nährwerte und Preise seines Haushalts pflegen.

### MCP-Tools

| Tool                       | Scope             | Zweck                                                                                                                                      |
| -------------------------- | ----------------- | ------------------------------------------------------------------------------------------------------------------------------------------ |
| `list_ingredients`         | `recipes:read`    | Zutaten des Haushalts mit Blättern und Filtern: fehlende Nährwerte, kein Preis, Beobachtung älter als die Grenze, kein Referenzpreis       |
| `get_ingredient_data`      | `recipes:read`    | Nährwerte mit Grundlage, Quelle und Urheber; Beobachtungen; Referenzpreis                                                                  |
| `set_ingredient_nutrition` | `nutrition:write` | Werte des Haushalts setzen (nur die angegebenen Nährwerte ändern sich); Grundlage Pflicht, Quellenangabe bei `official` und `manufacturer` |
| `add_price_observation`    | `prices:write`    | Einen Einkauf mit Datum, Laden und Quelle erfassen                                                                                         |
| `set_reference_price`      | `prices:estimate` | Den Referenzpreis setzen oder ersetzen                                                                                                     |

- Grenzen pro Verbindung: höchstens 500 Schreibvorgänge pro Tag; darüber `429`.
- Jeder Schreibvorgang landet im Aktivitätsprotokoll mit Verbindung, alten und neuen Werten.

### Oberfläche

- Zutatenseite: Nährwerte mit Grundlage, Quelle (als Link, wenn es eine bekannte Datenbank ist) und Urheber; Beobachtungen und Referenzpreis getrennt.
- Rezept und Woche: Kosten mit Aufteilung nach Herkunft und dem Anteil beobachteter Preise.
- Haushaltseinstellungen: Währung und Altersgrenze für Beobachtungen.

## Konsequenzen

- Lücken bei Nährwerten und Preisen lassen sich von der eigenen KI-App eines Haushalts füllen, nachvollziehbar und ohne beobachtete Daten zu verfälschen.
- Geschätzte Werte sind immer erkennbar; Behauptungen einer KI-App erscheinen als Behauptungen.
- Migration: Nährwerte bekommen `basis` (bestehende: `official` beim Import des Betreibers, `estimated` bei Haushaltswerten ohne Referenz) und `saturated_fat_g`; Preise bekommen `currency` (`EUR`); neue Tabelle für Referenzpreise; Haushalte bekommen Währung und Altersgrenze.
- Inkompatible Änderung der API (`priceMinor`) vor 1.0.0; PWA, MCP-Adapter und Doku ändern sich mit.
- Neue Angriffsfläche: schreibende Tools für KI-Apps. Grenzen, Protokoll mit alten und neuen Werten und Tests auf allen Ebenen; Teil des Sicherheitsreviews vor 1.0.0.
- Ziel: 1.0.0, davor ein weiterer Release Candidate und eine Prüfung der neuen Teile.

## Verworfene Alternativen

- **Referenzpreise für die ganze Instanz:** verworfen. Preise hängen von Region und Laden ab; jeder Haushalt entscheidet über seine Quellen.
- **Geschätzte Preise als Beobachtungen:** verworfen; sie würden den Preisverlauf und den Anteil beobachteter Preise verfälschen.
- **Eigene Lese-Scopes (`nutrition:read`, `prices:read`):** verworfen; bestehende Verbindungen verlören Zugriff, und Kosten und Nährwerte sind ohnehin an jedem Rezept sichtbar.
- **Ein Schalter pro MCP-Tool:** verworfen zugunsten von Scopes, die auch für die REST-API gelten.
- **Eingebaute Zutaten per KI-App in jedem Haushalt füllen:** für eingebaute Zutaten verworfen; deren Werte kommen einmal aus dem Import offizieller Daten durch den Betreiber.
