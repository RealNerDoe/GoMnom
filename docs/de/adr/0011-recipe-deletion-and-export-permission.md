# ADR 0011: Rezepte löschen und Haushalt exportieren

- **Status:** Angenommen
- **Datum:** 2026-12-07

## Kontext

Zwei Rechte sind eher zufällig entstanden als bewusst entschieden (siehe [Rollen](../roles.md)):

- **Rezepte löschen** verlangt nur die Mitgliedschaft (`household:read`). Jedes Mitglied, auch Kinder, kann jedes Rezept des Haushalts löschen. Löschen blendet das Rezept aus und behält seine Versionen für frühere Pläne, aber es verschwindet aus dem Bestand, aus den Vorschlägen und aus den Favoriten aller.
- **Der Export der Haushaltsdaten** hängt an `household:update`, dem Recht, Einstellungen zu ändern. Wer Einstellungen ändern darf, darf exportieren, und beides lässt sich nicht trennen, obwohl es beim Export um das Herausgeben von Daten geht, nicht um Konfiguration.

## Entscheidung

- **Mitglieder dürfen keine Rezepte mehr löschen.** Löschen verlangt das neue Recht `recipes:delete`, das Owner und Admins haben. Das gilt auch für Rezepte, die ein Mitglied selbst angelegt hat. Anlegen und Bearbeiten bleibt für Mitglieder möglich; jede Bearbeitung ist eine neue Version, es geht also nichts verloren.
- **Der Export des Haushalts bekommt ein eigenes Recht `household:export`**, das Owner und Admins haben. Er hängt nicht mehr an `household:update`.
- Service-Accounts bleiben unverändert: Ihr Scope `recipes:write` umfasst weiter das Löschen, denn Tokens legen nur Owner und Admins an.
- Die PWA zeigt den Löschen-Knopf und den Haushaltsexport nur Rollen mit dem Recht; die API antwortet sonst mit `403`.

## Konsequenzen

- Versehentliches oder leichtfertiges Löschen durch Mitglieder ist nicht mehr möglich; wer ein Rezept loswerden will, fragt einen Owner oder Admin.
- Der Export lässt sich später weiter einschränken (etwa nur für Owner), ohne zu berühren, wer Einstellungen ändern darf.
- Bestehende Daten und Migrationen sind nicht betroffen; Rollen werden nicht pro Recht gespeichert, nur die Zuordnung in `internal/household` ändert sich.
- [roles.md](../roles.md) und die englische Fassung werden mit der Umsetzung angepasst.
