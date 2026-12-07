# ADR 0006: Abstimmungs- und Auswahlregeln

- **Status:** Angenommen
- **Datum:** 2026-12-02

## Kontext

Ein Haushalt stimmt jede Woche über vorgeschlagene Gerichte ab. Der erste Anwendungsfall hat zwei Mitglieder; bei zwei Stimmen liegen die Summen zwischen −2 und +4, Gleichstände an der Auswahlgrenze sind also der Normalfall. Eine Stichwahl mit derselben Skala reproduziert sie meist nur. Alle folgenden Regeln sind konfigurierbare Standards pro Haushalt.

## Entscheidung

**Koch-Slots.** Die Woche wird durch eine Haushaltsvorlage aus Koch-Ereignissen beschrieben: Tag, Klasse (`single` oder `batch`) und Zahl der abgedeckten Mahlzeiten. Die Vorlage ist voll konfigurierbar. Standard: sieben Abendessen als 3 einzelne + 2 Batch-Ereignisse (Batch Montag→Dienstag und Donnerstag→Freitag; einzeln Mittwoch, Samstag, Sonntag). Vorschläge tragen eine Klasse; jede Klasse wird getrennt ausgewählt. Pro Slot werden zwei Vorschläge angeboten.

**Stimmzettel.** `love = 2`, `like = 1`, `neutral = 0`, `dislike = −1`, `veto` schließt das Gericht aus. Höchstens 3 Vetos pro Person und Zyklus; ein Veto gilt nur für diesen Zyklus (dauerhafte Ausschlüsse sind Präferenzen). Ernährungsregeln und Allergien filtern Vorschläge vor der Abstimmung und lassen sich nicht übergehen. Eine fehlende Stimme zählt 0 Punkte, wird in der Beteiligung aber getrennt von `neutral` angezeigt.

**Auswahl** (`Select(candidates, votes, k, rules, rng)`, eine reine Funktion):

1. Kandidaten mit Veto entfernen.
2. Nach Gesamtpunktzahl ordnen.
3. Gleichstände auflösen nach: höchste Einzelstimme im Minimum → weniger Dislikes → mehr Loves. Nie nach ID.
4. Verbleibender Gleichstand an der Grenze: standardmäßig **Los** (gleichverteilt, ohne Zurücklegen); ab 3 Teilnehmern standardmäßig **Stichwahl** („wähle m aus n“). Beides ist konfigurierbar.
5. Gerichte mit negativer Summe oder einem Dislike werden nur als markierte Lückenfüller gewählt.
6. Das Ergebnis hat genau k Gewinner oder ist ausdrücklich `incomplete`. Kandidaten, Tie-Break-Stufe, Losergebnis und Regelversion werden gespeichert; eine Wiederholung lost nie neu.

Wurde gar keine Stimme abgegeben, werden zulässige Kandidaten ausgelost und das Ergebnis als Fallback gekennzeichnet.

**Zeitplan** (Zeitzone des Haushalts, Standard Europe/Berlin): Generierung bis Samstag 20:00, Abstimmung Sonntag 09:00 bis Dienstag 18:00, Finalisierung Mittwoch 15:00 für den folgenden Montag bis Sonntag. Melden alle Teilnehmer ihren Stimmzettel als fertig, wird der Plan früher veröffentlicht. Admins können eine Woche im Voraus überspringen. Ein veröffentlichter Plan kann von Owner und Admins geändert werden; jede Änderung erzeugt eine neue Planversion.

## Konsequenzen

- Stichwahlen sind umgesetzt, werden von Zwei-Personen-Haushalten aber selten genutzt.
- Jeder Zufall läuft über eine injizierbare Zufallsquelle und ist in Tests reproduzierbar.
