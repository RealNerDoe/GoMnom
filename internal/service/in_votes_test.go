// SPDX-License-Identifier: MPL-2.0

package service

import (
	"errors"
	"slices"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// A recipe kept out of the votes is never proposed from the archive, its
// recurrence rule rests, it is no vote blocker, but it can still be added
// to a vote by hand.
func TestRecipeKeptOutOfVotes(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.tick(at(2026, 12, 3, 10, 0)) // the cycle exists, the vote opens on Sunday
	owner, member := e.members[0], e.members[1]
	before := e.eligibleArchive()
	if len(before) < 2 {
		t.Fatalf("eligible archive: %v", before)
	}
	x := before[0]
	if err := e.svc.SetRecurrence(e.ctx, owner, e.hh, x, 1); err != nil {
		t.Fatal(err)
	}

	// Any member may keep a recipe out; it is no new version.
	if err := e.svc.SetInVotes(e.ctx, member, e.hh, x, false); err != nil {
		t.Fatalf("member keeps a recipe out: %v", err)
	}
	if err := e.svc.SetInVotes(e.ctx, "stranger", e.hh, x, true); err == nil {
		t.Fatal("a stranger changed the recipe")
	}
	v, err := e.svc.Recipe(e.ctx, UserActor(owner), e.hh, x, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if v.Recipe.InVotes || v.Recipe.CurrentVersion != 1 || v.Recipe.EveryWeeks == nil || *v.Recipe.EveryWeeks != 1 {
		t.Fatalf("kept out: inVotes %v, version %d, every %v", v.Recipe.InVotes, v.Recipe.CurrentVersion, v.Recipe.EveryWeeks)
	}
	if e.audits("recipe.in_votes") != 1 {
		t.Fatal("no audit event")
	}

	// The archive leaves it out, the existing rule rests, a new one is refused.
	if after := e.eligibleArchive(); slices.Contains(after, x) || len(after) != len(before)-1 {
		t.Fatalf("still proposed: %v", after)
	}
	var verr *ValidationError
	if err := e.svc.SetRecurrence(e.ctx, owner, e.hh, x, 2); !errors.As(err, &verr) {
		t.Fatalf("recurrence for a recipe kept out: %v", err)
	}
	if err := e.svc.SetRecurrence(e.ctx, owner, e.hh, x, 0); err != nil {
		t.Fatalf("remove the resting rule: %v", err)
	}

	// Filters find it, either way.
	out, in := false, true
	items, _, err := e.svc.Recipes(e.ctx, UserActor(owner), e.hh, RecipeQuery{InVotes: &out})
	if err != nil || len(items) != 1 || items[0].ID != x {
		t.Fatalf("kept out: %v %v", items, err)
	}
	items, _, err = e.svc.Recipes(e.ctx, UserActor(owner), e.hh, RecipeQuery{InVotes: &in, Limit: 200})
	if err != nil || slices.ContainsFunc(items, func(r storage.Recipe) bool { return r.ID == x }) {
		t.Fatalf("in votes: %v", err)
	}

	// The vote opens without it; by hand it may still join.
	e.tick(at(2026, 12, 6, 9, 0))
	for _, class := range Classes {
		if slices.ContainsFunc(e.proposals(class), func(p ProposalView) bool { return p.RecipeID == x }) {
			t.Fatal("proposed although kept out")
		}
	}
	if _, err := e.svc.AddProposal(e.ctx, owner, e.hh, week, "single", x); err != nil {
		t.Fatalf("added by hand: %v", err)
	}

	// Letting it in again brings it back.
	if err := e.svc.SetInVotes(e.ctx, owner, e.hh, x, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetRecurrence(e.ctx, owner, e.hh, x, 2); err != nil {
		t.Fatalf("recurrence once let in: %v", err)
	}
}

// A recipe kept out is not a problem to fix in the vote blocker list.
func TestKeptOutIsNoVoteBlocker(t *testing.T) {
	e := newCycleEnv(t, 1, true)
	_, blocked, err := e.svc.VoteBlockers(e.ctx, UserActor(e.members[0]), e.hh)
	if err != nil || len(blocked) == 0 {
		t.Fatalf("starter recipes without blockers: %v", err)
	}
	id := blocked[0].RecipeID
	if err := e.svc.SetInVotes(e.ctx, e.members[0], e.hh, id, false); err != nil {
		t.Fatal(err)
	}
	_, after, err := e.svc.VoteBlockers(e.ctx, UserActor(e.members[0]), e.hh)
	if err != nil || len(after) != len(blocked)-1 || slices.ContainsFunc(after, func(b VoteBlocked) bool { return b.RecipeID == id }) {
		t.Fatalf("blockers after keeping one out: %d of %d, %v", len(after), len(blocked), err)
	}
}

// Export and import keep the mark.
func TestExportImportKeepsOutOfVotes(t *testing.T) {
	e := newCycleEnv(t, 1, true)
	owner := UserActor(e.members[0])
	all, err := e.svc.ExportRecipes(e.ctx, owner, e.hh)
	if err != nil || len(all) == 0 {
		t.Fatal(err)
	}
	items, _, err := e.svc.Recipes(e.ctx, owner, e.hh, RecipeQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(items, func(r storage.Recipe) bool { return r.Title == all[0].Content.Title })
	if i < 0 {
		t.Fatalf("%q not listed", all[0].Content.Title)
	}
	if err := e.svc.SetInVotes(e.ctx, e.members[0], e.hh, items[i].ID, false); err != nil {
		t.Fatal(err)
	}
	all, err = e.svc.ExportRecipes(e.ctx, owner, e.hh)
	if err != nil {
		t.Fatal(err)
	}
	kept := 0
	for _, r := range all {
		if !r.InVotes {
			kept++
		}
	}
	if kept != 1 || all[0].InVotes {
		t.Fatalf("exported: %d kept out, first %v", kept, all[0].InVotes)
	}
	res, err := e.svc.ImportRecipes(e.ctx, owner, e.hh, []PortableRecipe{all[0], all[1]}, true)
	if err != nil {
		t.Fatal(err)
	}
	if res.Recipes[0].InVotes || !res.Recipes[1].InVotes {
		t.Fatalf("imported: %v %v", res.Recipes[0].InVotes, res.Recipes[1].InVotes)
	}
}
