# Accessibility

GoMnom aims at WCAG 2.1 AA for its core screens.

## Automated checks

- `web/e2e/a11y.spec.ts` runs axe (WCAG 2.0/2.1 A and AA rules) on sign-in, overview, vote, plan, shopping list, recipes and a recipe, ingredients, pantry, ratings, household, members, AI and account. Serious and critical findings fail CI.
- Keyboard: a skip link leads to the main content, every control shows a focus ring, menus and selects work with the keyboard (`web/e2e/ui.spec.ts`).
- Forms have labels; errors are announced (`role="alert"`), confirmations as status (`role="status"`); buttons that toggle state use `aria-pressed`.

## Manual screen-reader check

Automated rules find roughly a third of real problems. Before a release, go through these steps with a screen reader (Orca on Linux, NVDA on Windows, VoiceOver on macOS and iOS, TalkBack on Android):

1. **Sign in** with password and with a passkey; error messages are read out.
2. **Navigation:** the main navigation is announced as a landmark; the current page is recognizable; the skip link works.
3. **Vote:** each dish is announced with its name and current vote; changing a vote is confirmed; "done" and the participation summary are read out; the runoff names how many dishes to choose.
4. **Plan:** days, dishes, leftover days and warnings are understandable without the visual layout; cooking mode moves step by step.
5. **Shopping list:** checking an item announces the new state; offline and live states are read out; conflicts are understandable.
6. **Ratings:** stars, effort and "cook again" are announced as pressed or not; saving is confirmed.
7. **Dialogs** (delete, re-authentication) take focus, are named and return focus when closed.
8. **Zoom to 200 %** and a phone in landscape: nothing is cut off, no horizontal scrolling on core screens.

Record findings as issues with the screen reader, browser and the step.
