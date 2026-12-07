# Barrierefreiheit

GoMnom zielt für seine Kern-Screens auf WCAG 2.1 AA.

## Automatische Prüfungen

- `web/e2e/a11y.spec.ts` prüft mit axe (WCAG 2.0/2.1 A und AA) Anmeldung, Übersicht, Abstimmung, Plan, Einkaufsliste, Rezepte und ein Rezept, Zutaten, Vorrat, Bewertungen, Haushalt, Mitglieder, KI und Konto. Schwere und kritische Befunde lassen die CI scheitern.
- Tastatur: Ein Skip-Link führt zum Inhalt, jedes Bedienelement zeigt einen Fokusrahmen, Menüs und Auswahlfelder funktionieren mit der Tastatur (`web/e2e/ui.spec.ts`).
- Formulare haben Beschriftungen; Fehler werden angesagt (`role="alert"`), Bestätigungen als Status (`role="status"`); Umschaltknöpfe nutzen `aria-pressed`.

## Manuelle Prüfung mit Screenreader

Automatische Regeln finden etwa ein Drittel der echten Probleme. Vor einem Release diese Schritte mit einem Screenreader durchgehen (Orca unter Linux, NVDA unter Windows, VoiceOver unter macOS und iOS, TalkBack unter Android):

1. **Anmelden** mit Passwort und mit Passkey; Fehlermeldungen werden vorgelesen.
2. **Navigation:** Die Hauptnavigation wird als Landmarke angesagt; die aktuelle Seite ist erkennbar; der Skip-Link funktioniert.
3. **Abstimmung:** Jedes Gericht wird mit Namen und aktueller Stimme angesagt; eine Änderung wird bestätigt; „fertig“ und die Beteiligung werden vorgelesen; die Stichwahl nennt, wie viele Gerichte zu wählen sind.
4. **Plan:** Tage, Gerichte, Restetage und Warnungen sind ohne das visuelle Layout verständlich; der Kochmodus geht Schritt für Schritt.
5. **Einkaufsliste:** Abhaken sagt den neuen Zustand an; Offline- und Live-Zustand werden vorgelesen; Konflikte sind verständlich.
6. **Bewertungen:** Sterne, Aufwand und „wieder kochen“ werden als gedrückt oder nicht angesagt; Speichern wird bestätigt.
7. **Dialoge** (Löschen, erneute Anmeldung) übernehmen den Fokus, haben einen Namen und geben den Fokus beim Schließen zurück.
8. **Zoom auf 200 %** und Smartphone quer: nichts wird abgeschnitten, kein waagerechtes Scrollen auf den Kern-Screens.

Befunde als Issue mit Screenreader, Browser und Schritt festhalten.
