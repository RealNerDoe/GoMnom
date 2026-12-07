// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/cycle"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/selection"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// ErrCycleState is returned for an action the cycle's status does not allow.
var ErrCycleState = errors.New("not possible in the cycle's current state")

// AttentionTooManyVetoes: vetoes left fewer candidates than slots and the
// archive has no replacements.
const AttentionTooManyVetoes = "too-many-vetoes"

// How far ahead weeks can be skipped.
const maxSkipAheadWeeks = 26

// replenish keeps every class votable: when vetoes leave fewer eligible
// proposals than slots, replacements come from the archive right away;
// without replacements the cycle needs attention before the deadline.
func (s *Service) replenish(ctx context.Context, tx *sql.Tx, c storage.Cycle, settings CycleSettings, now time.Time) error {
	short, err := s.shortClasses(ctx, tx, c, settings)
	if err != nil || len(short) == 0 {
		return err
	}
	proposals, err := storage.ListProposals(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	want := map[string]int{}
	for class, missing := range short {
		want[class] = missing + 1 // one more than needed, so there is still a choice
	}
	if err := s.fillFromArchive(ctx, tx, c, proposals, want, "replacement", now); err != nil {
		return err
	}
	if short, err = s.shortClasses(ctx, tx, c, settings); err != nil {
		return err
	}
	if len(short) == 0 {
		return s.announce(ctx, tx, c, "cycle.proposals_replaced", nil, now)
	}
	reason := AttentionTooManyVetoes
	if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: c.Status, To: storage.CycleNeedsAttention, Attention: &reason}, now); err != nil {
		return err
	}
	return s.announce(ctx, tx, c, "cycle.needs_attention", map[string]any{"reason": reason}, now)
}

// shortClasses returns, per class, how many eligible (active, not vetoed)
// proposals are missing to fill its slots.
func (s *Service) shortClasses(ctx context.Context, q storage.Querier, c storage.Cycle, settings CycleSettings) (map[string]int, error) {
	proposals, err := storage.ListProposals(ctx, q, c.ID)
	if err != nil {
		return nil, err
	}
	votes, err := storage.ListVotes(ctx, q, c.ID)
	if err != nil {
		return nil, err
	}
	vetoed := map[string]bool{}
	for _, v := range votes {
		if v.Vote == string(selection.Veto) {
			vetoed[v.ProposalID] = true
		}
	}
	out := map[string]int{}
	for _, class := range Classes {
		n := 0
		for _, p := range proposals {
			if p.Class == class && p.RemovedAt == nil && !vetoed[p.ID] {
				n++
			}
		}
		if missing := settings.SlotsOf(class) - n; missing > 0 {
			out[class] = missing
		}
	}
	return out, nil
}

// adminCycle runs fn for an owner or admin on the cycle of week.
func (s *Service) adminCycle(ctx context.Context, userID, householdID, week string, fn func(tx *sql.Tx, c storage.Cycle, settings CycleSettings, now time.Time) error) (CycleView, error) {
	var view CycleView
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermUpdateProfile); err != nil {
			return err
		}
		c, err := storage.GetCycle(ctx, tx, householdID, week)
		if err != nil {
			return err
		}
		settings, err := decodeSettings(c.Settings)
		if err != nil {
			return err
		}
		if err := fn(tx, c, settings, now); err != nil {
			return err
		}
		if c, err = storage.GetCycleByID(ctx, tx, c.ID); err != nil {
			return err
		}
		view, err = s.cycleView(ctx, tx, c, userID)
		return err
	})
	if errors.Is(err, storage.ErrConflict) {
		err = ErrCycleState
	}
	return view, err
}

func (s *Service) auditCycle(ctx context.Context, tx *sql.Tx, c storage.Cycle, userID, action string, details map[string]any, now time.Time) error {
	if details == nil {
		details = map[string]any{}
	}
	details["week"] = c.Week
	if err := storage.InsertOutbox(ctx, tx, c.HouseholdID, action, details, now); err != nil {
		return err
	}
	return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: c.HouseholdID, ActorUserID: userID, Action: action,
		TargetType: "cycle", TargetID: c.ID, Details: details, CreatedAt: now})
}

// SkipWeek marks a week as skipped (holidays), also in advance (E10).
func (s *Service) SkipWeek(ctx context.Context, userID, householdID, week string) (CycleView, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermUpdateProfile); err != nil {
		return CycleView{}, err
	}
	w, err := cycle.ParseWeek(week)
	if err != nil {
		return CycleView{}, invalid("week", "must be an ISO week such as 2026-W53")
	}
	now := s.now()
	h, loc, err := s.loadHousehold(ctx, s.db.R, householdID)
	if err != nil {
		return CycleView{}, err
	}
	first := cycle.PlanningWeek(now, h.Profile.Schedule, loc)
	if w.String() < first.String() || w.String() > first.Add(maxSkipAheadWeeks).String() {
		return CycleView{}, invalid("week", fmt.Sprintf("must be between %s and %s", first, first.Add(maxSkipAheadWeeks)))
	}
	if _, err := storage.GetCycle(ctx, s.db.R, householdID, week); errors.Is(err, storage.ErrNotFound) {
		tl := cycle.TimelineFor(h.Profile.Schedule, w, loc)
		settings, _ := json.Marshal(settingsFor(h.Profile))
		err := storage.InsertCycle(ctx, s.db.W, storage.Cycle{ID: storage.NewID(), HouseholdID: householdID, Week: week,
			Status: storage.CycleScheduled, GenerationAt: tl.Generation, VotingOpensAt: tl.VotingOpens, VotingClosesAt: tl.VotingCloses,
			FinalizationAt: tl.Finalization, Settings: settings, CreatedAt: now, UpdatedAt: now})
		if err != nil && !errors.Is(err, storage.ErrConflict) {
			return CycleView{}, err
		}
	}
	return s.adminCycle(ctx, userID, householdID, week, func(tx *sql.Tx, c storage.Cycle, _ CycleSettings, now time.Time) error {
		switch c.Status {
		case storage.CycleScheduled, storage.CycleGenerating, storage.CycleVoting, storage.CycleRunoff, storage.CycleNeedsAttention:
		default:
			return ErrCycleState
		}
		if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: c.Status, To: storage.CycleSkipped}, now); err != nil {
			return err
		}
		return s.auditCycle(ctx, tx, c, userID, "cycle.skipped", map[string]any{"from": c.Status}, now)
	})
}

// CancelVote stops a running vote; the week gets no plan from it.
func (s *Service) CancelVote(ctx context.Context, userID, householdID, week string) (CycleView, error) {
	return s.adminCycle(ctx, userID, householdID, week, func(tx *sql.Tx, c storage.Cycle, _ CycleSettings, now time.Time) error {
		if c.Status != storage.CycleVoting && c.Status != storage.CycleRunoff {
			return ErrCycleState
		}
		if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: c.Status, To: storage.CycleCanceled}, now); err != nil {
			return err
		}
		return s.auditCycle(ctx, tx, c, userID, "cycle.canceled", map[string]any{"from": c.Status}, now)
	})
}

// RetryCycle tries to fill the proposals again after the archive was too
// small (needs attention → generating).
func (s *Service) RetryCycle(ctx context.Context, userID, householdID, week string) (CycleView, error) {
	v, err := s.adminCycle(ctx, userID, householdID, week, func(tx *sql.Tx, c storage.Cycle, _ CycleSettings, now time.Time) error {
		if c.Status != storage.CycleNeedsAttention || c.Attention != AttentionTooFewRecipes {
			return ErrCycleState
		}
		empty := ""
		if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: c.Status, To: storage.CycleGenerating, Attention: &empty}, now); err != nil {
			return err
		}
		return s.auditCycle(ctx, tx, c, userID, "cycle.retry", nil, now)
	})
	if err == nil {
		s.Wake()
	}
	return v, err
}

// AddProposal adds a recipe to a running vote (or to one that needs
// attention); the hard rules still apply. When every class has enough
// candidates again before the deadline, the vote resumes.
func (s *Service) AddProposal(ctx context.Context, userID, householdID, week, class, recipeID string) (CycleView, error) {
	return s.adminCycle(ctx, userID, householdID, week, func(tx *sql.Tx, c storage.Cycle, settings CycleSettings, now time.Time) error {
		if !slices.Contains(Classes, class) {
			return invalid("/class", "must be single or batch")
		}
		if (c.Status != storage.CycleVoting && c.Status != storage.CycleNeedsAttention) || !now.Before(c.VotingClosesAt) {
			return ErrCycleState
		}
		r, err := storage.GetRecipe(ctx, tx, householdID, recipeID, "")
		if err != nil {
			return invalid("/recipeId", "unknown recipe")
		}
		v, err := storage.GetRecipeVersion(ctx, tx, r.ID, r.CurrentVersion)
		if err != nil {
			return err
		}
		var content recipe.Content
		if err := json.Unmarshal(v.Content, &content); err != nil {
			return err
		}
		if class == "batch" && !content.BatchSuitable {
			return invalid("/recipeId", "this recipe is not suitable for batch cooking")
		}
		if err := s.checkHardRules(ctx, tx, householdID, content); err != nil {
			return err
		}
		proposals, err := storage.ListProposals(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		pos := 0
		for _, p := range proposals {
			if p.Class == class {
				pos = max(pos, p.Position+1)
			}
		}
		if err := storage.InsertProposal(ctx, tx, storage.Proposal{ID: storage.NewID(), CycleID: c.ID, Class: class, RecipeID: r.ID,
			RecipeVersion: r.CurrentVersion, Source: "manual", Position: pos, CreatedAt: now}); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return invalid("/recipeId", "already proposed in this class")
			}
			return err
		}
		if err := s.auditCycle(ctx, tx, c, userID, "cycle.proposal_added", map[string]any{"recipe": r.ID, "class": class}, now); err != nil {
			return err
		}
		return s.resumeIfComplete(ctx, tx, c, settings, now)
	})
}

func (s *Service) checkHardRules(ctx context.Context, tx *sql.Tx, householdID string, content recipe.Content) error {
	h, _, err := s.loadHousehold(ctx, tx, householdID)
	if err != nil {
		return err
	}
	members, err := storage.ListMembers(ctx, tx, householdID)
	if err != nil {
		return err
	}
	allergens := map[string]bool{}
	for _, m := range members {
		for _, a := range m.Allergens {
			allergens[a] = true
		}
	}
	lookup, err := lookupFor(ctx, tx, householdID)
	if err != nil {
		return err
	}
	if !eligible(content, recipe.Derive(content, lookup), h.Profile, allergens) {
		return invalid("/recipeId", "breaks a household rule (diet, allergen or appliance)")
	}
	return nil
}

func (s *Service) resumeIfComplete(ctx context.Context, tx *sql.Tx, c storage.Cycle, settings CycleSettings, now time.Time) error {
	if c.Status != storage.CycleNeedsAttention || c.Attention == AttentionIncomplete {
		return nil
	}
	short, err := s.shortClasses(ctx, tx, c, settings)
	if err != nil || len(short) > 0 {
		return err
	}
	empty := ""
	if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: c.Status, To: storage.CycleVoting, Attention: &empty}, now); err != nil {
		return err
	}
	return s.announce(ctx, tx, c, "cycle.voting_resumed", nil, now)
}

// RemoveProposal takes a proposal out of a running vote; votes on it no
// longer count. Replacements follow if the class runs short.
func (s *Service) RemoveProposal(ctx context.Context, userID, householdID, week, proposalID, reason string) (CycleView, error) {
	reason = strings.TrimSpace(reason)
	return s.adminCycle(ctx, userID, householdID, week, func(tx *sql.Tx, c storage.Cycle, settings CycleSettings, now time.Time) error {
		if utf8.RuneCountInString(reason) > 200 {
			return invalid("/reason", "must be at most 200 characters")
		}
		if (c.Status != storage.CycleVoting && c.Status != storage.CycleNeedsAttention) || !now.Before(c.VotingClosesAt) {
			return ErrCycleState
		}
		if err := storage.RemoveProposal(ctx, tx, c.ID, proposalID, userID, reason, now); err != nil {
			return err
		}
		if err := s.auditCycle(ctx, tx, c, userID, "cycle.proposal_removed", map[string]any{"proposal": proposalID, "reason": reason}, now); err != nil {
			return err
		}
		if c.Status == storage.CycleVoting {
			return s.replenish(ctx, tx, c, settings, now)
		}
		return nil
	})
}

// OverrideWinners publishes winners chosen by an owner or admin for a
// cycle that needs attention. It is audited with the reason.
func (s *Service) OverrideWinners(ctx context.Context, userID, householdID, week string, winners map[string][]string, reason string) (CycleView, error) {
	reason = strings.TrimSpace(reason)
	return s.adminCycle(ctx, userID, householdID, week, func(tx *sql.Tx, c storage.Cycle, settings CycleSettings, now time.Time) error {
		if n := utf8.RuneCountInString(reason); n < 1 || n > 200 {
			return invalid("/reason", "explain the override in 1 to 200 characters")
		}
		if c.Status != storage.CycleNeedsAttention {
			return ErrCycleState
		}
		proposals, err := storage.ListProposals(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		classOf := map[string]string{}
		for _, p := range proposals {
			if p.RemovedAt == nil {
				classOf[p.ID] = p.Class
			}
		}
		for _, class := range Classes {
			ids := winners[class]
			k := settings.SlotsOf(class)
			sorted := slices.Clone(ids)
			slices.Sort(sorted)
			if len(ids) != k || len(slices.Compact(sorted)) != k {
				return invalid("/winners/"+class, fmt.Sprintf("choose exactly %d different proposals", k))
			}
			for _, id := range ids {
				if classOf[id] != class {
					return invalid("/winners/"+class, "not an active proposal of this class")
				}
			}
			d := StoredDecision{RulesVersion: rulesVersion, Round: 3, Decision: selection.Decision{Winners: ids, Stage: selection.StageOverride}}
			if _, err := s.saveDecision(ctx, tx, c.ID, class, 3, d, now); err != nil {
				return err
			}
		}
		if _, err := s.placePlan(ctx, tx, c, settings, winners, nil, PlanOverride, userID, now); err != nil {
			return planError(err)
		}
		empty := ""
		if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: c.Status, To: storage.CyclePublished, Attention: &empty}, now); err != nil {
			return err
		}
		return s.auditCycle(ctx, tx, c, userID, "cycle.override", map[string]any{"reason": reason, "winners": winners, "attention": c.Attention}, now)
	})
}
