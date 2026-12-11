# ADR 0019: Wo kaufen: ein Markt pro Posten der Einkaufsliste

- **Status:** Angenommen
- **Datum:** 2026-12-11

## Kontext

Einmal pro Woche, nach der Abstimmung, soll die KI-App eines Haushalts recherchieren, wo die Posten der Einkaufsliste am günstigsten sind, und die Liste für den Einkauf nach Märkten aufteilen. Die Preise werden nur an diesem Tag gebraucht; eine Preisdatenbank für Märkte und Produkte ist nicht gewünscht. Die App kann die Liste schon lesen (`get_shopping_list`), aber nichts hineinschreiben.

## Entscheidung

- Jeder Posten der Einkaufsliste einer Woche bekommt zwei optionale Felder: **Markt** (Freitext, höchstens 40 Zeichen, z. B. „ALDI Nord Lurup“) und **Produktnotiz** (Freitext, höchstens 120 Zeichen, z. B. „ja! Basmatireis 1 kg, 1,99 €“).
- Sie gehören nur zur Liste dieser Woche. Wie der Abhak-Status überstehen sie Neuberechnungen der Liste und verschwinden mit ihr; über die Woche hinaus wird nichts aufbewahrt.
- Die Einkaufsliste in der PWA zeigt die Posten nach Markt gruppiert, sobald ein Posten einen Markt hat; Posten ohne Markt bilden eine eigene Gruppe. Mitglieder können Markt und Notiz eines Postens ändern oder löschen.
- KI-Apps setzen sie mit einem MCP-Werkzeug für die ganze Liste, `assign_stores` (Woche und pro Posten-ID Markt und Notiz). Es braucht das neue Recht `shopping:write`, das sonst nichts erlaubt.
- Das Werkzeug lässt sich jederzeit erneut aufrufen, etwa einen Tag später mit anderen Angeboten: Es überschreibt Markt und Notiz. Abgehakte Posten bleiben unverändert, weil sie schon gekauft sind; die Antwort nennt sie als übersprungen.
- GoMnom vergleicht keine Preise, optimiert nichts und ruft keine Webseiten ab. Welcher Markt am günstigsten ist, ist die Recherche der App; GoMnom speichert das Ergebnis und zeigt es an.

## Konsequenzen

- Ein Aufruf pro Woche macht aus der Liste einen Einkaufsweg; danach ist nichts zu pflegen.
- Keine neuen Tabellen: zwei Spalten an den Posten der Einkaufsliste. Der Haushaltsexport enthält sie mit den Listen.
- Unterwegs recherchierte Preise kann die App weiterhin als Referenzpreise oder nach dem Einkauf als Beobachtungen speichern (ADR 0018); das bleibt freiwillig.

## Verworfene Alternativen

- **Märkte, Produkte mit EAN, Marktpreise und eine Einkaufsoptimierung in GoMnom:** verworfen, zu viel für eine wöchentliche Aufgabe; der Haushalt müsste Daten pflegen, die er nicht aufbewahren will.
- **Ein Markt pro Zutat statt pro Posten:** verworfen; der günstigste Markt wechselt mit den Angeboten jeder Woche.
