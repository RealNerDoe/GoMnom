# ADR 0006: Voting and selection rules

- **Status:** Accepted
- **Date:** 2026-12-02

## Context

A household votes each week on proposed dishes. The initial use case has two members; with two voters, totals range from −2 to +4, so ties at the selection boundary are the normal case. A runoff with the same scale mostly reproduces the tie. Every rule below is a configurable household default.

## Decision

**Cooking slots.** The week is described by a household template of cooking events: day, class (`single` or `batch`) and the number of meals it covers. The template is fully configurable. Default: seven dinners as 3 single + 2 batch events (batch Monday→Tuesday and Thursday→Friday; single Wednesday, Saturday, Sunday). Proposals carry a class; each class is selected separately. Two proposals per slot are offered.

**Ballot.** `love = 2`, `like = 1`, `neutral = 0`, `dislike = −1`, `veto` excludes the dish. At most 3 vetoes per person and cycle; a veto applies to that cycle only (permanent exclusions are preferences). Dietary rules and allergies filter proposals before the vote and cannot be overridden. A missing vote counts as 0 points but is shown separately from `neutral` in participation.

**Selection** (`Select(candidates, votes, k, rules, rng)`, a pure function):

1. Remove vetoed candidates.
2. Rank by total score.
3. Break ties by: highest minimum individual score → fewer dislikes → more loves. Never by ID.
4. Remaining tie at the boundary: **lottery** (uniform, without replacement) by default; **runoff** ("choose m of n") by default from 3 participants. Both are configurable.
5. Dishes with a negative total or any dislike are only chosen as marked gap fillers.
6. The result has exactly k winners or is explicitly `incomplete`. Candidates, tie-break stage, lottery outcome and rule version are persisted; a retry never draws again.

If no votes were cast at all, eligible candidates are drawn by lottery and the result is marked as a fallback.

**Schedule** (household time zone, default Europe/Berlin): generation until Saturday 20:00, voting Sunday 09:00 to Tuesday 18:00, finalization Wednesday 15:00 for the following Monday–Sunday. When all participants mark their ballot as done, the plan is published early. Admins can skip a week in advance. A published plan can be changed by owners and admins; each change creates a new plan version.

## Consequences

- Runoffs are implemented but rarely used by two-person households.
- All randomness goes through an injectable random source and is reproducible in tests.
