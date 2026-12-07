// SPDX-License-Identifier: MPL-2.0

package service

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func (e *cycleEnv) session(user string) storage.Session {
	return storage.Session{UserID: user, AuthenticatedAt: e.clock.Now()}
}

func TestExportsAndAccountDeletion(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	owner, member := e.members[0], e.members[1]
	e.publish()
	p := e.plan(0)
	ck := p.Content.Cookings[0]
	e.clock.Set(at(2026, 12, 14, 19, 0))
	if err := e.svc.MarkCooked(e.ctx, owner, e.hh, week, ck.Slot.Index); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RateCooking(e.ctx, member, e.hh, week, ck.Slot.Index, RatingInput{Taste: 2, Comment: "zu salzig"}); err != nil {
		t.Fatal(err)
	}

	mine, err := e.svc.ExportMe(e.ctx, member)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(mine)
	for _, want := range []string{"zu salzig", `"votes"`, `"ballots"`, `"ratings"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("account export lacks %s", want)
		}
	}
	for _, secret := range []string{"token_hash", "csrf", "password"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("account export contains %s", secret)
		}
	}

	if _, err := e.svc.ExportHousehold(e.ctx, member, e.hh); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member exported the household: %v", err)
	}
	hh, err := e.svc.ExportHousehold(e.ctx, owner, e.hh)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(hh)
	if !strings.Contains(string(raw), `"recipeVersions"`) || strings.Contains(string(raw), "zu salzig") || strings.Contains(string(raw), "@example.org") {
		t.Fatalf("household export: personal data or content missing (%d bytes)", len(raw))
	}

	// Deleting needs a recent sign-in; the last owner of a shared
	// household must hand over first.
	stale := e.session(member)
	stale.AuthenticatedAt = e.clock.Now().Add(-ReauthWindow * 2)
	if err := e.svc.DeleteAccount(e.ctx, stale); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("stale session: %v", err)
	}
	if err := e.svc.DeleteAccount(e.ctx, e.session(owner)); !errors.Is(err, ErrLastOwner) {
		t.Fatalf("last owner: %v", err)
	}
	if err := e.svc.DeleteAccount(e.ctx, e.session(member)); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = e.db.R.QueryRowContext(e.ctx, `SELECT count(*) FROM ratings WHERE user_id = ?`, member).Scan(&n)
	if n != 0 {
		t.Fatal("ratings survived the account")
	}
	if _, err := storage.GetUser(e.ctx, e.db.R, member); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("user survived")
	}
	// The household goes on with the others.
	if _, err := e.svc.ExportHousehold(e.ctx, owner, e.hh); err != nil {
		t.Fatal(err)
	}

	// A household with a single member disappears with the account.
	o := storage.User{ID: storage.NewID(), Email: "solo@example.org", DisplayName: "Solo", Locale: "de", CreatedAt: e.clock.Now(), UpdatedAt: e.clock.Now()}
	if err := storage.InsertUser(e.ctx, e.db.W, o); err != nil {
		t.Fatal(err)
	}
	other := o.ID
	solo, err := e.svc.CreateHousehold(e.ctx, other, "Allein", "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.DeleteAccount(e.ctx, e.session(other)); err != nil {
		t.Fatal(err)
	}
	if _, err := storage.GetHousehold(e.ctx, e.db.R, solo.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("single-member household survived")
	}
}

func TestQuotasAndSignup(t *testing.T) {
	e := newCycleEnv(t, 2, false)
	e.svc.ConfigureHosting(false, Quotas{HouseholdsPerUser: 2, MembersPerHousehold: 2, RecipesPerHousehold: 1})
	if _, err := e.svc.Signup(e.ctx, SignupInput{Email: "new@example.org"}); !errors.Is(err, ErrSignupDisabled) {
		t.Fatalf("signup while off: %v", err)
	}
	var q *QuotaError
	if _, err := e.svc.CreateHousehold(e.ctx, e.members[0], "Zweiter", "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateHousehold(e.ctx, e.members[0], "Dritter", "Europe/Berlin"); !errors.As(err, &q) || q.Quota != "households" {
		t.Fatalf("household quota: %v", err)
	}
	if _, _, err := e.svc.CreateInvitation(e.ctx, e.members[0], e.hh, "member", "", 7); err != nil {
		t.Fatal(err)
	}
	inv, token, err := e.svc.CreateInvitation(e.ctx, e.members[0], e.hh, "member", "", 7)
	if err != nil || inv.ID == "" {
		t.Fatal(err)
	}
	if _, err := e.svc.RegisterWithInvitation(e.ctx, RegisterInput{Token: token, Email: "third@example.org", DisplayName: "Third",
		Password: "correct horse battery staple", Locale: "de"}); !errors.As(err, &q) || q.Quota != "members" {
		t.Fatalf("member quota: %v", err)
	}
	content := lentils("single").Recipe
	if _, err := e.svc.CreateRecipe(e.ctx, UserActor(e.members[0]), e.hh, content, OriginManual, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateRecipe(e.ctx, UserActor(e.members[0]), e.hh, content, OriginManual, ""); !errors.As(err, &q) || q.Quota != "recipes" {
		t.Fatalf("recipe quota: %v", err)
	}

	e.svc.ConfigureHosting(true, DefaultQuotas)
	ns, err := e.svc.Signup(e.ctx, SignupInput{Email: "New@Example.org", DisplayName: "Neu", Password: "correct horse battery staple",
		Locale: "de", HouseholdName: "WG", Timezone: "Europe/Berlin"})
	if err != nil || ns.Token == "" || ns.User.Email != "new@example.org" {
		t.Fatalf("signup: %v %+v", err, ns.User)
	}
	if _, err := e.svc.Signup(e.ctx, SignupInput{Email: "new@example.org", DisplayName: "X", Password: "correct horse battery staple",
		HouseholdName: "Y", Timezone: "Europe/Berlin"}); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("duplicate: %v", err)
	}

	users, err := e.svc.OperatorUsers(e.ctx)
	if err != nil || len(users) != 3 {
		t.Fatalf("users: %v %d", err, len(users))
	}
	if err := e.svc.OperatorSetDisabled(e.ctx, "new@example.org", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PasswordLogin(e.ctx, "new@example.org", "correct horse battery staple", ""); err == nil {
		t.Fatal("disabled account signed in")
	}
	households, err := e.svc.OperatorHouseholds(e.ctx)
	if err != nil || len(households) != 3 {
		t.Fatalf("households: %v %d", err, len(households))
	}
	if err := e.svc.OperatorDeleteHousehold(e.ctx, households[2].ID, "falsch"); err == nil {
		t.Fatal("deleted without the right name")
	}
	if err := e.svc.OperatorDeleteHousehold(e.ctx, households[2].ID, households[2].Name); err != nil {
		t.Fatal(err)
	}
}

// Old recipe versions stay reproducible: a published plan keeps cooking
// the version it was planned with, even after the recipe changed.
func TestOldRecipeVersionsStayReproducible(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	e.publish()
	ck := e.plan(0).Content.Cookings[0]
	before, err := e.svc.Recipe(e.ctx, UserActor(e.members[0]), e.hh, ck.Dish.RecipeID, ck.Dish.Version, 0)
	if err != nil {
		t.Fatal(err)
	}
	changed := before.Content
	changed.Title += " (neu)"
	changed.Steps = append(changed.Steps, changed.Steps[0])
	if _, err := e.svc.UpdateRecipe(e.ctx, UserActor(e.members[0]), e.hh, ck.Dish.RecipeID, Precondition{Any: true}, changed, "geändert"); err != nil {
		t.Fatal(err)
	}
	again, err := e.svc.Recipe(e.ctx, UserActor(e.members[0]), e.hh, ck.Dish.RecipeID, ck.Dish.Version, 0)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(before.Content)
	b, _ := json.Marshal(again.Content)
	if string(a) != string(b) || again.Version.Number != ck.Dish.Version {
		t.Fatalf("version %d changed", ck.Dish.Version)
	}
	content, err := scaledContent(e.ctx, e.db.R, ck.Dish.RecipeID, ck.Dish.Version, ck.Servings)
	if err != nil || content.Title != before.Content.Title || len(content.Steps) != len(before.Content.Steps) {
		t.Fatalf("plan cooks another version: %v %q", err, content.Title)
	}
	if p := e.plan(0); p.Content.Cookings[0].Dish.Version != ck.Dish.Version {
		t.Fatal("plan moved to the new version")
	}
}

func TestChangePasswordHardening(t *testing.T) {
	e := newCycleEnv(t, 2, false)
	owner, member := e.members[0], e.members[1]

	// Without a password, only a recent sign-in may set one.
	stale := e.session(member)
	stale.AuthenticatedAt = e.clock.Now().Add(-ReauthWindow * 2)
	if err := e.svc.ChangePassword(e.ctx, member, stale, "", "a new long password"); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("stale session set a password: %v", err)
	}
	if err := e.svc.ChangePassword(e.ctx, member, e.session(member), "", "a new long password"); err != nil {
		t.Fatalf("fresh session: %v", err)
	}

	// Guessing the current password is rate limited per account.
	var limited *RateLimitedError
	for i := 0; i < 6; i++ {
		err := e.svc.ChangePassword(e.ctx, owner, e.session(owner), "wrong guess", "a new long password")
		if errors.As(err, &limited) {
			if i < 5 {
				t.Fatalf("limited after %d attempts", i)
			}
			return
		}
	}
	t.Fatal("no rate limit on wrong current passwords")
}
