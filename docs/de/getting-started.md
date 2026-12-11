# Erste Schritte

Eine kurze Tour für neue Nutzerinnen und Nutzer: anmelden, Haushalt einrichten, Leute einladen, abstimmen, kochen, einkaufen. Für die Installation siehe [Schnellstart](quickstart.md) (lokal ausprobieren) oder [Betrieb](operations.md) (echter Server).

So läuft eine Woche in GoMnom:

1. GoMnom schlägt Gerichte für die nächste Woche vor (aus euren Rezepten, optional mit KI).
2. Alle im Haushalt stimmen ab, bis zur Frist.
3. Aus dem Ergebnis entsteht der Wochenplan, mit Kochtagen und Resten.
4. Die Einkaufsliste rechnet sich daraus, abzüglich eures Vorrats.
5. Nach dem Essen bewertet ihr die Gerichte; das fließt in künftige Vorschläge ein.

Die Fristen laufen automatisch, Benachrichtigungen kommen per Push oder E-Mail.

## 1. Anmelden

![Anmeldeseite](../images/getting-started/de/01-login.png)

- Das erste Konto legt der Betreiber auf dem Server an (`gomnom user create-owner`). Alle weiteren kommen per Einladungslink.
- Oben rechts stellst du die Sprache um (DE/EN).
- Nach der ersten Anmeldung lohnt ein **Passkey** (Fingerabdruck, Gesicht oder Geräte-PIN) unter *Konto* im Menü hinter deinem Avatar. Dort erzeugst du auch Recovery-Codes für den Notfall. Wenn du dich per Passwort anmeldest, kannst du dort außerdem eine **Authenticator-App** hinzufügen; die Anmeldung per Passwort fragt dann zusätzlich nach einem 6-stelligen Code. Manche Instanzen verlangen das für Owner und Admins.

## 2. Übersicht

![Übersicht](../images/getting-started/de/02-overview.png)

Oben findest du die fünf Bereiche: **Übersicht**, **Abstimmung**, **Wochenplan**, **Einkauf** und **Bewertungen**. Daneben:

- der **Haushaltswähler** (hier „Zuhause“), wenn du in mehreren Haushalten bist,
- das **Zahnrad** für die Haushaltsverwaltung (Rezepte, Zutaten, Vorrat, Einstellungen, Mitglieder),
- dein **Avatar** mit Konto, Allergien und Abmelden.

## 3. Haushalt einrichten

![Allgemeine Einstellungen](../images/getting-started/de/03-household.png)

Über das Zahnrad → *Allgemein* legen Owner und Admins die Grundlagen fest:

- **Name**, **Zeitzone** und **Standard-Portionen**,
- **Ernährungsregeln** für alle (vegetarisch, vegan, …): Gerichte, die dagegen verstoßen, werden nie vorgeschlagen,
- **Küchengeräte**, die ihr habt,
- den **Wochenrhythmus**: wann Vorschläge kommen, wann die Abstimmung öffnet und endet und wann der Plan steht. Jeder Schritt ist eine Zahl von Tagen vor dem Montag der geplanten Woche plus Uhrzeit: 1 bis 7 ist die Vorwoche (1 = Sonntag), 8 bis 14 die Vorvorwoche. Neben jedem Schritt zeigt die Seite den Wochentag, der sich daraus ergibt.

Weitere Bereiche im Menü links: *Rezepte* (eigene anlegen oder per Link importieren), *Zutaten*, *Vorrat*, *Ernährungsziel*, *Empfehlungen*, *Benachrichtigungen*, *KI* und *Integrationen*.

## 4. Leute einladen

![Mitglieder](../images/getting-started/de/04-members.png)

Unter Zahnrad → *Mitglieder* → *Jemanden einladen*:

1. **Rolle** wählen (*Mitglied* passt für die meisten; was jede Rolle darf, steht in [Rollen](roles.md)).
2. **Gültigkeit** des Links wählen.
3. Optional eine Notiz und eine E-Mail-Adresse angeben, dann verschickt GoMnom den Link direkt.
4. **Link erzeugen** und per Messenger oder E-Mail weitergeben. Der Link gilt genau einmal.

## 5. Abstimmen

![Abstimmung](../images/getting-started/de/05-vote.png)

Sobald die Abstimmung läuft, bewertet jede Person jedes vorgeschlagene Gericht:

- **Liebling**, **gern**, **egal**, **lieber nicht** oder **Veto**.
- Ein Veto schließt ein Gericht aus. Neben jedem Gericht steht, warum es vorgeschlagen wurde.
- Niemand sieht, wie andere abstimmen, nur wer schon fertig ist.
- Mit **Ich bin fertig** meldest du dich ab. Bis zur Frist kannst du noch ändern. Sind alle fertig, schließt die Abstimmung früher.

Wer nicht abstimmt, wird erinnert. Bei Gleichstand oder ganz ohne Stimmen entscheidet GoMnom nach festen Regeln; gibt es zu wenige passende Gerichte, bekommen Owner und Admins einen Hinweis.

## 6. Wochenplan

![Wochenplan](../images/getting-started/de/06-plan.png)

Nach der Abstimmung steht der Plan:

- **Kochen** markiert die Tage, an denen gekocht wird. **Reste von …** nutzt das Gericht vom Vortag.
- Mit **Ich bin nicht da** meldest du dich für einen Tag ab. Portionen und Einkaufsliste passen sich an.
- Ein Klick auf das Gericht öffnet das Rezept, mit Portionsrechner und **Kochmodus** Schritt für Schritt.
- Hinweise oben (z. B. „nur für einen Tag Reste“) kommen aus den Lebensmittelregeln.

## 7. Einkaufen

![Einkaufsliste](../images/getting-started/de/07-shopping.png)

- Die Liste fasst alle Zutaten der Woche zusammen, nach Abteilungen sortiert, in Packungsgrößen.
- **Vorrat prüfen**: Geh die Zutaten durch und trag ein, was schon da ist. Die Liste rechnet sofort neu.
- Eigene Artikel fügst du oben hinzu (z. B. Spülmittel).
- Abhaken wird live geteilt: Wenn zwei Leute gleichzeitig einkaufen, sehen beide denselben Stand.

## 8. Allergien und Unverträglichkeiten

![Allergien und Unverträglichkeiten](../images/getting-started/de/08-allergies.png)

Im Menü hinter deinem Avatar → *Allergien und Unverträglichkeiten*:

- **Allergene**: die 14 kennzeichnungspflichtigen Allergene der EU.
- **Weitere Unverträglichkeiten**: einzelne Zutaten, z. B. Kirsche, Pfirsich, Aprikose und Pflaume bei einer Steinobst-Allergie.
- Beides sind harte Regeln: Gerichte damit werden nie vorgeschlagen, in keinem deiner Haushalte.
- Das ist privat. Nur du siehst und änderst es; andere sehen nie, wegen wem ein Gericht wegfällt.

Vorlieben (was du gern oder ungern isst) wirken dagegen nur weich auf die Vorschläge.

## 9. Bewerten

Nach dem Kochen fragt GoMnom abends nach einer Bewertung. Unter **Bewertungen** findest du alle offenen. Deine Sterne bleiben privat; der Haushalt sieht nur den Durchschnitt, und erst wenn drei Personen ein Gericht bewertet haben, damit sich niemandes Bewertung zurückrechnen lässt. Gut bewertete Gerichte kommen öfter wieder, schlecht bewertete seltener.

## Wie geht es weiter?

- Rollen und Rechte: [Rollen](roles.md)
- Was gespeichert wird, Export und Löschen: [Datenschutz](privacy.md)
- ChatGPT, Claude oder Claude Code anbinden, um Rezepte per Chat vorzuschlagen: [KI-Apps anbinden](ai-apps.md)
- Alles im Detail: [Dokumentation](README.md)
