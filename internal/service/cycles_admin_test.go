// SPDX-License-Identifier: MPL-2.0

package service

import (
	"errors"
	"slices"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func (e *cycleEnv) proposals(class string) []ProposalView {
	e.t.Helper()
	var out []ProposalView
	for _, p := range e.view(e.members[0], week).Proposals {
		if p.Class == class && p.RemovedAt == nil {
			out = append(out, p)
		}
	}
	return out
}

func (e *cycleEnv) veto(user string, ps []ProposalView) error {
	votes := map[string]string{}
	for _, p := range ps {
		votes[p.ID] = "veto"
	}
	_, err := e.svc.SetVotes(e.ctx, user, e.hh, week, votes)
	return err
}

// shrinkArchive deletes every recipe that is not proposed yet.
func (e *cycleEnv) shrinkArchive() {
	e.t.Helper()
	if _, err := e.db.W.ExecContext(e.ctx, `UPDATE recipes SET deleted_at = 1 WHERE household_id = ? AND id NOT IN (SELECT recipe_id FROM cycle_proposals)`, e.hh); err != nil {
		e.t.Fatal(err)
	}
}

func TestVetoesBringReplacements(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 6, 9, 0))
	singles := e.proposals("single")
	if err := e.veto(e.members[0], singles[:3]); err != nil {
		t.Fatal(err)
	}
	if err := e.veto(e.members[1], singles[3:6]); err != nil {
		t.Fatal(err)
	}
	// All six singles are vetoed; four replacements keep the vote going.
	c := e.cycle(week)
	if c.Status != storage.CycleVoting {
		t.Fatalf("status %s (%s)", c.Status, c.Attention)
	}
	now := e.proposals("single")
	replacements := 0
	for _, p := range now {
		if p.Source == "replacement" {
			replacements++
		}
	}
	if replacements != 4 || e.outbox("cycle.proposals_replaced") != 1 {
		t.Fatalf("replacements: %d", replacements)
	}
}

func TestVetoesWithoutReplacementsNeedAttentionAndOverride(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 6, 9, 0))
	e.shrinkArchive()
	singles := e.proposals("single")
	_ = e.veto(e.members[0], singles[:3])
	_ = e.veto(e.members[1], singles[3:5])
	// Before the deadline the cycle already asks for attention.
	c := e.cycle(week)
	if c.Status != storage.CycleNeedsAttention || c.Attention != AttentionTooManyVetoes {
		t.Fatalf("status %s %s", c.Status, c.Attention)
	}
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, map[string]string{}); !errors.Is(err, ErrVotingClosed) {
		t.Fatalf("votes while needing attention: %v", err)
	}
	// Members cannot override; owners can, with a reason.
	batch := e.proposals("batch")
	winners := map[string][]string{"single": {singles[0].ID, singles[1].ID, singles[5].ID}, "batch": {batch[0].ID, batch[1].ID}}
	if _, err := e.svc.OverrideWinners(e.ctx, e.members[1], e.hh, week, winners, "x"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member override: %v", err)
	}
	var verr *ValidationError
	if _, err := e.svc.OverrideWinners(e.ctx, e.members[0], e.hh, week, winners, ""); !errors.As(err, &verr) {
		t.Fatalf("override without reason: %v", err)
	}
	bad := map[string][]string{"single": {singles[0].ID, singles[0].ID, singles[1].ID}, "batch": winners["batch"]}
	if _, err := e.svc.OverrideWinners(e.ctx, e.members[0], e.hh, week, bad, "Urlaubsreste"); !errors.As(err, &verr) {
		t.Fatalf("duplicate winners: %v", err)
	}
	v, err := e.svc.OverrideWinners(e.ctx, e.members[0], e.hh, week, winners, "Vorräte aufbrauchen")
	if err != nil {
		t.Fatal(err)
	}
	if v.Cycle.Status != storage.CyclePublished || v.Decisions["single"].Stage != "override" || !slices.Equal(v.Decisions["single"].Winners, winners["single"]) {
		t.Fatalf("override: %+v", v.Decisions)
	}
	events, _ := storage.ListAudit(e.ctx, e.db.R, e.hh, "", 10)
	if !slices.ContainsFunc(events, func(a storage.AuditEvent) bool { return a.Action == "cycle.override" && a.ActorUserID == e.members[0] }) {
		t.Fatal("override not audited")
	}
}

func TestAddProposalResumesVote(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 6, 9, 0))
	e.shrinkArchive()
	singles := e.proposals("single")
	_ = e.veto(e.members[0], singles[:3])
	_ = e.veto(e.members[1], singles[3:5])
	if e.cycle(week).Status != storage.CycleNeedsAttention {
		t.Fatal("expected attention")
	}
	// Bring recipes back one at a time and propose them; recipe IDs are
	// random, so skip the ones that break a household rule.
	rows, err := e.db.R.QueryContext(e.ctx, `SELECT id FROM recipes WHERE household_id = ? AND deleted_at IS NOT NULL ORDER BY id`, e.hh)
	if err != nil {
		t.Fatal(err)
	}
	var deleted []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		deleted = append(deleted, id)
	}
	rows.Close()
	var ids []string
	var v CycleView
	for _, id := range deleted {
		if len(ids) == 2 {
			break
		}
		if _, err := e.db.W.ExecContext(e.ctx, `UPDATE recipes SET deleted_at = NULL WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		var verr *ValidationError
		v, err = e.svc.AddProposal(e.ctx, e.members[0], e.hh, week, "single", id)
		if errors.As(err, &verr) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		if len(ids) == 1 && v.Cycle.Status != storage.CycleNeedsAttention {
			t.Fatal("one is not enough")
		}
	}
	if len(ids) != 2 || v.Cycle.Status != storage.CycleVoting {
		t.Fatalf("resume: %d added, %s", len(ids), v.Cycle.Status)
	}
	var verr *ValidationError
	if _, err := e.svc.AddProposal(e.ctx, e.members[0], e.hh, week, "single", ids[1]); !errors.As(err, &verr) {
		t.Fatalf("duplicate proposal: %v", err)
	}
}

func TestRemoveProposalIgnoresItsVotes(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 6, 9, 0))
	singles := e.proposals("single")
	for _, u := range e.members {
		if _, err := e.svc.SetVotes(e.ctx, u, e.hh, week, map[string]string{singles[0].ID: "love"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.RemoveProposal(e.ctx, e.members[1], e.hh, week, singles[0].ID, "x"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member removes: %v", err)
	}
	if _, err := e.svc.RemoveProposal(e.ctx, e.members[0], e.hh, week, singles[0].ID, "Zutat nicht erhältlich"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, map[string]string{singles[0].ID: "like"}); err == nil {
		t.Fatal("vote on a removed proposal accepted")
	}
	e.tick(at(2026, 12, 8, 18, 0))
	v := e.view(e.members[0], week)
	if slices.Contains(v.Decisions["single"].Winners, singles[0].ID) {
		t.Fatal("removed proposal won")
	}
}

func TestSkipCancelRetry(t *testing.T) {
	e := newCycleEnv(t, 2, false)
	// The empty archive needs attention; seeding and retrying recovers.
	e.tick(at(2026, 12, 6, 9, 0))
	if c := e.cycle(week); c.Status != storage.CycleNeedsAttention || c.Attention != AttentionTooFewRecipes {
		t.Fatalf("W51: %+v", c)
	}
	if _, err := e.svc.SeedRecipesAsOperator(e.ctx, e.hh); err != nil {
		t.Fatal(err)
	}
	e.clock.Set(at(2026, 12, 7, 9, 0))
	if _, err := e.svc.RetryCycle(e.ctx, e.members[1], e.hh, week); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member retries: %v", err)
	}
	if _, err := e.svc.RetryCycle(e.ctx, e.members[0], e.hh, week); err != nil {
		t.Fatal(err)
	}
	e.tick(at(2026, 12, 7, 9, 1))
	if c := e.cycle(week); c.Status != storage.CycleVoting {
		t.Fatalf("after retry: %s", c.Status)
	}
	if _, err := e.svc.RetryCycle(e.ctx, e.members[0], e.hh, week); !errors.Is(err, ErrCycleState) {
		t.Fatalf("retry while voting: %v", err)
	}
	if v, err := e.svc.CancelVote(e.ctx, e.members[0], e.hh, week); err != nil || v.Cycle.Status != storage.CycleCanceled {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := e.svc.CancelVote(e.ctx, e.members[0], e.hh, week); !errors.Is(err, ErrCycleState) {
		t.Fatalf("cancel twice: %v", err)
	}

	// Skip a week in advance; the scheduler leaves it alone.
	if _, err := e.svc.SkipWeek(e.ctx, e.members[1], e.hh, "2026-W52"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member skips: %v", err)
	}
	v, err := e.svc.SkipWeek(e.ctx, e.members[0], e.hh, "2026-W52")
	if err != nil || v.Cycle.Status != storage.CycleSkipped {
		t.Fatalf("skip ahead: %v %+v", err, v.Cycle)
	}
	var verr *ValidationError
	for _, w := range []string{"2026-W49", "2028-W01", "soon"} {
		if _, err := e.svc.SkipWeek(e.ctx, e.members[0], e.hh, w); !errors.As(err, &verr) {
			t.Errorf("skip %s: %v", w, err)
		}
	}
	e.tick(at(2026, 12, 13, 9, 0)) // the vote for W52 would open now
	if c := e.cycle("2026-W52"); c.Status != storage.CycleSkipped {
		t.Fatalf("skipped week changed: %s", c.Status)
	}
}
