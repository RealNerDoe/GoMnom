# ADR 0019: Märkte, Produkte und ein optimierter Einkauf

- **Status:** Vorgeschlagen
- **Datum:** 2026-12-11

## Kontext

Seit ADR 0018 kann eine KI-App die Einkaufsliste einer Woche lesen und Preise erfassen: beobachtete (was der Haushalt bezahlt hat) und einen Referenzpreis pro Zutat. Haushalte wollen mehr:

- **Wiederkehrende Produkte:** Jede Woche fragt die App erneut, welcher Reis gemeint ist. Ein Haushalt kauft immer wieder dieselben Produkte (Marke, Packungsgröße, EAN).
- **Mehrere Märkte:** Die Preise unterscheiden sich zwischen den Märkten in der Nähe, und Angebote wechseln wöchentlich. Ein Referenzpreis pro Zutat kann nicht sagen „1,99 € bei ALDI, 2,49 € bei REWE“.
- **Wo was kaufen:** Der günstigste Einkauf ist selten „alles im jeweils billigsten Markt“: Jeder weitere Markt kostet Zeit. Eine KI-App kann Preise recherchieren, aber Summe, Packungsrundung und Abwägung sollen nachvollziehbar und prüfbar sein, nicht die Rechnung eines Sprachmodells.

GoMnom kennt heute weder Märkte noch Produkte. Beobachtungen haben ein Freitextfeld `store`, Referenzpreise ein Freitextfeld `region`.

## Entscheidung

### Märkte

- Ein Haushalt führt eine kurze Liste von **Märkten** (höchstens 10): Name, Kette (Freitext, z. B. REWE), optional Adresse oder Link, und ob der Markt aktiv ist. Jedes Mitglied darf sie pflegen; sie gehören dem Haushalt wie die Preise.
- Preisbeobachtungen und Marktpreise verweisen auf einen Markt der Liste; das Freitextfeld `store` der Beobachtungen bleibt für Einkäufe anderswo.

### Produkte

- Ein Haushalt führt **Produkte**: ein konkreter Artikel mit Name, Marke, Packung (Menge und Einheit, wie die Packungen im Katalog), optional EAN (GTIN-8/13, mit Prüfziffer) und optional einem Link pro Markt.
- Ein Produkt gehört zu genau einer Zutat des Katalogs (eingebaut oder eigene). Eine Zutat kann mehrere Produkte haben; eines lässt sich als **bevorzugt** markieren.
- Produkte sind Daten des Haushalts, werden nie zwischen Haushalten geteilt und sind keine instanzweite Produktdatenbank.

### Marktpreise

- Ein **Marktpreis** ist der Preis eines Produkts in einem Markt: Betrag in der Währung des Haushalts (kleinste Einheit), Art `regulär` oder `Angebot`, gültig von/bis (Angebote enden), Quelle und Nachweis (Link, Prospekt) und wer ihn eingetragen hat (Mitglied oder KI-App, wie in ADR 0018).
- Marktpreise sind recherchierte Preise wie Referenzpreise: Sie landen nie im Verlauf der Beobachtungen. Wer ein Produkt in einem Markt kauft, erfasst wie bisher eine Beobachtung.
- Ein abgelaufenes Angebot wird ignoriert; ein regulärer Preis folgt den Altersregeln aus ADR 0018 (aktuell, veraltet, dann ungenutzt).
- Der Referenzpreis pro Zutat bleibt der Rückfall für Zutaten ohne Produkte oder Marktpreise.

### Optimierter Einkauf

- Für die Einkaufsliste einer Woche berechnet GoMnom einen **Einkauf**: für jeden zu kaufenden Posten, welches Produkt in welchem Markt, wie viele Packungen und die Kosten; nach Markt gruppiert, mit Summe und den Posten ohne Preis.
- **Abwägung:** eine Haushaltseinstellung „ein weiterer Markt muss mindestens X sparen“ (Standard 3,00 €, in der Währung des Haushalts) und „höchstens N Märkte“ (Standard 3). GoMnom vergleicht den besten Einkauf für jede Auswahl aktiver Märkte bis N (bei höchstens 10 Märkten und N = 3 sind das höchstens 175 Auswahlen) und nimmt den günstigsten, nachdem für jeden Markt über den ersten hinaus X aufgeschlagen wurde. Bei Gleichstand gewinnen weniger Märkte.
- Die Packungsrundung nutzt die benötigten Mengen der Einkaufsliste: 700 g bei Packungen zu 500 g heißt zwei Packungen. Reste werden nicht angerechnet.
- Der Einkauf wird auf Anfrage berechnet und nicht gespeichert; er ändert sich mit jedem Preis.
- Die PWA zeigt den Einkauf auf der Einkaufsseite als alternative Ansicht, nach Markt gruppiert. Abhaken funktioniert wie in der normalen Liste.

### KI-Apps

- Neues Recht `stores:write` für Märkte, Produkte und Marktpreise, damit eine App recherchieren kann, ohne Einkäufe erfassen zu dürfen (`prices:write`), und umgekehrt.
- Neue MCP-Werkzeuge: `list_stores`, `list_products` (mit Marktpreisen), `set_product` (anlegen oder ändern, mit EAN), `set_store_price` und `get_basket` (der optimierte Einkauf einer Woche, nur lesend mit `shopping:read`).
- Die App recherchiert und ordnet Produkte zu; GoMnom speichert, prüft und rechnet. Jede Änderung steht mit altem und neuem Wert im Aktivitätsprotokoll, wie in ADR 0018.
- GoMnom ruft selbst nie Webseiten von Märkten ab. Woher die Preise kommen (Seiten der Märkte, Prospekte, Vergleichsportale), entscheiden und verantworten App und Haushalt; für sie gelten die Nutzungsbedingungen dieser Seiten.

## Konsequenzen

- Wiederkehrende Einkäufe brauchen keine Rückfragen: Das bevorzugte Produkt einer Zutat beantwortet „welcher Reis“.
- Die Kostenschätzung von Rezepten und Plänen kann Marktpreise des bevorzugten Produkts vor dem Referenzpreis nutzen.
- Neue Tabellen (Märkte, Produkte, Marktpreise) und Haushaltseinstellungen; der Haushaltsexport enthält sie.
- Mehr Daten pro Haushalt zu pflegen; ohne Märkte und Produkte funktioniert alles wie bisher.
- Angebote sind kurzlebig: Die App muss sie wöchentlich auffrischen, am besten nach der Abstimmung. GoMnom plant das nicht selbst ein.

## Verworfene Alternativen

- **Produktdatenbank für die ganze Instanz** (geteilte EANs und Preise): verworfen aus denselben Gründen wie instanzweite Referenzpreise in ADR 0018: Preise hängen von Region und Markt ab, und geteilte Daten bräuchten Moderation und Lizenzen.
- **Die KI-App rechnet den Einkauf:** verworfen; Summen und Packungsrundung müssen exakt und reproduzierbar sein, und das Ergebnis soll in der PWA und in jeder App gleich sein.
- **Exakte Optimierung über alle Marktkombinationen ohne Grenzen:** unnötig; bei höchstens 10 Märkten und höchstens N davon ist die Suche klein und exakt.
- **Preise in GoMnom abrufen (Crawler):** verworfen; Nutzungsbedingungen, wechselnde Seitenstrukturen und Ratenbegrenzungen machen ihn fragil, und der Betreiber würde für Daten fremder Seiten verantwortlich.
