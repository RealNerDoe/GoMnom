// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

func dalBody(title string) map[string]any {
	return map[string]any{
		"note": "first draft",
		"content": map[string]any{
			"title": title, "servings": 4, "activeMinutes": 15, "totalMinutes": 35, "tags": []string{"Indisch", "schnell"},
			"batchSuitable": true, "shelfLifeDays": 2,
			"ingredients": []map[string]any{
				{"ingredientId": "red_lentils", "amount": "250", "unit": "g"},
				{"ingredientId": "onion", "amount": "1", "unit": "piece", "note": "gewürfelt"},
				{"ingredientId": "coconut_milk", "amount": "1", "unit": "can"},
				{"ingredientId": "garam_masala", "amount": "1 ½", "unit": "tsp"},
				{"name": "Curryblätter", "amount": "1", "unit": "bunch", "optional": true},
			},
			"steps": []map[string]any{
				{"text": "Zwiebel andünsten.", "device": map[string]any{"kind": "stove", "mode": "medium", "seconds": 300}},
				{"text": "Linsen und Kokosmilch zugeben, 20 Minuten köcheln."},
			},
		},
	}
}

func TestRecipeLifecycle(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "ben@example.org", household.RoleMember)
	ben := e.signedIn("ben@example.org")
	base := "/api/v1/households/" + h.ID + "/recipes"

	rr := ben.do("POST", base, dalBody("Rote-Linsen-Dal"), map[string]string{"Idempotency-Key": "dal-1"})
	if rr.Code != 201 || rr.Header().Get("ETag") != `"v1"` {
		t.Fatalf("create: %d %s", rr.Code, rr.Body)
	}
	dal := decodeJSON[Recipe](t, rr)
	if dal.Origin != "manual" || dal.Version != 1 || dal.Content.Ingredients[3].Amount == nil || *dal.Content.Ingredients[3].Amount != "3/2" ||
		dal.Content.Ingredients[0].Name != "Rote Linsen" || (*dal.Content.Devices)[0] != "stove" || *dal.VersionNote != "first draft" {
		t.Fatalf("created: %+v", dal)
	}
	// The unmapped line is kept and reported, and it makes diets unknown.
	if len(dal.Derived.Issues) != 1 || dal.Derived.Issues[0].Field != "/ingredients/4" || dal.Derived.Issues[0].Code != "unmapped" ||
		dal.Derived.Diets.Vegan != "unknown" {
		t.Fatalf("derived: %+v", dal.Derived)
	}
	// Retried creation with the same key does not duplicate.
	if rr := ben.do("POST", base, dalBody("Rote-Linsen-Dal"), map[string]string{"Idempotency-Key": "dal-1"}); rr.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("retry: %d", rr.Code)
	}

	// A change creates version 2; version 1 stays as it was.
	body := dalBody("Rote-Linsen-Dal")
	content := body["content"].(map[string]any)
	content["ingredients"] = content["ingredients"].([]map[string]any)[:4]
	content["servings"] = 2
	body["note"] = "ohne Curryblätter"
	if rr := ben.do("PUT", base+"/"+dal.Id, body, nil); rr.Code != 428 {
		t.Fatalf("missing If-Match: %d", rr.Code)
	}
	rr = ben.do("PUT", base+"/"+dal.Id, body, map[string]string{"If-Match": `"v1"`})
	if rr.Code != 200 || rr.Header().Get("ETag") != `"v2"` {
		t.Fatalf("update: %d %s", rr.Code, rr.Body)
	}
	v2 := decodeJSON[Recipe](t, rr)
	if v2.CurrentVersion != 2 || v2.Derived.Diets.Vegan != "yes" || len(v2.Derived.Issues) != 0 {
		t.Fatalf("v2: %+v", v2)
	}
	if rr := ben.do("PUT", base+"/"+dal.Id, body, map[string]string{"If-Match": `"v1"`}); rr.Code != 412 {
		t.Fatalf("stale If-Match: %d", rr.Code)
	}
	// Saving identical content creates no version.
	if rr := ben.do("PUT", base+"/"+dal.Id, body, map[string]string{"If-Match": `"v2"`}); rr.Code != 200 || rr.Header().Get("ETag") != `"v2"` {
		t.Fatalf("no-op update: %d %v", rr.Code, rr.Header())
	}
	rr = ben.do("GET", base+"/"+dal.Id+"/versions/1", nil, nil)
	if old := decodeJSON[Recipe](t, rr); rr.Code != 200 || old.Version != 1 || old.CurrentVersion != 2 || len(old.Content.Ingredients) != 5 || old.Content.Servings != 4 {
		t.Fatalf("version 1: %d %+v", rr.Code, old)
	}
	if rr := ben.do("GET", base+"/"+dal.Id+"/versions/3", nil, nil); rr.Code != 404 {
		t.Fatalf("unknown version: %d", rr.Code)
	}
	rr = ben.do("GET", base+"/"+dal.Id+"/versions", nil, nil)
	if vs := decodeJSON[RecipeVersionList](t, rr).Items; len(vs) != 2 || vs[0].Version != 2 || vs[0].Note != "ohne Curryblätter" || *vs[1].CreatedByUserId == "" {
		t.Fatalf("versions: %s", rr.Body)
	}
	// The database refuses to change a stored version.
	if _, err := e.db.W.ExecContext(context.Background(), `UPDATE recipe_versions SET note = 'x' WHERE recipe_id = ?`, dal.Id); err == nil ||
		!strings.Contains(err.Error(), "immutable") {
		t.Fatalf("version update not refused: %v", err)
	}

	// Scaling is exact.
	rr = ben.do("GET", base+"/"+dal.Id+"?servings=3", nil, nil)
	scaled := decodeJSON[Recipe](t, rr)
	if rr.Code != 200 || scaled.Content.Servings != 3 || *scaled.ScaledFrom != 2 || *scaled.Content.Ingredients[0].Amount != "375" ||
		*scaled.Content.Ingredients[3].Amount != "9/4" {
		t.Fatalf("scaled: %d %s", rr.Code, rr.Body)
	}

	// Favorites are personal.
	if rr := ben.do("PUT", base+"/"+dal.Id+"/favorite", nil, nil); rr.Code != 204 {
		t.Fatalf("favorite: %d", rr.Code)
	}
	anna := e.signedIn("anna@example.org")
	if r := decodeJSON[Recipe](t, anna.do("GET", base+"/"+dal.Id, nil, nil)); r.Favorite {
		t.Fatal("favorite leaked to another member")
	}
	if items := decodeJSON[RecipeSummaryList](t, ben.do("GET", base+"?favorites=true", nil, nil)).Items; len(items) != 1 || !items[0].Favorite {
		t.Fatalf("favorites filter: %+v", items)
	}
	// Recurring favorites.
	if rr := anna.do("PUT", base+"/"+dal.Id+"/recurrence", map[string]int{"everyWeeks": 3}, nil); rr.Code != 204 {
		t.Fatalf("recurrence: %d %s", rr.Code, rr.Body)
	}
	if rr := anna.do("PUT", base+"/"+dal.Id+"/recurrence", map[string]int{"everyWeeks": 60}, nil); rr.Code != 422 {
		t.Fatalf("recurrence out of range: %d", rr.Code)
	}
	if r := decodeJSON[Recipe](t, ben.do("GET", base+"/"+dal.Id, nil, nil)); r.EveryWeeks == nil || *r.EveryWeeks != 3 {
		t.Fatalf("recurrence not shown: %+v", r.EveryWeeks)
	}

	// Kept out of the votes (a recipe to look up): any member, no version.
	if r := decodeJSON[Recipe](t, ben.do("GET", base+"/"+dal.Id, nil, nil)); !r.InVotes {
		t.Fatal("a new recipe is kept out of votes")
	}
	if rr := ben.do("PUT", base+"/"+dal.Id+"/vote-exclusion", nil, nil); rr.Code != 204 {
		t.Fatalf("keep out: %d %s", rr.Code, rr.Body)
	}
	kept := decodeJSON[Recipe](t, ben.do("GET", base+"/"+dal.Id, nil, nil))
	if kept.InVotes || kept.EveryWeeks == nil {
		t.Fatalf("kept out: %v, rule %v", kept.InVotes, kept.EveryWeeks)
	}
	if rr := anna.do("PUT", base+"/"+dal.Id+"/recurrence", map[string]int{"everyWeeks": 2}, nil); rr.Code != 422 {
		t.Fatalf("recurrence while kept out: %d", rr.Code)
	}
	if items := decodeJSON[RecipeSummaryList](t, ben.do("GET", base+"?inVotes=false", nil, nil)).Items; len(items) != 1 || items[0].InVotes {
		t.Fatalf("inVotes filter: %+v", items)
	}
	exp := decodeJSON[RecipeExport](t, ben.do("GET", "/api/v1/households/"+h.ID+"/recipes/export", nil, nil))
	for _, r := range exp.Recipes {
		if (r.Content.Title == kept.Content.Title) != (r.InVotes != nil && !*r.InVotes) {
			t.Fatalf("export mark of %q: %v", r.Content.Title, r.InVotes)
		}
	}
	if rr := anna.do("DELETE", base+"/"+dal.Id+"/vote-exclusion", nil, nil); rr.Code != 204 {
		t.Fatalf("let in: %d", rr.Code)
	}
	if r := decodeJSON[Recipe](t, ben.do("GET", base+"/"+dal.Id, nil, nil)); !r.InVotes || r.CurrentVersion != kept.CurrentVersion {
		t.Fatalf("let in: %v, version %d", r.InVotes, r.CurrentVersion)
	}

	// Ingredients used by a recipe cannot be deleted.
	rr = ben.do("POST", "/api/v1/households/"+h.ID+"/ingredients", map[string]any{"name": map[string]string{"de": "Seitan"}, "dimension": "mass", "category": "chilled"}, nil)
	seitan := decodeJSON[Ingredient](t, rr)
	body = dalBody("Seitan-Gulasch")
	body["content"].(map[string]any)["ingredients"] = []map[string]any{{"ingredientId": seitan.Id, "amount": "200", "unit": "g"}}
	rr = ben.do("POST", base, body, nil)
	gulasch := decodeJSON[Recipe](t, rr)
	if rr := ben.do("DELETE", "/api/v1/households/"+h.ID+"/ingredients/"+seitan.Id, nil, nil); rr.Code != 409 || problemType(t, rr) != ProblemInUse {
		t.Fatalf("delete used ingredient: %d", rr.Code)
	}

	// Members do not delete recipes, not even their own (ADR 0011); owners and admins do.
	if rr := ben.do("DELETE", base+"/"+gulasch.Id, nil, nil); rr.Code != 403 {
		t.Fatalf("member deleting a recipe: %d", rr.Code)
	}
	// Deleting removes the recipe from the archive.
	if rr := anna.do("DELETE", base+"/"+gulasch.Id, nil, nil); rr.Code != 204 {
		t.Fatalf("delete: %d", rr.Code)
	}
	if rr := ben.do("GET", base+"/"+gulasch.Id, nil, nil); rr.Code != 404 {
		t.Fatalf("deleted recipe: %d", rr.Code)
	}
	if rr := ben.do("DELETE", "/api/v1/households/"+h.ID+"/ingredients/"+seitan.Id, nil, nil); rr.Code != 204 {
		t.Fatalf("ingredient of a deleted recipe: %d", rr.Code)
	}
}

func TestRecipeValidation(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	body := dalBody("")
	content := body["content"].(map[string]any)
	content["ingredients"] = []map[string]any{{"ingredientId": "unicorn", "amount": "1", "unit": "piece"}, {"name": "Mehl", "amount": "viel", "unit": "g"}}
	content["steps"] = []map[string]any{{"text": "Mixen", "device": map[string]any{"kind": "thermomix", "temperatureC": 100, "speed": "9", "seconds": 60}}}
	rr := c.do("POST", "/api/v1/households/"+h.ID+"/recipes", body, nil)
	if rr.Code != 422 {
		t.Fatalf("invalid recipe: %d %s", rr.Code, rr.Body)
	}
	for _, f := range []string{"/title", "/ingredients/0/ingredientId", "/ingredients/1/amount", "/steps/0/device/speed"} {
		if !strings.Contains(rr.Body.String(), `"field":"`+f+`"`) {
			t.Errorf("no error for %s: %s", f, rr.Body)
		}
	}
}

func TestRecipeSearchAndPaging(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	base := "/api/v1/households/" + h.ID + "/recipes"
	for _, title := range []string{"Ölkuchen", "Apfelstrudel", "Zucchini-Puffer", "Kürbissuppe", "Linsensuppe"} {
		body := dalBody(title)
		if strings.HasSuffix(title, "suppe") {
			body["content"].(map[string]any)["tags"] = []string{"suppe", "winter"}
		}
		if rr := c.do("POST", base, body, nil); rr.Code != 201 {
			t.Fatalf("create %s: %d %s", title, rr.Code, rr.Body)
		}
	}
	titles := func(path string) string {
		t.Helper()
		rr := c.do("GET", path, nil, nil)
		if rr.Code != 200 {
			t.Fatalf("%s: %d %s", path, rr.Code, rr.Body)
		}
		var out []string
		for _, it := range decodeJSON[RecipeSummaryList](t, rr).Items {
			out = append(out, it.Title)
		}
		return strings.Join(out, ",")
	}
	// Sorting folds umlauts; search ignores accents and matches prefixes.
	if got := titles(base); got != "Apfelstrudel,Kürbissuppe,Linsensuppe,Ölkuchen,Zucchini-Puffer" {
		t.Fatalf("order: %s", got)
	}
	if got := titles(base + "?q=" + url.QueryEscape("kurbis")); got != "Kürbissuppe" {
		t.Fatalf("accent-insensitive search: %s", got)
	}
	if got := titles(base + "?q=" + url.QueryEscape("rote lins")); got != "Apfelstrudel,Kürbissuppe,Linsensuppe,Ölkuchen,Zucchini-Puffer" {
		t.Fatalf("ingredient search: %s", got)
	}
	if got := titles(base + "?q=" + url.QueryEscape(`") OR *`)); got != "" {
		t.Fatalf("FTS syntax must not leak: %s", got)
	}
	if got := titles(base + "?tag=suppe&tag=winter"); got != "Kürbissuppe,Linsensuppe" {
		t.Fatalf("tag filter: %s", got)
	}
	if got := titles(base + "?maxTotalMinutes=10"); got != "" {
		t.Fatalf("time filter: %s", got)
	}
	if got := titles(base + "?device=stove&batch=true"); !strings.Contains(got, "Apfelstrudel") {
		t.Fatalf("device filter: %s", got)
	}

	// Pages follow the same order without gaps.
	var all []string
	path := base + "?limit=2"
	for i := 0; i < 5 && path != ""; i++ {
		page := decodeJSON[RecipeSummaryList](t, c.do("GET", path, nil, nil))
		for _, it := range page.Items {
			all = append(all, it.Title)
		}
		path = ""
		if page.NextCursor != nil {
			path = base + "?limit=2&cursor=" + url.QueryEscape(*page.NextCursor)
		}
	}
	if strings.Join(all, ",") != "Apfelstrudel,Kürbissuppe,Linsensuppe,Ölkuchen,Zucchini-Puffer" {
		t.Fatalf("paging: %v", all)
	}

	rr := c.do("GET", base+"/tags", nil, nil)
	if !strings.Contains(rr.Body.String(), `{"count":2,"tag":"suppe"}`) || !strings.Contains(rr.Body.String(), `{"count":3,"tag":"indisch"}`) {
		t.Fatalf("tags: %s", rr.Body)
	}
}

func TestRecipeScopes(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	owner := e.signedIn("anna@example.org")
	base := "/api/v1/households/" + h.ID + "/recipes"
	_, rw := createServiceAccount(t, owner, h.ID, map[string]any{"name": "Agent", "scopes": []string{"recipes:read", "recipes:write"}})
	_, ro := createServiceAccount(t, owner, h.ID, map[string]any{"name": "Reader", "scopes": []string{"recipes:read"}})
	agent := e.bearer(rw.Token)

	rr := agent.do("POST", base, dalBody("Agenten-Dal"), nil)
	if rr.Code != 201 {
		t.Fatalf("agent create: %d %s", rr.Code, rr.Body)
	}
	r := decodeJSON[Recipe](t, rr)
	if r.Origin != "agent" {
		t.Fatalf("origin %s", r.Origin)
	}
	vs := decodeJSON[RecipeVersionList](t, agent.do("GET", base+"/"+r.Id+"/versions", nil, nil)).Items
	if len(vs) != 1 || vs[0].CreatedByServiceAccountId == nil || *vs[0].CreatedByServiceAccountId != rw.ServiceAccount.Id || vs[0].CreatedByUserId != nil {
		t.Fatalf("version author: %+v", vs)
	}
	reader := e.bearer(ro.Token)
	if rr := reader.do("GET", base+"/"+r.Id, nil, nil); rr.Code != 200 {
		t.Fatalf("reader get: %d", rr.Code)
	}
	for _, op := range []struct{ method, path string }{
		{"POST", base}, {"PUT", base + "/" + r.Id}, {"DELETE", base + "/" + r.Id},
	} {
		var body any
		if op.method != "DELETE" {
			body = dalBody("x")
		}
		if rr := reader.do(op.method, op.path, body, map[string]string{"If-Match": "*"}); rr.Code != 403 {
			t.Errorf("reader %s %s: %d", op.method, op.path, rr.Code)
		}
	}
	// Favorites and recurrence belong to people.
	for _, op := range []struct{ method, path string }{
		{"PUT", base + "/" + r.Id + "/favorite"}, {"PUT", base + "/" + r.Id + "/recurrence"},
	} {
		if rr := agent.do(op.method, op.path, map[string]int{"everyWeeks": 2}, nil); rr.Code != 403 {
			t.Errorf("agent %s %s: %d", op.method, op.path, rr.Code)
		}
	}
	if rr := agent.do("GET", base+"?favorites=true", nil, nil); rr.Code != 422 {
		t.Fatalf("agent favorites filter: %d", rr.Code)
	}
}

func TestDeleteHouseholdCleansSearchIndex(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	for i := range 3 {
		if rr := c.do("POST", "/api/v1/households/"+h.ID+"/recipes", dalBody(fmt.Sprintf("Dal %d", i)), nil); rr.Code != 201 {
			t.Fatal(rr.Body)
		}
	}
	if rr := c.do("DELETE", "/api/v1/households/"+h.ID, nil, nil); rr.Code != 204 {
		t.Fatalf("delete household: %d %s", rr.Code, rr.Body)
	}
	var n int
	if err := e.db.R.QueryRowContext(context.Background(), `SELECT count(*) FROM recipe_search`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("search rows left: %d %v", n, err)
	}
}

func TestStarterImportExport(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "ben@example.org", household.RoleMember)
	anna := e.signedIn("anna@example.org")
	base := "/api/v1/households/" + h.ID + "/recipes"

	if rr := e.signedIn("ben@example.org").do("POST", base+"/starter", nil, nil); rr.Code != 403 {
		t.Fatalf("member adds starters: %d", rr.Code)
	}
	rr := anna.do("POST", base+"/starter", nil, nil)
	if rr.Code != 200 || decodeJSON[StarterResult](t, rr).Created < 25 {
		t.Fatalf("starters: %d %s", rr.Code, rr.Body)
	}
	created := decodeJSON[StarterResult](t, rr).Created
	if res := decodeJSON[StarterResult](t, anna.do("POST", base+"/starter", nil, nil)); res.Created != 0 || res.Skipped != created {
		t.Fatalf("second run: %+v", res)
	}

	rr = anna.do("GET", base+"/export", nil, nil)
	export := decodeJSON[RecipeExport](t, rr)
	if rr.Code != 200 || export.Format != GomnomRecipes || len(export.Recipes) != created {
		t.Fatalf("export: %d %d", rr.Code, len(export.Recipes))
	}

	// Import into another household: built-in IDs carry over, unknown IDs
	// are dropped and matched by name where unambiguous.
	_, other := e.owner("cleo@example.org")
	cleo := e.signedIn("cleo@example.org")
	first := export.Recipes[0].Content
	first.Ingredients[0].IngredientId = ptr("foreign-ingredient-id")
	first.Ingredients[0].Name = "Zwiebeln"
	first.Ingredients[0].Unit = "piece"
	extra := dalBody("Import mit Text")["content"]
	body := map[string]any{"format": "gomnom.recipes", "version": 1, "recipes": []any{map[string]any{"content": first}, map[string]any{"content": extra}}}
	rr = cleo.do("POST", "/api/v1/households/"+other.ID+"/recipes/import", body, nil)
	if rr.Code != 201 {
		t.Fatalf("import: %d %s", rr.Code, rr.Body)
	}
	res := decodeJSON[ImportResult](t, rr)
	if len(res.Items) != 2 || res.Remapped < 1 {
		t.Fatalf("import result: %+v", res)
	}
	imported := decodeJSON[Recipe](t, cleo.do("GET", "/api/v1/households/"+other.ID+"/recipes/"+res.Items[0].Id, nil, nil))
	if imported.Origin != "import" || *imported.Content.Ingredients[0].IngredientId != "onion" {
		t.Fatalf("imported: %+v", imported.Content.Ingredients[0])
	}

	// All or nothing, with errors pointing into the request.
	bad := map[string]any{"format": "gomnom.recipes", "version": 1, "recipes": []any{
		map[string]any{"content": extra}, map[string]any{"content": map[string]any{"title": "", "servings": 1}},
	}}
	rr = cleo.do("POST", "/api/v1/households/"+other.ID+"/recipes/import", bad, nil)
	if rr.Code != 422 || !strings.Contains(rr.Body.String(), `"/recipes/1/content/title"`) {
		t.Fatalf("bad import: %d %s", rr.Code, rr.Body)
	}
	if n := len(decodeJSON[RecipeSummaryList](t, cleo.do("GET", "/api/v1/households/"+other.ID+"/recipes", nil, nil)).Items); n != 2 {
		t.Fatalf("partial import stored: %d recipes", n)
	}
	if rr := cleo.do("POST", "/api/v1/households/"+other.ID+"/recipes/import", map[string]any{"format": "other", "version": 1, "recipes": []any{}}, nil); rr.Code != 422 {
		t.Fatalf("unknown format: %d", rr.Code)
	}
}

func ptr[T any](v T) *T { return &v }

func TestBodyLimit(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	big := `{"name":{"de":"` + strings.Repeat("x", 2<<20) + `"},"dimension":"mass","category":"other"}`
	if rr := c.do("POST", "/api/v1/households/"+h.ID+"/ingredients", big, nil); rr.Code != 413 {
		t.Fatalf("2 MiB body: %d", rr.Code)
	}
	// Imports may be larger; this one fails validation, not the limit.
	imp := `{"format":"gomnom.recipes","version":1,"recipes":[{"content":{"title":"` + strings.Repeat("x", 2<<20) + `","servings":1}}]}`
	if rr := c.do("POST", "/api/v1/households/"+h.ID+"/recipes/import", imp, nil); rr.Code != 422 {
		t.Fatalf("2 MiB import: %d", rr.Code)
	}
}
