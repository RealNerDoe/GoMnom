# Rollen und Rechte

Jedes Mitglied eines Haushalts hat eine von drei Rollen: Owner, Admin oder Mitglied. Die Rollen legen fest, wer die Einstellungen des Haushalts ändern, die Woche steuern und Personen verwalten darf; der Alltag steht allen offen. Definiert in [internal/household/household.go](../../internal/household/household.go), durchgesetzt in `internal/service`.

## Überblick

|                                                                                                                                                                     | Owner                         | Admin                           | Mitglied       |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------- | :---------------------------: | :-----------------------------: | :------------: |
| **Alltag:** abstimmen, Wochenplan und Einkaufsliste nutzen, abhaken, als gekocht markieren, bewerten                                                                | ✓                             | ✓                               | ✓              |
| **Eigene Daten:** Abwesenheiten, Allergien, Vorlieben, Benachrichtigungen, Kalender-Feed                                                                            | ✓                             | ✓                               | ✓              |
| **Küche:** Rezepte anlegen und bearbeiten, URL-Import, eigene Zutaten, Preise, Nährwerte, Vorrat                                                                    | ✓                             | ✓                               | ✓              |
| **Rezepte löschen** (ADR 0011)                                                                                                                                      | ✓                             | ✓                               | –              |
| **Haushaltseinstellungen:** Allgemein, Ernährungsziel, Empfehlungen, Benachrichtigungen, KI                                                                         | ✓                             | ✓                               | nur lesen      |
| **Woche steuern:** Vorschläge hinzufügen oder entfernen, Abstimmung abbrechen, Gewinner überschreiben, Woche überspringen, Zyklus neu starten, Wochenplan umstellen | ✓                             | ✓                               | –              |
| **KI-Vorschläge:** neue Reihenfolge im Wochenplan übernehmen oder verwerfen                                                                                         | ✓                             | ✓                               | –              |
| **KI-Vorschläge:** Zutaten-Zuordnungen eines Rezepts übernehmen oder verwerfen                                                                                      | ✓                             | ✓                               | ✓              |
| **Rezeptexport** (`GET /recipes/export`, alle Rezepte als JSON)                                                                                                     | ✓                             | ✓                               | ✓              |
| **Startrezepte** und **Export der Haushaltsdaten**                                                                                                                  | ✓                             | ✓                               | –              |
| **Rezepte teilen** mit anderen Haushalten (ADR 0015)                                                                                                                | ✓                             | ✓                               | –              |
| **Integrationen:** Service-Accounts und Tokens                                                                                                                      | ✓                             | ✓                               | –              |
| **KI-Apps verbinden** (ADR 0013): Rezepte                                                                                                                           | ✓                             | ✓                               | ✓              |
| **KI-Apps verbinden:** KI-Aufträge                                                                                                                                  | ✓                             | ✓                               | –              |
| **Aktivitätsprotokoll**                                                                                                                                             | ✓                             | ✓                               | –              |
| **Einladen**                                                                                                                                                        | alle Rollen                   | nur als Mitglied                | –              |
| **Rollen ändern, Mitglieder entfernen**                                                                                                                             | alle                          | nur Mitglieder, nur zu Mitglied | –              |
| **E-Mail-Adressen der anderen sehen**                                                                                                                               | ✓                             | ✓                               | nur die eigene |
| **Besitz übertragen, Haushalt löschen**                                                                                                                             | ✓                             | –                               | –              |
| **Haushalt verlassen**                                                                                                                                              | wenn ein anderer Owner bleibt | ✓                               | ✓              |

Intern entsprechen die Rollen diesen Rechten:

| Recht                                                                                            | Owner | Admin | Mitglied |
| ------------------------------------------------------------------------------------------------ | :---: | :---: | :------: |
| `household:read`                                                                                 | ✓     | ✓     | ✓        |
| `household:update` (Einstellungen, Woche steuern, Vorschläge zur Plan-Reihenfolge, Startrezepte) | ✓     | ✓     | –        |
| `recipes:delete`                                                                                 | ✓     | ✓     | –        |
| `household:export`                                                                               | ✓     | ✓     | –        |
| `members:manage`                                                                                 | ✓     | ✓     | –        |
| `audit:read`                                                                                     | ✓     | ✓     | –        |
| `tokens:manage`                                                                                  | ✓     | ✓     | –        |
| `household:transfer`                                                                             | ✓     | –     | –        |
| `household:delete`                                                                               | ✓     | –     | –        |

## Wichtige Regeln

- **Allergien und ausgeschlossene Zutaten** sind Gesundheitsdaten. Sie gehören zum Konto und gelten in jedem Haushalt des Mitglieds ([ADR 0012](adr/0012-personal-ingredient-exclusions.md)). Nur das Mitglied selbst ändert sie, nie ein Owner oder Admin. Andere sehen nie, wessen Regel ein Rezept ausschließt.
- **Admins können niemanden über „Mitglied“ hinaus befördern** und andere Admins oder Owner weder ändern noch entfernen; das kann nur ein Owner.
- **Der letzte Owner** kann weder austreten noch herabgestuft werden; vorher muss er den Besitz übertragen. Zwei Owner pro Haushalt vermeiden diesen Engpass.
- **Die Küche gehört allen, das Löschen nicht:** Jedes Mitglied legt Rezepte an und bearbeitet sie (jede Bearbeitung ist eine neue Version), löschen dürfen sie aber nur Owner und Admins, auch Rezepte, die ein Mitglied angelegt hat ([ADR 0011](adr/0011-recipe-deletion-and-export-permission.md)). Löschen blendet ein Rezept aus; seine Versionen bleiben für frühere Pläne erhalten.
- **Der Haushaltsexport** hat ein eigenes Recht, `household:export` (Owner und Admins), unabhängig vom Ändern der Einstellungen.
- **Service-Accounts** (Tokens für Agenten und Integrationen) haben keine Rolle, sondern Rechte wie `recipes:write` oder `calendar:read`. Sie können nie abstimmen, Mitglieder verwalten oder Konten ändern. Siehe [Integrationen und API-Tokens](README.md#integrationen-und-api-tokens).
- **Verbundene KI-Apps** (ChatGPT, Claude, …) handeln im Namen der Person, die sie verbunden hat, in einem Haushalt, mit den dabei bestätigten Rechten und nie über die Rolle dieser Person hinaus; Auftragsrechte brauchen Owner oder Admin. Jede Person trennt ihre eigenen Apps unter *Konto*, Owner und Admins jede App des Haushalts unter *Integrationen* ([ADR 0013](adr/0013-remote-mcp-endpoint.md)).
- **Betreiber** mit Zugriff auf den Container arbeiten mit der CLI (`gomnom user …`, `gomnom household …`) außerhalb aller Rollen. Siehe [CLI](README.md#cli).

## Typische Aufteilungen

- **Familie:** beide Erwachsenen Owner, Kinder Mitglied.
- **WG oder größere Gruppe:** eine Person Owner, wer mitplant Admin, alle anderen Mitglied.
- **Beim Einrichten helfen:** Haushalt anlegen, die verantwortliche Person als Owner einladen und danach austreten; so behält man keinen Zugriff auf ihre Daten. Im Notfall hilft die Betreiber-CLI ohne Mitgliedschaft (`gomnom user set-password`, `gomnom user reset-2fa`, `gomnom user disable`, `gomnom household delete`).
- **Zweiter Faktor:** Der Betreiber kann eine Authenticator-App für Owner und Admins oder für alle verlangen (`GOMNOM_REQUIRE_2FA`, [ADR 0016](adr/0016-two-factor-authentication.md)). Haushalte können das nicht selbst festlegen, weil ein Konto zu mehreren gehören kann.

[Index](README.md) · [English](../en/roles.md)
