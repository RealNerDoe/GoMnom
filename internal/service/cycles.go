// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/cycle"
	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/macros"
	"github.com/RealNerDoe/GoMnom/internal/planner"
	"github.com/RealNerDoe/GoMnom/internal/ranking"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/selection"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Cycle errors.
var (
	ErrVotingClosed = errors.New("voting is closed")
	ErrNotInRunoff  = errors.New("no runoff is running")
)

// Classes of cooking slots, in display order.
var Classes = []string{"single", "batch"}

// Attention reasons.
const (
	AttentionTooFewRecipes = "too-few-recipes" // the archive cannot fill the vote
	AttentionIncomplete    = "incomplete"      // vetoes left fewer candidates than slots
)

// Fallback reasons.
const (
	FallbackNoVotes      = "no-votes"       // nobody voted: drawn by lot (E6)
	FallbackVotingMissed = "voting-missed"  // the voting window passed while the server was down
	FallbackRunoffNoTime = "runoff-no-time" // no time left for a runoff: drawn by lot
)

// CycleSettings are fixed when a cycle is created, so later profile
// changes do not alter a running vote.
type CycleSettings struct {
	Slots            []household.Slot   `json:"slots"`
	ProposalsPerSlot int                `json:"proposalsPerSlot"` // E12: two per slot
	TieBreak         selection.TieBreak `json:"tieBreak"`
	RunoffMinVoters  int                `json:"runoffMinVoters"`
	VetoBudget       int                `json:"vetoBudget"` // E5: three per person and cycle
}

// SlotsOf counts the slots of a class.
func (c CycleSettings) SlotsOf(class string) int {
	n := 0
	for _, s := range c.Slots {
		if string(s.Class) == class {
			n++
		}
	}
	return n
}

func settingsFor(p household.Profile) CycleSettings {
	return CycleSettings{Slots: p.SlotTemplate, ProposalsPerSlot: 2, TieBreak: selection.DefaultRules.TieBreak,
		RunoffMinVoters: selection.DefaultRules.RunoffMinVoters, VetoBudget: 3}
}

func decodeSettings(raw json.RawMessage) (CycleSettings, error) {
	var s CycleSettings
	return s, json.Unmarshal(raw, &s)
}

// StoredDecision is what selection_decisions holds.
type StoredDecision struct {
	RulesVersion int    `json:"rulesVersion"`
	Round        int    `json:"round"`
	Voters       int    `json:"voters"`
	Fallback     string `json:"fallback,omitempty"`
	selection.Decision
}

const rulesVersion = 1

// ---- scheduler ---------------------------------------------------------

// Wake asks the scheduler to run now (after a ballot was submitted).
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// RunScheduler advances cycles until ctx ends. It wakes at the next
// deadline, at least hourly, and whenever Wake is called.
func (s *Service) RunScheduler(ctx context.Context) {
	for {
		next, err := s.Tick(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "scheduler tick", "error", err.Error())
		}
		wait := time.Until(next)
		wait = min(max(wait, time.Second), time.Hour)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-s.wake:
			timer.Stop()
		}
	}
}

// Tick creates the cycle of the week to plan for every household and moves
// every active cycle through all transitions that are due, in order. It
// returns when the next transition is due.
func (s *Service) Tick(ctx context.Context) (time.Time, error) {
	now := s.now()
	ids, err := storage.HouseholdIDs(ctx, s.db.R)
	if err != nil {
		return now.Add(time.Minute), err
	}
	var errs []error
	for _, id := range ids {
		if err := s.ensureCycle(ctx, id, now); err != nil {
			errs = append(errs, fmt.Errorf("household %s: %w", id, err))
		}
	}
	active, err := storage.ActiveCycles(ctx, s.db.R)
	if err != nil {
		return now.Add(time.Minute), err
	}
	next := now.Add(time.Hour)
	for _, c := range active {
		for range 8 { // a cycle can pass several states after downtime
			changed, err := s.advance(ctx, c.ID, now)
			if err != nil {
				errs = append(errs, fmt.Errorf("cycle %s: %w", c.ID, err))
				break
			}
			if !changed {
				break
			}
		}
		if cur, err := storage.GetCycleByID(ctx, s.db.R, c.ID); err == nil {
			if t := nextDue(cur, now); !t.IsZero() && t.Before(next) {
				next = t
			}
		}
	}
	if err := s.sweepAIJobs(ctx, now); err != nil {
		errs = append(errs, fmt.Errorf("ai jobs: %w", err))
	}
	if err := s.sweepOAuth(ctx, now); err != nil {
		errs = append(errs, fmt.Errorf("oauth: %w", err))
	}
	if t, err := storage.NextAIDeadline(ctx, s.db.R); err == nil && !t.IsZero() && t.Before(next) {
		next = t
	}
	return next, errors.Join(errs...)
}

func nextDue(c storage.Cycle, now time.Time) time.Time {
	var due time.Time
	switch c.Status {
	case storage.CycleScheduled:
		due = c.GenerationAt.AddDate(0, 0, -7)
	case storage.CycleGenerating:
		due = c.VotingOpensAt
	case storage.CycleVoting:
		due = c.VotingClosesAt
		if r := remindAt(c); !r.IsZero() && r.After(now) {
			due = r
		}
	case storage.CycleRunoff:
		if c.RunoffClosesAt != nil {
			due = *c.RunoffClosesAt
		}
	}
	if due.IsZero() || due.Before(now) {
		return now
	}
	return due
}

func (s *Service) loadHousehold(ctx context.Context, q storage.Querier, id string) (Household, *time.Location, error) {
	h, err := storage.GetHousehold(ctx, q, id)
	if err != nil {
		return Household{}, nil, err
	}
	hh, err := decodeHousehold(h)
	if err != nil {
		return hh, nil, err
	}
	loc, err := time.LoadLocation(h.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return hh, loc, nil
}

// ensureCycle creates the cycle of the week to plan if it does not exist.
func (s *Service) ensureCycle(ctx context.Context, householdID string, now time.Time) error {
	h, loc, err := s.loadHousehold(ctx, s.db.R, householdID)
	if err != nil {
		return err
	}
	week := cycle.PlanningWeek(now, h.Profile.Schedule, loc)
	if _, err := storage.GetCycle(ctx, s.db.R, householdID, week.String()); err == nil {
		return nil
	}
	tl := cycle.TimelineFor(h.Profile.Schedule, week, loc)
	settings, err := json.Marshal(settingsFor(h.Profile))
	if err != nil {
		return err
	}
	err = storage.InsertCycle(ctx, s.db.W, storage.Cycle{ID: storage.NewID(), HouseholdID: householdID, Week: week.String(),
		Status: storage.CycleScheduled, GenerationAt: tl.Generation, VotingOpensAt: tl.VotingOpens, VotingClosesAt: tl.VotingCloses,
		FinalizationAt: tl.Finalization, Settings: settings, CreatedAt: now, UpdatedAt: now})
	if errors.Is(err, storage.ErrConflict) {
		return nil
	}
	return err
}

// advance performs the next due transition of a cycle, if any.
func (s *Service) advance(ctx context.Context, id string, now time.Time) (bool, error) {
	c, err := storage.GetCycleByID(ctx, s.db.R, id)
	if err != nil {
		return false, err
	}
	switch c.Status {
	case storage.CycleScheduled:
		if now.Before(c.GenerationAt.AddDate(0, 0, -7)) {
			return false, nil
		}
		return s.transition(ctx, c, storage.CycleChange{From: c.Status, To: storage.CycleGenerating}, now, "cycle.generating", nil)
	case storage.CycleGenerating:
		if err := s.ensureGenerateJob(ctx, c, now); err != nil {
			// The archive fills the vote anyway.
			s.log.WarnContext(ctx, "queue recipe generation", "cycle", c.ID, "error", err.Error())
		}
		if now.Before(c.VotingOpensAt) {
			return false, nil
		}
		return true, s.openVoting(ctx, c, now)
	case storage.CycleVoting:
		if err := s.queueReminder(ctx, c, now); err != nil {
			return false, err
		}
		all, err := s.allSubmitted(ctx, c, 1)
		if err != nil {
			return false, err
		}
		if now.Before(c.VotingClosesAt) && !all {
			return false, nil
		}
		return true, s.finalize(ctx, c.ID, 1, now, all && now.Before(c.VotingClosesAt))
	case storage.CycleRunoff:
		all, err := s.allSubmitted(ctx, c, 2)
		if err != nil {
			return false, err
		}
		if c.RunoffClosesAt != nil && now.Before(*c.RunoffClosesAt) && !all {
			return false, nil
		}
		return true, s.finalize(ctx, c.ID, 2, now, false)
	}
	return false, nil
}

// transition is a CAS status change with outbox event and audit.
func (s *Service) transition(ctx context.Context, c storage.Cycle, ch storage.CycleChange, now time.Time, event string, details map[string]any) (bool, error) {
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := storage.TransitionCycle(ctx, tx, c.ID, ch, now); err != nil {
			return err
		}
		return s.announce(ctx, tx, c, event, details, now)
	})
	if errors.Is(err, storage.ErrConflict) {
		return false, nil // someone else moved it
	}
	return err == nil, err
}

func (s *Service) announce(ctx context.Context, tx *sql.Tx, c storage.Cycle, event string, details map[string]any, now time.Time) error {
	if details == nil {
		details = map[string]any{}
	}
	details["week"] = c.Week
	if err := storage.InsertOutbox(ctx, tx, c.HouseholdID, event, details, now); err != nil {
		return err
	}
	return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: c.HouseholdID, Action: event, TargetType: "cycle", TargetID: c.ID,
		Details: details, CreatedAt: now})
}

func (s *Service) allSubmitted(ctx context.Context, c storage.Cycle, round int) (bool, error) {
	members, err := storage.ListMembers(ctx, s.db.R, c.HouseholdID)
	if err != nil || len(members) == 0 {
		return false, err
	}
	ballots, err := storage.ListBallots(ctx, s.db.R, c.ID, round)
	if err != nil {
		return false, err
	}
	done := map[string]bool{}
	for _, b := range ballots {
		if b.SubmittedAt != nil {
			done[b.UserID] = true
		}
	}
	for _, m := range members {
		if !done[m.UserID] {
			return false, nil
		}
	}
	return true, nil
}

// ---- opening the vote --------------------------------------------------

type floatRandom struct{}

func (floatRandom) Float64() float64 { return rand.Float64() }

// openVoting fills the proposals from the archive and opens the vote, or
// marks the cycle when the archive cannot fill it. A vote is never opened
// after its closing time (downtime): the proposals are then decided by a
// marked lottery instead.
func (s *Service) openVoting(ctx context.Context, c storage.Cycle, now time.Time) error {
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		cur, err := storage.GetCycleByID(ctx, tx, c.ID)
		if err != nil || cur.Status != storage.CycleGenerating {
			return err
		}
		settings, err := decodeSettings(cur.Settings)
		if err != nil {
			return err
		}
		proposals, err := storage.ListProposals(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		want := map[string]int{}
		for _, class := range Classes {
			want[class] = max(settings.SlotsOf(class)*settings.ProposalsPerSlot-countActive(proposals, class), 0)
		}
		if err := s.fillFromArchive(ctx, tx, cur, proposals, want, "archive", now); err != nil {
			return err
		}
		if proposals, err = storage.ListProposals(ctx, tx, c.ID); err != nil {
			return err
		}
		for _, class := range Classes {
			if countActive(proposals, class) < settings.SlotsOf(class) {
				reason := AttentionTooFewRecipes
				if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: cur.Status, To: storage.CycleNeedsAttention, Attention: &reason}, now); err != nil {
					return err
				}
				return s.announce(ctx, tx, cur, "cycle.needs_attention", map[string]any{"reason": reason, "class": class}, now)
			}
		}
		if !now.Before(cur.VotingClosesAt) {
			// No retroactive voting: decide by lot and say so.
			return s.decideTx(ctx, tx, cur, settings, 1, now, false, FallbackVotingMissed)
		}
		if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: cur.Status, To: storage.CycleVoting}, now); err != nil {
			return err
		}
		return s.announce(ctx, tx, cur, "cycle.voting_opened", map[string]any{"closes": cur.VotingClosesAt}, now)
	})
	if errors.Is(err, storage.ErrConflict) {
		return nil
	}
	return err
}

func countActive(ps []storage.Proposal, class string) int {
	n := 0
	for _, p := range ps {
		if p.Class == class && p.RemovedAt == nil {
			n++
		}
	}
	return n
}

// eligible applies the hard rules: household diets must be met for sure,
// no member's allergen may be in it (unmapped lines make that unknown),
// and every appliance must be in the household.
func eligible(c recipe.Content, d recipe.Derived, profile household.Profile, rules dietRules) bool {
	return len(voteBlockers(c, d, profile, rules)) == 0
}

// Why a recipe cannot be proposed for a vote, as shown in the archive.
// member_rules never says which member or which rule.
const (
	BlockUnmapped    = "unmapped"     // lines outside the catalog: diets or allergens unknown
	BlockDiet        = "diet"         // does not meet a household diet
	BlockMemberRules = "member_rules" // an allergen or ingredient a member excludes
	BlockAppliance   = "appliance"    // needs an appliance the household lacks
)

// voteBlockers is ineligibility as codes, for people.
func voteBlockers(c recipe.Content, d recipe.Derived, profile household.Profile, rules dietRules) []string {
	var out []string
	add := func(code string) {
		if !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	unmapped := slices.ContainsFunc(d.Issues, func(i recipe.Issue) bool { return i.Code == "unmapped" })
	for _, diet := range profile.DietTags {
		switch d.Diets[diet] {
		case recipe.Yes:
		case recipe.Unknown:
			add(BlockUnmapped)
		default:
			add(BlockDiet)
		}
	}
	if (len(rules.Allergens) > 0 || len(rules.Excluded) > 0) && unmapped {
		add(BlockUnmapped)
	}
	for _, a := range d.Allergens {
		if rules.Allergens[a] {
			add(BlockMemberRules)
		}
	}
	for _, l := range c.Ingredients {
		if l.IngredientID != "" && rules.Excluded[l.IngredientID] {
			add(BlockMemberRules)
		}
	}
	for _, dev := range c.Devices {
		if !slices.Contains(profile.Devices, dev) {
			add(BlockAppliance)
		}
	}
	return out
}

// Kinds of blocked recipes: excluded by the household's or a member's
// rules on purpose, or incomplete until someone adds what is missing.
const (
	BlockedExcluded   = "excluded"
	BlockedIncomplete = "incomplete"
)

// VoteBlocked is a recipe the weekly vote leaves out, with the reasons.
type VoteBlocked struct {
	RecipeID string
	Title    string
	Kind     string
	Reasons  []string
	Unmapped int
}

// blockedKind: a rule excludes a recipe whatever is missing, so mapping
// its lines would not bring it into a vote.
func blockedKind(reasons []string) string {
	for _, r := range reasons {
		if r != BlockUnmapped {
			return BlockedExcluded
		}
	}
	return BlockedIncomplete
}

// VoteBlockers lists the household's recipes that cannot be proposed for
// a vote, and how many recipes the archive has.
func (s *Service) VoteBlockers(ctx context.Context, a Actor, householdID string) (int, []VoteBlocked, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return 0, nil, err
	}
	return s.voteBlocked(ctx, s.db.R, householdID)
}

func (s *Service) voteBlocked(ctx context.Context, q storage.Querier, householdID string) (int, []VoteBlocked, error) {
	h, _, err := s.loadHousehold(ctx, q, householdID)
	if err != nil {
		return 0, nil, err
	}
	members, err := storage.ListMembers(ctx, q, householdID)
	if err != nil {
		return 0, nil, err
	}
	rules := memberRules(members)
	lookup, err := lookupFor(ctx, q, householdID)
	if err != nil {
		return 0, nil, err
	}
	archive, err := storage.ArchiveRecipes(ctx, q, householdID)
	if err != nil {
		return 0, nil, err
	}
	out := []VoteBlocked{}
	for _, r := range archive {
		if !r.InVotes {
			continue // kept out on purpose, not a problem to fix
		}
		var content recipe.Content
		if err := json.Unmarshal(r.Content, &content); err != nil {
			return 0, nil, err
		}
		if reasons := voteBlockers(content, recipe.Derive(content, lookup), h.Profile, rules); len(reasons) > 0 {
			out = append(out, VoteBlocked{RecipeID: r.ID, Title: content.Title, Kind: blockedKind(reasons), Reasons: reasons,
				Unmapped: countUnmapped(content)})
		}
	}
	return len(archive), out, nil
}

// dietRules are the members' personal hard rules, merged over the
// household: allergens and excluded catalog ingredients (ADR 0012).
type dietRules struct {
	Allergens map[string]bool
	Excluded  map[string]bool
}

func memberRules(members []storage.MemberView) dietRules {
	r := dietRules{Allergens: map[string]bool{}, Excluded: map[string]bool{}}
	for _, m := range members {
		for _, a := range m.Allergens {
			r.Allergens[a] = true
		}
		for _, id := range m.ExcludedIngredients {
			r.Excluded[id] = true
		}
	}
	return r
}

// ineligibility lists why a recipe breaks the hard rules (for agents).
// It never names the member a rule comes from.
func ineligibility(c recipe.Content, d recipe.Derived, profile household.Profile, rules dietRules) []string {
	var out []string
	for _, diet := range profile.DietTags {
		if d.Diets[diet] != recipe.Yes {
			out = append(out, "does not meet the household diet "+diet)
		}
	}
	unmapped := slices.ContainsFunc(d.Issues, func(i recipe.Issue) bool { return i.Code == "unmapped" })
	if (len(rules.Allergens) > 0 || len(rules.Excluded) > 0) && unmapped {
		out = append(out, "has ingredients outside the catalog, so allergens and excluded ingredients are unknown")
	}
	for _, a := range d.Allergens {
		if rules.Allergens[a] {
			out = append(out, "contains the excluded allergen "+a)
		}
	}
	seen := map[string]bool{}
	for _, l := range c.Ingredients {
		if l.IngredientID != "" && rules.Excluded[l.IngredientID] && !seen[l.IngredientID] {
			seen[l.IngredientID] = true
			out = append(out, "contains the excluded ingredient "+l.IngredientID)
		}
	}
	for _, dev := range c.Devices {
		if !slices.Contains(profile.Devices, dev) {
			out = append(out, "needs the appliance "+dev+", which the household does not have")
		}
	}
	return out
}

// fillFromArchive adds up to want[class] proposals per class, skipping
// recipes the cycle already has (also removed ones). It returns how many
// were added in total.
func (s *Service) fillFromArchive(ctx context.Context, tx *sql.Tx, c storage.Cycle, existing []storage.Proposal, want map[string]int, source string, now time.Time) error {
	if want["single"]+want["batch"] == 0 {
		return nil
	}
	proposed := map[string]bool{}
	nextPos := map[string]int{}
	for _, p := range existing {
		proposed[p.RecipeID] = true
		nextPos[p.Class] = max(nextPos[p.Class], p.Position+1)
	}
	h, _, err := s.loadHousehold(ctx, tx, c.HouseholdID)
	if err != nil {
		return err
	}
	members, err := storage.ListMembers(ctx, tx, c.HouseholdID)
	if err != nil {
		return err
	}
	rules := memberRules(members)
	lookup, err := lookupFor(ctx, tx, c.HouseholdID)
	if err != nil {
		return err
	}
	archive, err := storage.ArchiveRecipes(ctx, tx, c.HouseholdID)
	if err != nil {
		return err
	}
	lastWon, err := storage.LastWonWeek(ctx, tx, c.HouseholdID)
	if err != nil {
		return err
	}
	week, err := cycle.ParseWeek(c.Week)
	if err != nil {
		return err
	}
	recentLimit := week.Add(-3).String() // 5.5: not chosen in the last three weeks
	// A win whose cooking was called off was not eaten: it does not block.
	skipped, err := skippedWins(ctx, tx, c.HouseholdID, recentLimit, week.Add(-1).String())
	if err != nil {
		return err
	}
	for recipeID, weeks := range skipped {
		if slices.Contains(weeks, lastWon[recipeID]) {
			delete(lastWon, recipeID)
		}
	}
	data, err := loadRankingData(ctx, tx, c.HouseholdID, c.Week)
	if err != nil {
		return err
	}
	settings, _, err := loadRecommendationSettings(ctx, tx, c.HouseholdID)
	if err != nil {
		return err
	}
	target, _, err := loadNutritionTarget(ctx, tx, c.HouseholdID)
	if err != nil {
		return err
	}
	var nutData map[string]estimate.Nutrition
	if target.Enabled {
		if nutData, err = nutritionData(ctx, tx, c.HouseholdID); err != nil {
			return err
		}
	}
	var memberIDs []string
	for _, m := range members {
		memberIDs = append(memberIDs, m.UserID)
	}
	var cands []ranking.Candidate
	for _, a := range archive {
		var content recipe.Content
		if err := json.Unmarshal(a.Content, &content); err != nil {
			continue
		}
		last := lastWon[a.ID]
		// 5.5: a "no" repeat wish in the last weeks excludes the recipe.
		// Recipes kept out of votes stay out, their recurrence rule too.
		if proposed[a.ID] || !a.InVotes || last != "" && last >= recentLimit || data.repeatNo[a.ID] {
			continue
		}
		if !eligible(content, recipe.Derive(content, lookup), h.Profile, rules) {
			continue
		}
		due := a.EveryWeeks > 0 && (last == "" || last <= week.Add(-a.EveryWeeks).String())
		since := -1
		if last != "" {
			since = weeksBetween(last, c.Week)
		}
		cand := ranking.Candidate{RecipeID: a.ID, Version: a.Version, Tags: content.Tags, Devices: content.Devices, Main: mainIngredient(content),
			Batch: content.BatchSuitable, Due: due, WeeksSince: since, Taste: data.tastes[a.ID], Repeat: data.repeat[a.ID],
			Likes: map[string]bool{}, Dislikes: map[string]bool{}}
		if target.Enabled {
			if a := portionAmounts(content, lookup, nutData); a != nil {
				if fit, ok := target.Fit(*a, dishGroups(content, lookup), macros.HiddenGroups(h.Profile.DietTags)); ok {
					cand.NutritionFit = &fit
				}
			}
		}
		for _, m := range memberIDs {
			cand.Likes[m] = matches(data.prefs[m], content, "like")
			cand.Dislikes[m] = matches(data.prefs[m], content, "dislike")
		}
		cands = append(cands, cand)
	}
	picks := ranking.Rank(ranking.Input{Members: memberIDs, Candidates: cands, Quota: want, RatedRecipes: data.rated, Settings: settings,
		NutritionTarget: target.Enabled}, floatRandom{})
	for _, class := range Classes {
		for i, p := range picks[class] {
			src := source
			if p.Marked {
				src = "recurring"
			}
			explanation, err := json.Marshal(Explanation{Bucket: p.Bucket, Terms: p.Terms})
			if err != nil {
				return err
			}
			if err := storage.InsertProposal(ctx, tx, storage.Proposal{ID: storage.NewID(), CycleID: c.ID, Class: class, RecipeID: p.RecipeID,
				RecipeVersion: p.Version, Source: src, Marked: p.Marked, Position: nextPos[class] + i, CreatedAt: now, Explanation: explanation}); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- deciding ----------------------------------------------------------

// finalize decides a round after its close (or when everyone is done).
func (s *Service) finalize(ctx context.Context, id string, round int, now time.Time, early bool) error {
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		c, err := storage.GetCycleByID(ctx, tx, id)
		if err != nil {
			return err
		}
		want := storage.CycleVoting
		if round == 2 {
			want = storage.CycleRunoff
		}
		if c.Status != want {
			return nil // already decided
		}
		settings, err := decodeSettings(c.Settings)
		if err != nil {
			return err
		}
		return s.decideTx(ctx, tx, c, settings, round, now, early, "")
	})
	if errors.Is(err, storage.ErrConflict) {
		return nil
	}
	return err
}

// decideTx runs the selection for every class, stores the decisions
// (reading back stored ones on retry) and moves the cycle on: to a
// runoff, to published, or to needs-attention when vetoes left too few
// candidates. Lottery, decision, status change and event share one
// transaction.
func (s *Service) decideTx(ctx context.Context, tx *sql.Tx, c storage.Cycle, settings CycleSettings, round int, now time.Time, early bool, fallback string) error {
	members, err := storage.ListMembers(ctx, tx, c.HouseholdID)
	if err != nil {
		return err
	}
	proposals, err := storage.ListProposals(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	votes := map[string]map[string]selection.Vote{}
	if fallback == "" {
		rows, err := storage.ListVotes(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		for _, v := range rows {
			if votes[v.UserID] == nil {
				votes[v.UserID] = map[string]selection.Vote{}
			}
			votes[v.UserID][v.ProposalID] = selection.Vote(v.Vote)
		}
	}
	rules := selection.Rules{TieBreak: settings.TieBreak, RunoffMinVoters: settings.RunoffMinVoters}
	needRunoff, incomplete := false, ""
	usedFallback := fallback
	decided, noVoteClasses := 0, 0
	winners := map[string][]string{}
	for _, class := range Classes {
		k := settings.SlotsOf(class)
		if k == 0 {
			continue
		}
		var cands []string
		for _, p := range proposals {
			if p.Class == class && p.RemovedAt == nil {
				cands = append(cands, p.ID)
			}
		}
		var dec StoredDecision
		if round == 1 {
			var ballots []selection.Ballot
			for _, m := range members {
				b := selection.Ballot{Voter: m.UserID, Votes: map[string]selection.Vote{}}
				for _, id := range cands {
					if v, ok := votes[m.UserID][id]; ok {
						b.Votes[id] = v
					}
				}
				ballots = append(ballots, b)
			}
			d := selection.Select(cands, ballots, k, rules, s.random)
			fb := fallback
			if fb == "" && d.Stage == selection.StageFallback {
				fb = FallbackNoVotes
			}
			if dec, err = s.saveDecision(ctx, tx, c.ID, class, 1, StoredDecision{RulesVersion: rulesVersion, Round: 1, Voters: len(members), Fallback: fb, Decision: d}, now); err != nil {
				return err
			}
		} else {
			first, err := s.loadDecision(ctx, tx, c.ID, class, 1)
			if err != nil {
				return err
			}
			dec = first
			if first.Runoff != nil {
				picks, err := storage.ListRunoffPicks(ctx, tx, c.ID)
				if err != nil {
					return err
				}
				var ballots []selection.RunoffBallot
				for _, m := range members {
					ballots = append(ballots, selection.RunoffBallot{Voter: m.UserID, Picks: picks[m.UserID]})
				}
				d := selection.ResolveRunoff(*first.Runoff, ballots, first.Scores, s.random)
				if dec, err = s.saveDecision(ctx, tx, c.ID, class, 2, StoredDecision{RulesVersion: rulesVersion, Round: 2, Voters: len(members), Fallback: fallback, Decision: d}, now); err != nil {
					return err
				}
			}
		}
		decided++
		winners[class] = dec.Winners
		if dec.Fallback == FallbackNoVotes {
			noVoteClasses++
		} else if dec.Fallback != "" && usedFallback == "" {
			usedFallback = dec.Fallback
		}
		if dec.Runoff != nil {
			needRunoff = true
		}
		if dec.Incomplete {
			incomplete = class
		}
	}

	// "Nobody voted" describes the cycle only if no class got a vote; a
	// class without votes is visible in its own decision stage.
	if usedFallback == "" && decided > 0 && noVoteClasses == decided {
		usedFallback = FallbackNoVotes
	}
	from := c.Status
	if round == 1 && needRunoff {
		closes := c.FinalizationAt.Add(-time.Hour)
		if closes.Before(now.Add(30 * time.Minute)) {
			// No time for a runoff before the plan is due: draw instead.
			if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: from, To: storage.CycleRunoff, RunoffClosesAt: &now}, now); err != nil {
				return err
			}
			c.Status = storage.CycleRunoff
			return s.decideTx(ctx, tx, c, settings, 2, now, false, FallbackRunoffNoTime)
		}
		if err := storage.TransitionCycle(ctx, tx, c.ID, storage.CycleChange{From: from, To: storage.CycleRunoff, RunoffClosesAt: &closes, ClosedEarly: &early}, now); err != nil {
			return err
		}
		return s.announce(ctx, tx, c, "cycle.runoff_opened", map[string]any{"closes": closes}, now)
	}
	ch := storage.CycleChange{From: from, To: storage.CyclePublished, Fallback: &usedFallback}
	if round == 1 {
		ch.ClosedEarly = &early
	}
	event := "cycle.published"
	details := map[string]any{"fallback": usedFallback, "closedEarly": early}
	if incomplete != "" {
		reason := AttentionIncomplete
		ch.To, ch.Attention, event = storage.CycleNeedsAttention, &reason, "cycle.needs_attention"
		details["reason"], details["class"] = reason, incomplete
	} else if _, err := s.placePlan(ctx, tx, c, settings, winners, nil, PlanPublished, "", now); err != nil {
		var u *planner.UnsolvableError
		if !errors.As(err, &u) {
			return err
		}
		// Never swap a winner silently: the cycle asks for a decision.
		reason := AttentionPlanUnsolvable
		ch.To, ch.Attention, event = storage.CycleNeedsAttention, &reason, "cycle.needs_attention"
		details["reason"], details["planner"] = reason, u.Reasons
	}
	if err := storage.TransitionCycle(ctx, tx, c.ID, ch, now); err != nil {
		return err
	}
	return s.announce(ctx, tx, c, event, details, now)
}

func (s *Service) saveDecision(ctx context.Context, tx *sql.Tx, cycleID, class string, round int, d StoredDecision, now time.Time) (StoredDecision, error) {
	raw, err := json.Marshal(d)
	if err != nil {
		return d, err
	}
	stored, err := storage.SaveDecision(ctx, tx, cycleID, class, round, raw, now)
	if err != nil {
		return d, err
	}
	var out StoredDecision
	return out, json.Unmarshal(stored, &out)
}

func (s *Service) loadDecision(ctx context.Context, q storage.Querier, cycleID, class string, round int) (StoredDecision, error) {
	raw, err := storage.GetDecision(ctx, q, cycleID, class, round)
	if err != nil {
		return StoredDecision{}, err
	}
	var out StoredDecision
	return out, json.Unmarshal(raw, &out)
}
