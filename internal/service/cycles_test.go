// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/selection"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

type seededRandom struct {
	mu sync.Mutex
	r  *rand.Rand
}

func (s *seededRandom) IntN(n int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.r.IntN(n)
}

var berlin = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	return loc
}()

func at(y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, berlin)
}

type cycleEnv struct {
	t       *testing.T
	ctx     context.Context
	db      *storage.DB
	svc     *Service
	clock   *fakeClock
	hh      string
	members []string // user IDs; [0] is the owner
}

// newCycleEnv creates a household with n members and the starter recipes.
func newCycleEnv(t *testing.T, n int, starters bool) *cycleEnv {
	t.Helper()
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Migrate(ctx, storage.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{t: at(2026, 12, 3, 10, 0)} // Thursday
	svc := New(db, auth.NewHasher(auth.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32}, 2),
		DefaultOptions, clock.Now, nil)
	svc.SetRandomSource(&seededRandom{r: rand.New(rand.NewPCG(1, 2))})
	if err := svc.SyncCatalog(ctx); err != nil {
		t.Fatal(err)
	}
	owner, h, err := svc.CreateOwner(ctx, CreateOwnerInput{Email: "owner@example.org", DisplayName: "Owner", Password: "correct horse battery",
		Locale: "de", HouseholdName: "Home", Timezone: "Europe/Berlin"})
	if err != nil {
		t.Fatal(err)
	}
	e := &cycleEnv{t: t, ctx: ctx, db: db, svc: svc, clock: clock, hh: h.ID, members: []string{owner.ID}}
	for i := 1; i < n; i++ {
		u := storage.User{ID: storage.NewID(), Email: string(rune('a'+i)) + "@example.org", DisplayName: string(rune('A' + i)), Locale: "de",
			CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
		if err := storage.InsertUser(ctx, db.W, u); err != nil {
			t.Fatal(err)
		}
		if err := storage.InsertMembership(ctx, db.W, storage.Membership{HouseholdID: h.ID, UserID: u.ID, Role: "member", CreatedAt: clock.Now()}); err != nil {
			t.Fatal(err)
		}
		e.members = append(e.members, u.ID)
	}
	if starters {
		if _, err := svc.SeedRecipesAsOperator(ctx, h.ID); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e *cycleEnv) tick(at time.Time) {
	e.t.Helper()
	e.clock.Set(at)
	if _, err := e.svc.Tick(e.ctx); err != nil {
		e.t.Fatal(err)
	}
}

func (e *cycleEnv) cycle(week string) storage.Cycle {
	e.t.Helper()
	c, err := storage.GetCycle(e.ctx, e.db.R, e.hh, week)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *cycleEnv) view(user, week string) CycleView {
	e.t.Helper()
	v, err := e.svc.Cycle(e.ctx, user, e.hh, week)
	if err != nil {
		e.t.Fatal(err)
	}
	return v
}

// voteAll lets every member vote vote on every active proposal.
func (e *cycleEnv) voteAll(week string, vote selection.Vote) {
	e.t.Helper()
	for _, u := range e.members {
		votes := map[string]string{}
		for _, p := range e.view(u, week).Proposals {
			if p.RemovedAt == nil {
				votes[p.ID] = string(vote)
			}
		}
		if _, err := e.svc.SetVotes(e.ctx, u, e.hh, week, votes); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *cycleEnv) outbox(kind string) int {
	e.t.Helper()
	var n int
	if err := e.db.R.QueryRowContext(e.ctx, `SELECT count(*) FROM outbox WHERE household_id = ? AND kind = ?`, e.hh, kind).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

const week = "2026-W51" // Monday 14 December; vote Sunday 6 to Tuesday 8 December

func TestCycleHappyPathWithEarlyClose(t *testing.T) {
	e := newCycleEnv(t, 3, true)
	e.tick(at(2026, 12, 3, 10, 0))
	c := e.cycle(week)
	if c.Status != storage.CycleGenerating || !c.VotingOpensAt.Equal(at(2026, 12, 6, 9, 0)) || !c.VotingClosesAt.Equal(at(2026, 12, 8, 18, 0)) {
		t.Fatalf("cycle: %+v", c)
	}
	// Not yet open: voting is refused.
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, map[string]string{}); !errors.Is(err, ErrVotingClosed) {
		t.Fatalf("vote before opening: %v", err)
	}

	e.tick(at(2026, 12, 6, 9, 0))
	v := e.view(e.members[0], week)
	if v.Cycle.Status != storage.CycleVoting {
		t.Fatalf("status %s", v.Cycle.Status)
	}
	byClass := map[string]int{}
	for _, p := range v.Proposals {
		byClass[p.Class]++
	}
	if byClass["single"] != 6 || byClass["batch"] != 4 {
		t.Fatalf("proposals per class (E12): %v", byClass)
	}
	if v.Proposals[0].Title == "" || v.Decisions["single"].Winners != nil {
		t.Fatalf("view before close: %+v", v.Proposals[0])
	}

	// Two members vote; the third has not: missing and neutral differ.
	// A clear order per class: the top slots get love, the rest less.
	votes := map[string]string{}
	pos := map[string]int{}
	for _, p := range v.Proposals {
		order := []string{"love", "love", "love", "like", "neutral", "dislike"}
		if p.Class == "batch" {
			order = []string{"love", "love", "like", "neutral"}
		}
		votes[p.ID] = order[pos[p.Class]]
		pos[p.Class]++
	}
	for _, u := range e.members[:2] {
		if _, err := e.svc.SetVotes(e.ctx, u, e.hh, week, votes); err != nil {
			t.Fatal(err)
		}
	}
	v = e.view(e.members[0], week)
	states := []string{v.Participation[0].State, v.Participation[1].State, v.Participation[2].State}
	slices.Sort(states)
	if !slices.Equal(states, []string{ParticipationNotVoting, ParticipationVoting, ParticipationVoting}) {
		t.Fatalf("participation: %+v", v.Participation)
	}

	// Everybody done: the vote closes early.
	for _, u := range e.members {
		if _, err := e.svc.SetSubmitted(e.ctx, u, e.hh, week, true); err != nil {
			t.Fatal(err)
		}
	}
	e.tick(at(2026, 12, 6, 12, 0))
	v = e.view(e.members[2], week)
	if v.Cycle.Status != storage.CyclePublished || !v.Cycle.ClosedEarly {
		t.Fatalf("early close: %+v", v.Cycle)
	}
	if len(v.Decisions["single"].Winners) != 3 || len(v.Decisions["batch"].Winners) != 2 {
		t.Fatalf("winners: %+v", v.Decisions)
	}
	// The member who did not vote shows as missing in the scores, not as neutral.
	for _, p := range v.Proposals {
		if p.Score == nil || p.Score.Missing != 1 || p.Score.Votes != 2 {
			t.Fatalf("score of %s: %+v", p.ID, p.Score)
		}
	}
	if e.outbox("cycle.voting_opened") != 1 || e.outbox("cycle.published") != 1 {
		t.Fatal("events")
	}
}

func TestVoteAtDeadlineIsRejected(t *testing.T) {
	e := newCycleEnv(t, 1, true)
	e.tick(at(2026, 12, 6, 9, 0))
	p := e.view(e.members[0], week).Proposals[0]
	e.clock.Set(at(2026, 12, 8, 17, 59))
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, map[string]string{p.ID: "love"}); err != nil {
		t.Fatalf("a minute before: %v", err)
	}
	e.clock.Set(at(2026, 12, 8, 18, 0))
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, map[string]string{p.ID: "like"}); !errors.Is(err, ErrVotingClosed) {
		t.Fatalf("exactly at the deadline: %v", err)
	}
}

func TestVetoBudgetAndValidation(t *testing.T) {
	e := newCycleEnv(t, 1, true)
	e.tick(at(2026, 12, 6, 9, 0))
	ps := e.view(e.members[0], week).Proposals
	vetos := map[string]string{}
	for _, p := range ps[:4] {
		vetos[p.ID] = "veto"
	}
	var v *ValidationError
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, vetos); !errors.As(err, &v) {
		t.Fatalf("four vetoes: %v", err)
	}
	if got := e.view(e.members[0], week).VetosUsed; got != 0 {
		t.Fatalf("rejected vetoes were stored: %d", got)
	}
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, map[string]string{"nope": "love"}); !errors.As(err, &v) {
		t.Fatalf("unknown proposal: %v", err)
	}
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, map[string]string{ps[0].ID: "meh"}); !errors.As(err, &v) {
		t.Fatalf("unknown vote: %v", err)
	}
}

func TestFinalizationHappensOnce(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 6, 9, 0))
	e.voteAll(week, selection.Like)
	e.clock.Set(at(2026, 12, 8, 18, 0))
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.svc.Tick(e.ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var n int
	if err := e.db.R.QueryRowContext(e.ctx, `SELECT count(*) FROM selection_decisions`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("decisions: %d %v", n, err)
	}
	if e.cycle(week).Status != storage.CyclePublished || e.outbox("cycle.published") != 1 {
		t.Fatal("published once")
	}
}

// A stored decision is read back, never drawn again (crash after the
// lottery but before the status change).
func TestRetryReadsStoredDecision(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 6, 9, 0))
	ps := e.view(e.members[0], week).Proposals
	var singles []string
	for _, p := range ps {
		if p.Class == "single" {
			singles = append(singles, p.ID)
		}
	}
	stored := StoredDecision{RulesVersion: 1, Round: 1, Voters: 2, Decision: selection.Decision{Winners: singles[3:6], Stage: selection.StageLottery}}
	raw, _ := json.Marshal(stored)
	if _, err := storage.SaveDecision(e.ctx, e.db.W, e.cycle(week).ID, "single", 1, raw, e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	e.tick(at(2026, 12, 8, 18, 0))
	if got := e.view(e.members[0], week).Decisions["single"].Winners; !slices.Equal(got, singles[3:6]) {
		t.Fatalf("retry drew again: %v", got)
	}
}

func TestMissedVotingWindowFallsBack(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 3, 10, 0)) // generating
	// The server was down from before the vote opened until after it closed.
	e.tick(at(2026, 12, 8, 20, 0))
	c := e.cycle(week)
	if c.Status != storage.CyclePublished || c.Fallback != FallbackVotingMissed {
		t.Fatalf("fallback: %+v", c)
	}
	if e.outbox("cycle.voting_opened") != 0 {
		t.Fatal("the vote must not be opened retroactively")
	}
	events, err := storage.ListAudit(e.ctx, e.db.R, e.hh, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(events, func(a storage.AuditEvent) bool {
		return a.Action == "cycle.published" && a.Details["fallback"] == FallbackVotingMissed
	}) {
		t.Fatalf("fallback not audited: %+v", events)
	}
}

func TestNobodyVotedIsMarked(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 6, 9, 0))
	e.tick(at(2026, 12, 8, 18, 0))
	if c := e.cycle(week); c.Status != storage.CyclePublished || c.Fallback != FallbackNoVotes {
		t.Fatalf("no votes: %+v", c)
	}
}

func TestRunoffFlow(t *testing.T) {
	e := newCycleEnv(t, 3, true)
	e.tick(at(2026, 12, 6, 9, 0))
	e.voteAll(week, selection.Like) // all equal: runoff in both classes
	e.tick(at(2026, 12, 8, 18, 0))
	c := e.cycle(week)
	if c.Status != storage.CycleRunoff || c.RunoffClosesAt == nil || !c.RunoffClosesAt.Equal(at(2026, 12, 9, 14, 0)) {
		t.Fatalf("runoff: %+v", c)
	}
	v := e.view(e.members[0], week)
	if len(v.Runoffs) != 2 {
		t.Fatalf("runoffs: %+v", v.Runoffs)
	}
	// Votes are closed now; runoff picks are open.
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, map[string]string{}); !errors.Is(err, ErrVotingClosed) {
		t.Fatalf("votes during runoff: %v", err)
	}
	var want []string
	for _, r := range v.Runoffs {
		pick := r.Candidates[len(r.Candidates)-r.Pick:]
		want = append(want, pick...)
		for _, u := range e.members {
			if _, err := e.svc.SetRunoffPicks(e.ctx, u, e.hh, week, r.Class, pick); err != nil {
				t.Fatal(err)
			}
		}
		var verr *ValidationError
		if _, err := e.svc.SetRunoffPicks(e.ctx, e.members[0], e.hh, week, r.Class, r.Candidates); !errors.As(err, &verr) {
			t.Fatalf("too many picks: %v", err)
		}
	}
	for _, u := range e.members {
		if _, err := e.svc.SetSubmitted(e.ctx, u, e.hh, week, true); err != nil {
			t.Fatal(err)
		}
	}
	e.tick(at(2026, 12, 9, 8, 0))
	v = e.view(e.members[1], week)
	if v.Cycle.Status != storage.CyclePublished {
		t.Fatalf("after runoff: %s", v.Cycle.Status)
	}
	var got []string
	for _, class := range Classes {
		got = append(got, v.Decisions[class].Winners...)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("runoff winners %v, want %v", got, want)
	}
}

func TestTooFewRecipesNeedsAttention(t *testing.T) {
	e := newCycleEnv(t, 1, false)
	e.tick(at(2026, 12, 6, 9, 0))
	if c := e.cycle(week); c.Status != storage.CycleNeedsAttention || c.Attention != AttentionTooFewRecipes {
		t.Fatalf("empty archive: %+v", c)
	}
}

func TestProposalsRespectHardRules(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	// Vegan household with a member allergic to nuts.
	h, err := storage.GetHousehold(e.ctx, e.db.R, e.hh)
	if err != nil {
		t.Fatal(err)
	}
	var p household.Profile
	_ = json.Unmarshal(h.Profile, &p)
	p.DietTags = []string{"vegan"}
	p.Devices = append(p.Devices, "oven", "blender", "air_fryer", "thermomix")
	h.Profile, _ = json.Marshal(p)
	if _, err := storage.UpdateHousehold(e.ctx, e.db.W, h, h.Version, e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	m, _ := storage.GetMembership(e.ctx, e.db.R, e.hh, e.members[1])
	m.Allergens = []string{"nuts"}
	if err := storage.UpdateMembership(e.ctx, e.db.W, m); err != nil {
		t.Fatal(err)
	}
	e.tick(at(2026, 12, 6, 9, 0))
	lookup, err := lookupFor(e.ctx, e.db.R, e.hh)
	if err != nil {
		t.Fatal(err)
	}
	v := e.view(e.members[0], week)
	if len(v.Proposals) == 0 {
		t.Fatalf("no proposals: %+v", v.Cycle)
	}
	for _, prop := range v.Proposals {
		r, err := e.svc.Recipe(e.ctx, UserActor(e.members[0]), e.hh, prop.RecipeID, prop.RecipeVersion, 0)
		if err != nil {
			t.Fatal(err)
		}
		d := recipe.Derive(r.Content, lookup)
		if d.Diets["vegan"] != recipe.Yes || slices.Contains(d.Allergens, "nuts") {
			t.Fatalf("%s breaks a hard rule: %+v", r.Content.Title, d)
		}
		if prop.Class == "batch" && !r.Content.BatchSuitable {
			t.Fatalf("%s is not batch-suitable", r.Content.Title)
		}
	}
}

func TestWeek53Cycle(t *testing.T) {
	e := newCycleEnv(t, 1, true)
	e.tick(at(2026, 12, 17, 12, 0))
	c := e.cycle("2026-W53")
	if !c.VotingOpensAt.Equal(at(2026, 12, 20, 9, 0)) || !c.FinalizationAt.Equal(at(2026, 12, 23, 15, 0)) {
		t.Fatalf("W53 timeline: %+v", c)
	}
	// After its finalization the next cycle is 2027-W01.
	e.tick(at(2026, 12, 23, 16, 0))
	_ = e.cycle("2027-W01")
}

// Votes in one class only: the other class is drawn, but the cycle does
// not claim that nobody voted.
func TestNoVotesInOneClassOnly(t *testing.T) {
	e := newCycleEnv(t, 1, true)
	e.tick(at(2026, 12, 6, 9, 0))
	var single string
	for _, p := range e.view(e.members[0], week).Proposals {
		if p.Class == "single" {
			single = p.ID
			break
		}
	}
	if _, err := e.svc.SetVotes(e.ctx, e.members[0], e.hh, week, map[string]string{single: "love"}); err != nil {
		t.Fatal(err)
	}
	e.tick(at(2026, 12, 8, 18, 0))
	v := e.view(e.members[0], week)
	if v.Cycle.Fallback != "" || v.Decisions["batch"].Stage != "fallback" || v.Decisions["single"].Stage == "fallback" {
		t.Fatalf("fallback %q, stages %s/%s", v.Cycle.Fallback, v.Decisions["single"].Stage, v.Decisions["batch"].Stage)
	}
}
