# ADR 0015: Rezepte per Einladung teilen

- **Status:** Angenommen
- **Datum:** 2026-12-08

## Kontext

Rezepte gehören genau einem Haushalt, und nur seine Mitglieder sehen sie ([Datenschutz](../privacy.md)). Wer einem anderen Haushalt ein Rezept geben will, hat bisher nur Umwege: den Haushaltsexport, Abtippen oder einen Link auf die ursprüngliche Quelle. Gerade auf Instanzen mit Familie und Freunden ist „Schick mir mal das Rezept“ aber ein häufiger Wunsch.

Eine gemeinsame Rezeptsammlung aller Haushalte oder eine Leseansicht für Maintainer (ADR 0014) würde Inhalte ohne Zutun der Haushalte offenlegen. Teilen soll deshalb eine bewusste Handlung eines Haushalts für ein einzelnes Rezept sein, und der empfangende Haushalt soll eine eigenständige Kopie bekommen, keinen Zugriff auf den teilenden Haushalt.

## Entscheidung

### Ablauf

1. In Haushalt A erstellt eine berechtigte Person für ein Rezept eine **Rezepteinladung** und bekommt einen Link (`/share#gms_…`). Das Token steht wie bei Haushaltseinladungen im URL-Fragment und landet so nie in Server- oder Proxy-Logs; die PWA schickt es im Request-Body.
2. Eine angemeldete Person der Instanz öffnet den Link und sieht eine **Vorschau** des Rezepts.
3. Sie wählt einen ihrer Haushalte, in dem sie Rezepte anlegen darf, und speichert. Dort entsteht eine **unabhängige Kopie**. Oder sie **lehnt ab**.
4. In beiden Fällen **endet der Link sofort**, für alle: Er ist einmalig.

Es entsteht keine Mitgliedschaft und kein Lesezugriff auf Haushalt A. Die Einladung gibt genau dieses eine Rezept in genau dieser Version frei.

### Was geteilt wird

- **Die Version, die beim Erstellen der Einladung aktuell war.** Spätere Änderungen in A ändern die Einladung nicht; wer den neuen Stand teilen will, erstellt eine neue Einladung.
- Mitgegeben werden der Inhalt der Version (Zutaten, Schritte, Zeiten, Portionen), Tags und Geräte.
- Die **Quell-URL** bei importierten Rezepten ist optional: ein Haken beim Teilen, standardmäßig an.
- **Nicht** mitgegeben werden private Notizen, Bewertungen, Favoriten, Kochhistorie, ältere Versionen und wer das Rezept angelegt hat.

### Die Kopie

- Die Kopie ist ein **normales Rezept in Haushalt B** mit eigener ID und eigener Versionsgeschichte, die mit Version 1 beginnt. Ab da wirken Änderungen in A und B nicht auf die andere Seite.
- In der Datenbank verweist sie nur über **`copied_from_recipe`** und **`copied_from_version`** auf das Original. Es gibt **keinen Fremdschlüssel mit Cascade**: Löscht A das Original oder den ganzen Haushalt, bleibt die Kopie unverändert. Der Verweis ist für B nicht auflösbar und öffnet keinen Rückkanal nach A.
- Neue Herkunft **`shared`**. Die Rezeptseite zeigt „Geteilt von *Haushaltsname*“. Der Name wird beim Speichern als Text übernommen und ändert sich danach nicht mehr.
- **Zutaten:**
  - Globale Zutaten des Katalogs bleiben, wie sie sind.
  - Haushaltseigene Zutaten von A werden über den Namen einer passenden Zutat in B zugeordnet. Gibt es keine, wird die Zeile zu einer nicht zugeordneten Zeile, die B nachpflegt, wie nach einem Import. Es werden keine Zutaten von A in B angelegt.
- Für die Kopie gelten in B dieselben Regeln wie für jedes andere Rezept, insbesondere die harten Regeln zu Allergien und Ausschlüssen. Es gibt keine Sonderbehandlung.

### Rechte

- **Teilen** darf, wer das Rezept exportieren darf (ADR 0011, `household:export`). Eine Regel statt zwei.
- **Widerrufen** dürfen die Person, die die Einladung erstellt hat, sowie Owner und Admins des Haushalts.
- **Annehmen** darf jede angemeldete Person der Instanz für einen Haushalt, in dem sie Rezepte anlegen darf. Ohne Anmeldung zeigt der Link nur den Hinweis, sich anzumelden; es gibt vorerst keinen öffentlichen Lesezugriff.
- Annehmen ist auch für einen anderen eigenen Haushalt derselben Person möglich.
- **Ablehnen** darf jede angemeldete Person, die den Link hat.
- Ein Haushalt, der schon eine Kopie der geteilten Version hat, bekommt keine zweite (409, mit der Möglichkeit, die vorhandene Kopie zu öffnen), und der teilende Haushalt selbst kann nicht annehmen. Die Prüfung nutzt nur die eigenen `copied_from_*` des Ziel-Haushalts.
- Nach dem Annehmen wechselt die PWA in den Ziel-Haushalt und öffnet die Kopie; ihre Version 1 trägt die Notiz „Geteilt von *Haushaltsname*“.

### Einladungen

- **Einmalig**: Kopie speichern oder Ablehnen beendet den Link sofort (danach 410). Standardmäßig **14 Tage** gültig (1, 7, 14 oder 30), widerrufbar, solange er nicht genutzt ist. Ein abgewiesenes Ziel (der teilende Haushalt selbst oder ein Haushalt, der schon eine Kopie dieser Version hat) verbraucht den Link nicht.
- Wird das Rezept in A gelöscht, wird die Einladung ungültig. Schon angelegte Kopien bleiben.
- Das Token wird nur als Hash gespeichert (Präfix `gms_`), wie die übrigen Tokens.
- A sieht zu jeder Einladung nur ihren **Status** (offen, angenommen, abgelehnt, widerrufen, abgelaufen) und wann sie endete, nie welcher Haushalt oder welche Person angenommen oder abgelehnt hat. Sonst würde die Einladung etwas über B verraten.
- Rate-Limit pro Person auf Erstellen und Annehmen.

### Datenmodell und Schnittstellen

- Neue Tabelle `recipe_shares`: ID, Token-Hash, Haushalt, Rezept, Version, Quell-URL mitgeben (ja/nein), erstellt von, erstellt am, gültig bis, widerrufen am, angenommen am, abgelehnt am.
- `recipes` bekommt `copied_from_recipe`, `copied_from_version` und `shared_by`. Weil `origin` eine CHECK-Bedingung hat, baut die Migration die Tabelle neu auf. Bestehende Migrationen bleiben unverändert.
- Neue Endpunkte in der OpenAPI-Spezifikation (ADR 0003): Einladungen eines Rezepts auflisten, erstellen und widerrufen; Vorschau per Token; Annehmen per Token mit Ziel-Haushalt; Ablehnen per Token.
- Das Aktivitätsprotokoll von A vermerkt Erstellen und Widerrufen, das von B das Übernehmen.
- Der Haushaltsexport enthält die Einladungen von A, ohne Tokens.

## Konsequenzen

- Haushalte können sich gezielt Rezepte geben, ohne Daten darüber hinaus preiszugeben. Jede Kopie entwickelt sich eigenständig weiter.
- Ein Link reicht zum Weitergeben. Wer ihn hat und ein Konto auf der Instanz besitzt, sieht dieses eine Rezept. Das steht so beim Teilen in der Oberfläche und in [Datenschutz](../privacy.md).
- Es gibt keine Synchronisierung: Verbesserungen in A erreichen B nur über eine neue Einladung. Eine spätere Funktion „Original wurde geändert“ ist mit `copied_from_*` möglich, braucht aber eine eigene Entscheidung, weil sie einen Rückkanal nach A öffnen würde.
- Neue Angriffsfläche: Tokens zum Raten, die Vorschau als Leseweg und das Annehmen in fremde Haushalte. Sie brauchen Tests auf allen Ebenen und gehören zu jedem Sicherheitsreview.
- Die Statistik der Maintainer (ADR 0014) zählt geteilte Rezepte nur über die Herkunft `shared`.
- [Rollen](../roles.md) und [Datenschutz](../privacy.md) beschreiben das neue Recht und was beim Teilen sichtbar wird.
