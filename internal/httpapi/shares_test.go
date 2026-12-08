// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

// sharedRecipe creates a recipe in household hh with one built-in line,
// one line on a household ingredient called name, one unmapped line and
// a source URL.
func sharedRecipe(t *testing.T, c *client, hh, ownIngredient string) Recipe {
	t.Helper()
	body := dalBody("Seitan-Curry")
	content := body["content"].(map[string]any)
	content["ingredients"] = []map[string]any{
		{"ingredientId": "red_lentils", "amount": "250", "unit": "g"},
		{"ingredientId": ownIngredient, "amount": "200", "unit": "g"},
		{"name": "Curryblätter", "amount": "1", "unit": "bunch", "optional": true},
	}
	content["source"] = map[string]any{"name": "Beispiel", "url": "https://recipes.example.org/curry"}
	rr := c.do("POST", "/api/v1/households/"+hh+"/recipes", body, nil)
	if rr.Code != 201 {
		t.Fatalf("create recipe: %d %s", rr.Code, rr.Body)
	}
	return decodeJSON[Recipe](t, rr)
}

func ownIngredient(t *testing.T, c *client, hh, name string) string {
	t.Helper()
	rr := c.do("POST", "/api/v1/households/"+hh+"/ingredients", map[string]any{
		"name": map[string]string{"de": name}, "dimension": "mass", "category": "chilled",
	}, nil)
	if rr.Code != 201 {
		t.Fatalf("create ingredient: %d %s", rr.Code, rr.Body)
	}
	return decodeJSON[Ingredient](t, rr).Id
}

func TestRecipeSharing(t *testing.T) {
	clock := &testClock{t: time.Now().UTC()}
	e := newEnvAt(t, clock.now)
	_, a := e.owner("anna@example.org")
	e.join(a.ID, "ben@example.org", household.RoleMember)
	_, b := e.owner("carla@example.org")
	anna, ben, carla := e.signedIn("anna@example.org"), e.signedIn("ben@example.org"), e.signedIn("carla@example.org")
	seitanA := ownIngredient(t, anna, a.ID, "Seitan")
	seitanB := ownIngredient(t, carla, b.ID, "Seitan")
	r := sharedRecipe(t, anna, a.ID, seitanA)
	shares := "/api/v1/households/" + a.ID + "/recipes/" + r.Id + "/shares"

	// Sharing needs the export permission (owners and admins).
	if rr := ben.do("POST", shares, map[string]any{}, nil); rr.Code != 403 {
		t.Fatalf("member shares: %d", rr.Code)
	}
	if rr := anna.do("POST", shares, map[string]any{"expiresInDays": 31}, nil); rr.Code != 422 {
		t.Fatalf("too long: %d", rr.Code)
	}
	rr := anna.do("POST", shares, map[string]any{"expiresInDays": 7}, nil)
	if rr.Code != 201 {
		t.Fatalf("share: %d %s", rr.Code, rr.Body)
	}
	created := decodeJSON[RecipeShareCreated](t, rr)
	if !strings.HasPrefix(created.Token, "gms_") || !strings.HasSuffix(created.Url, "/share#"+created.Token) || created.Share.Version != 1 ||
		!created.Share.IncludeSource || created.Share.CreatedBy != "anna" || rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("created: %+v", created)
	}
	token := created.Token

	// Later changes in A do not change what is shared.
	changed := dalBody("Seitan-Curry mit Reis")
	changed["content"].(map[string]any)["ingredients"] = []map[string]any{{"ingredientId": "red_lentils", "amount": "300", "unit": "g"}}
	if rr := anna.do("PUT", "/api/v1/households/"+a.ID+"/recipes/"+r.Id, changed, map[string]string{"If-Match": `"v1"`}); rr.Code != 200 {
		t.Fatalf("update in A: %d %s", rr.Code, rr.Body)
	}

	if rr := e.client().do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": token}, nil); rr.Code != 401 {
		t.Fatalf("anonymous preview: %d", rr.Code)
	}
	if rr := carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": "gms_nonsense"}, nil); rr.Code != 410 ||
		problemType(t, rr) != ProblemRecipeShareInvalid {
		t.Fatalf("unknown token: %d", rr.Code)
	}
	rr = carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": token}, nil)
	if rr.Code != 200 {
		t.Fatalf("preview: %d %s", rr.Code, rr.Body)
	}
	pv := decodeJSON[RecipeSharePreview](t, rr)
	lines := pv.Content.Ingredients
	if pv.SharedBy != a.Name || pv.Content.Title != "Seitan-Curry" || len(lines) != 3 || lines[0].IngredientId == nil ||
		lines[1].IngredientId != nil || lines[1].Name != "Seitan" || pv.Content.Source == nil {
		t.Fatalf("preview: %+v", pv)
	}
	if len(pv.Targets) != 1 || pv.Targets[0].HouseholdId != b.ID || pv.Targets[0].Own || pv.Targets[0].ExistingCopyId != nil {
		t.Fatalf("targets: %+v", pv.Targets)
	}

	// Households of others are not targets; the sharing household is refused.
	if rr := carla.do("POST", "/api/v1/recipe-shares/accept", map[string]string{"token": token, "householdId": a.ID}, nil); rr.Code != 404 {
		t.Fatalf("foreign target: %d", rr.Code)
	}
	if rr := ben.do("POST", "/api/v1/recipe-shares/accept", map[string]string{"token": token, "householdId": a.ID}, nil); rr.Code != 409 {
		t.Fatalf("own household: %d", rr.Code)
	}

	rr = carla.do("POST", "/api/v1/recipe-shares/accept", map[string]string{"token": token, "householdId": b.ID}, nil)
	if rr.Code != 201 {
		t.Fatalf("accept: %d %s", rr.Code, rr.Body)
	}
	acc := decodeJSON[RecipeShareAccepted](t, rr)
	rr = carla.do("GET", "/api/v1/households/"+b.ID+"/recipes/"+acc.RecipeId, nil, nil)
	cp := decodeJSON[Recipe](t, rr)
	cl := cp.Content.Ingredients
	if cp.Origin != "shared" || cp.SharedBy == nil || *cp.SharedBy != a.Name || cp.Version != 1 || cp.VersionNote == nil ||
		*cp.VersionNote != "Shared by "+a.Name || cp.Content.Title != "Seitan-Curry" || cp.SourceUrl == nil {
		t.Fatalf("copy: %+v", cp)
	}
	// Built-ins stay, A's own ingredient is matched by name in B, the unmapped line stays unmapped.
	if *cl[0].IngredientId != "red_lentils" || cl[1].IngredientId == nil || *cl[1].IngredientId != seitanB || cl[2].IngredientId != nil {
		t.Fatalf("copy ingredients: %+v", cl)
	}
	// Single use: the link is gone for everyone once accepted.
	if rr := carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": token}, nil); rr.Code != 410 {
		t.Fatalf("preview of an accepted link: %d", rr.Code)
	}
	if rr := ben.do("POST", "/api/v1/recipe-shares/decline", map[string]string{"token": token}, nil); rr.Code != 410 {
		t.Fatalf("decline of an accepted link: %d", rr.Code)
	}
	// A new link to the same version does not give B a second copy; it stays open.
	// A new link shares the current version 2, of which B has no copy yet.
	second := decodeJSON[RecipeShareCreated](t, anna.do("POST", shares, map[string]any{}, nil))
	pv = decodeJSON[RecipeSharePreview](t, carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": second.Token}, nil))
	if pv.Content.Title != "Seitan-Curry mit Reis" || pv.Targets[0].ExistingCopyId != nil {
		t.Fatalf("new link shares the new version: %+v", pv)
	}

	// A sees the outcome, never who; B's log has the copy, A's does not.
	list := decodeJSON[RecipeShareList](t, anna.do("GET", shares, nil, nil))
	if len(list.Items) != 2 || list.Items[1].Status != "accepted" || list.Items[1].ClosedAt == nil || list.Items[0].Status != "open" {
		t.Fatalf("list: %+v", list)
	}
	if strings.Contains(anna.do("GET", shares, nil, nil).Body.String(), b.ID) {
		t.Fatal("the sharing household learns the target")
	}
	var n int
	_ = e.db.R.QueryRow(`SELECT count(*) FROM audit_events WHERE household_id = ? AND action = 'recipe.copied'`, b.ID).Scan(&n)
	var m int
	_ = e.db.R.QueryRow(`SELECT count(*) FROM audit_events WHERE household_id = ? AND action = 'recipe.copied'`, a.ID).Scan(&m)
	if n != 1 || m != 0 {
		t.Fatalf("audit: B %d, A %d", n, m)
	}

	// The copy survives the original; the link does not.
	if rr := anna.do("DELETE", "/api/v1/households/"+a.ID+"/recipes/"+r.Id, nil, nil); rr.Code != 204 {
		t.Fatalf("delete original: %d", rr.Code)
	}
	if rr := carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": token}, nil); rr.Code != 410 {
		t.Fatalf("preview after deletion: %d", rr.Code)
	}
	if rr := carla.do("GET", "/api/v1/households/"+b.ID+"/recipes/"+acc.RecipeId, nil, nil); rr.Code != 200 {
		t.Fatalf("copy after deletion of the original: %d", rr.Code)
	}
}

func TestRecipeShareSingleUseAndDecline(t *testing.T) {
	e := newEnv(t)
	_, a := e.owner("anna@example.org")
	_, b := e.owner("carla@example.org")
	anna, carla := e.signedIn("anna@example.org"), e.signedIn("carla@example.org")
	r := sharedRecipe(t, anna, a.ID, ownIngredient(t, anna, a.ID, "Seitan"))
	shares := "/api/v1/households/" + a.ID + "/recipes/" + r.Id + "/shares"

	// A refused target leaves the link open; a duplicate is refused.
	first := decodeJSON[RecipeShareCreated](t, anna.do("POST", shares, map[string]any{}, nil))
	if rr := anna.do("POST", "/api/v1/recipe-shares/accept", map[string]string{"token": first.Token, "householdId": a.ID}, nil); rr.Code != 409 {
		t.Fatalf("own household: %d", rr.Code)
	}
	if rr := carla.do("POST", "/api/v1/recipe-shares/accept", map[string]string{"token": first.Token, "householdId": b.ID}, nil); rr.Code != 201 {
		t.Fatalf("accept after a refused attempt: %d %s", rr.Code, rr.Body)
	}
	dup := decodeJSON[RecipeShareCreated](t, anna.do("POST", shares, map[string]any{}, nil))
	pv := decodeJSON[RecipeSharePreview](t, carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": dup.Token}, nil))
	if pv.Targets[0].ExistingCopyId == nil {
		t.Fatalf("existing copy not reported: %+v", pv.Targets)
	}
	if rr := carla.do("POST", "/api/v1/recipe-shares/accept", map[string]string{"token": dup.Token, "householdId": b.ID}, nil); rr.Code != 409 ||
		problemType(t, rr) != ProblemAlreadyCopied {
		t.Fatalf("second copy: %d %s", rr.Code, rr.Body)
	}

	// Declining ends the link at once, for everyone.
	if rr := e.client().do("POST", "/api/v1/recipe-shares/decline", map[string]string{"token": dup.Token}, nil); rr.Code != 401 {
		t.Fatalf("anonymous decline: %d", rr.Code)
	}
	if rr := carla.do("POST", "/api/v1/recipe-shares/decline", map[string]string{"token": dup.Token}, nil); rr.Code != 204 {
		t.Fatalf("decline: %d %s", rr.Code, rr.Body)
	}
	for _, path := range []string{"/api/v1/recipe-shares/preview", "/api/v1/recipe-shares/decline"} {
		if rr := carla.do("POST", path, map[string]string{"token": dup.Token}, nil); rr.Code != 410 {
			t.Fatalf("%s after decline: %d", path, rr.Code)
		}
	}
	if rr := carla.do("POST", "/api/v1/recipe-shares/accept", map[string]string{"token": dup.Token, "householdId": b.ID}, nil); rr.Code != 410 {
		t.Fatalf("accept after decline: %d", rr.Code)
	}
	list := decodeJSON[RecipeShareList](t, anna.do("GET", shares, nil, nil))
	if len(list.Items) != 2 || list.Items[0].Status != "declined" || list.Items[1].Status != "accepted" {
		t.Fatalf("statuses: %+v", list.Items)
	}
	// Used links cannot be revoked anymore.
	if rr := anna.do("DELETE", shares+"/"+dup.Share.Id, nil, nil); rr.Code != 404 {
		t.Fatalf("revoke a declined link: %d", rr.Code)
	}
	if strings.Contains(anna.do("GET", shares, nil, nil).Body.String(), "carla") {
		t.Fatal("the sharing household learns who declined")
	}
}

func TestRecipeShareRevokeExpiryAndSource(t *testing.T) {
	clock := &testClock{t: time.Now().UTC()}
	e := newEnvAt(t, clock.now)
	_, a := e.owner("anna@example.org")
	e.join(a.ID, "ben@example.org", household.RoleMember)
	_, b := e.owner("carla@example.org")
	anna, ben, carla := e.signedIn("anna@example.org"), e.signedIn("ben@example.org"), e.signedIn("carla@example.org")
	r := sharedRecipe(t, anna, a.ID, ownIngredient(t, anna, a.ID, "Hausgewürz"))
	shares := "/api/v1/households/" + a.ID + "/recipes/" + r.Id + "/shares"

	// Without the source URL.
	created := decodeJSON[RecipeShareCreated](t, anna.do("POST", shares, map[string]any{"includeSource": false}, nil))
	pv := decodeJSON[RecipeSharePreview](t, carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": created.Token}, nil))
	if pv.Content.Source != nil {
		t.Fatalf("source shared although excluded: %+v", pv.Content.Source)
	}
	rr := carla.do("POST", "/api/v1/recipe-shares/accept", map[string]string{"token": created.Token, "householdId": b.ID}, nil)
	acc := decodeJSON[RecipeShareAccepted](t, rr)
	cp := decodeJSON[Recipe](t, carla.do("GET", "/api/v1/households/"+b.ID+"/recipes/"+acc.RecipeId, nil, nil))
	if cp.SourceUrl != nil || cp.Content.Source != nil || cp.Content.Ingredients[1].IngredientId != nil {
		t.Fatalf("copy without source / unmatched own ingredient: %+v", cp)
	}

	// Members may not revoke others' invitations; owners may.
	created = decodeJSON[RecipeShareCreated](t, anna.do("POST", shares, map[string]any{}, nil))
	path := shares + "/" + created.Share.Id
	if rr := ben.do("DELETE", path, nil, nil); rr.Code != 403 {
		t.Fatalf("member revokes: %d", rr.Code)
	}
	if rr := carla.do("DELETE", path, nil, nil); rr.Code != 404 {
		t.Fatalf("outsider revokes: %d", rr.Code)
	}
	if rr := anna.do("DELETE", path, nil, nil); rr.Code != 204 {
		t.Fatalf("revoke: %d", rr.Code)
	}
	if rr := carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": created.Token}, nil); rr.Code != 410 {
		t.Fatalf("preview after revoke: %d", rr.Code)
	}
	list := decodeJSON[RecipeShareList](t, anna.do("GET", shares, nil, nil))
	if len(list.Items) != 2 || list.Items[0].Status != "revoked" || list.Items[0].ClosedAt == nil {
		t.Fatalf("revoked invitation in list: %+v", list)
	}

	// Invitations expire.
	created = decodeJSON[RecipeShareCreated](t, anna.do("POST", shares, map[string]any{"expiresInDays": 1}, nil))
	clock.set(clock.now().Add(25 * time.Hour))
	if rr := carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": created.Token}, nil); rr.Code != 410 {
		t.Fatalf("expired: %d", rr.Code)
	}

	// The household export lists invitations without tokens.
	rr = anna.do("GET", "/api/v1/households/"+a.ID+"/export", nil, nil)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"recipeShares"`) || strings.Contains(rr.Body.String(), "gms_") || strings.Contains(rr.Body.String(), "token") {
		t.Fatalf("export: %d", rr.Code)
	}
}

func TestRecipeSharePreviewProbingIsLimited(t *testing.T) {
	e := newEnv(t)
	e.owner("carla@example.org")
	carla := e.signedIn("carla@example.org")
	last := 0
	for range 25 {
		last = carla.do("POST", "/api/v1/recipe-shares/preview", map[string]string{"token": "gms_guess"}, nil).Code
	}
	if last != 429 {
		t.Fatalf("probing not limited: %d", last)
	}
}
