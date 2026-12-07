# ADR 0012: Persönliche Zutatenausschlüsse

- **Status:** Angenommen
- **Datum:** 2026-12-07

## Kontext

Mitglieder geben ihre Allergien als eines der 14 Allergene an, die in der EU gekennzeichnet werden müssen (Verordnung 1169/2011, Anhang II). Viele echte Unverträglichkeiten stehen nicht auf dieser Liste: Steinobst (oft eine Kreuzallergie zu Birkenpollen), Nachtschattengewächse, Kiwi, Fruktose, Histamin. Eine Abneigung unter *Vorlieben* beeinflusst Vorschläge nur sanft; sie hält ein Gericht nicht aus der Abstimmung heraus.

Kategorien einzeln zu ergänzen (zuerst Steinobst, dann die nächste) hieße, den Katalog für jede davon zu markieren, und würde trotzdem nie alle abdecken. Allergene wirken ohnehin nur über Markierungen an Katalogzutaten.

## Entscheidung

- Jedes Mitglied kann **einzelne Katalogzutaten** als harte Regel ausschließen, neben seinen Allergenen und auf derselben Seite (*Allergien und Unverträglichkeiten* im Benutzermenü). Beispiel: Kirsche, Pfirsich, Aprikose und Pflaume bei einer Steinobst-Allergie.
- Die Ausschlüsse verhalten sich wie Allergene:
  - Sie gehören zum **Konto** und gelten in jedem Haushalt des Mitglieds. Das gilt jetzt auch für die Allergene, die bisher pro Mitgliedschaft gespeichert waren: Eine Person hat einen Satz harter Regeln, egal wo sie isst.
  - Sie sind **privat**: Nur das Mitglied selbst sieht und ändert sie, sonst niemand, auch nicht Owner und Admins. Andere sehen nur, dass ein Rezept ausgeschlossen ist, nie wegen wem.
  - Sie sind **harte Regeln** für die Bestandsauswahl, die KI-Generierung und übernommene KI-Ergebnisse: Ein Rezept mit einer ausgeschlossenen Zutat wird nie vorgeschlagen. Wie bei Allergenen bleibt ein Rezept mit Zeilen ohne Katalogzutat außen vor, solange ein Mitglied Ausschlüsse hat, weil es sich nicht prüfen lässt.
  - Die KI erhält die Vereinigung der ausgeschlossenen Zutaten-IDs aller Mitglieder, ohne Namen.
  - Sie gehören zum Datenexport des Mitglieds und werden mit dem Konto gelöscht.
- Höchstens 50 ausgeschlossene Zutaten pro Mitglied. Ausschließen lassen sich mitgelieferte Zutaten und eigene Zutaten der Haushalte des Mitglieds; eine eigene Zutat wirkt nur in ihrem Haushalt.
- Die 14 EU-Allergene bleiben, wie sie sind. Weitere Allergen-Kategorien kommen nicht hinzu.
- Speicherung: Migration 0019 ergänzt Allergene und ausgeschlossene Zutaten am Konto und führt die Allergene jeder Person aus allen ihren Haushalten dort zusammen, es geht also nichts verloren (angewendete Migrationen ändern sich nie, ADR 0002). Die alte Spalte an der Mitgliedschaft wird nicht mehr gelesen.
- API: `GET`/`PUT /api/v1/me/diet`; Allergene über den Mitglieder-Endpunkt zu setzen funktioniert weiter und ändert ebenfalls das Konto.

## Konsequenzen

- Jede Unverträglichkeit lässt sich ausdrücken, ohne dass jemand neue Kategorien im Katalog pflegt.
- Mitglieder wählen die Zutaten selbst aus. Eine spätere Schnellauswahl („Steinobst: Kirsche, Pfirsich, Aprikose, Pflaume, …“) kann das erleichtern, ohne die Regel zu ändern.
- Jeder Ausschluss verkleinert den Bestand; mit vielen Ausschlüssen oder nicht zugeordneten Rezepten bekommt die Abstimmung womöglich weniger Vorschläge. Dann greift die bestehende Behandlung zu weniger Vorschläge (Auffüllen, Entscheidung nötig).
- [roles.md](../roles.md), [privacy.md](../privacy.md) und der KI-Abschnitt der Doku werden mit der Umsetzung angepasst.
