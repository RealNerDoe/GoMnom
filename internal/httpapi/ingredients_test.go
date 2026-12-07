// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

func decodeJSON[T any](t *testing.T, rr *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %T: %v (%s)", v, err, rr.Body)
	}
	return v
}

func TestIngredientCatalog(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "ben@example.org", household.RoleMember)
	member := e.signedIn("ben@example.org")
	base := "/api/v1/households/" + h.ID + "/ingredients"

	rr := member.do("GET", base, nil, nil)
	if rr.Code != 200 {
		t.Fatalf("list: %d %s", rr.Code, rr.Body)
	}
	list := decodeJSON[IngredientList](t, rr)
	if len(list.Items) < 120 {
		t.Fatalf("catalog has %d items", len(list.Items))
	}

	// Built-ins are read-only.
	rr = member.do("PATCH", base+"/onion", map[string]any{"category": "other"}, map[string]string{"If-Match": `"v1"`})
	if rr.Code != 409 || problemType(t, rr) != ProblemReadOnly {
		t.Fatalf("patch built-in: %d %s", rr.Code, rr.Body)
	}
	if rr := member.do("DELETE", base+"/onion", nil, nil); rr.Code != 409 {
		t.Fatalf("delete built-in: %d", rr.Code)
	}

	// Plain members may add their own ingredients.
	rr = member.do("POST", base, map[string]any{
		"name": map[string]string{"de": "Seitan"}, "synonyms": []string{"Weizenfleisch"}, "dimension": "mass", "category": "chilled",
		"allergens": []string{"gluten"}, "excludesDiets": []string{"gluten_free"},
		"packages": []map[string]string{{"unit": "pack", "amount": "250", "contentUnit": "g"}},
	}, nil)
	if rr.Code != 201 || rr.Header().Get("ETag") != `"v1"` || !strings.HasSuffix(rr.Header().Get("Location"), "/ingredients/"+decodeJSON[Ingredient](t, rr).Id) {
		t.Fatalf("create: %d %v %s", rr.Code, rr.Header(), rr.Body)
	}
	seitan := decodeJSON[Ingredient](t, rr)
	if seitan.Builtin || seitan.Purchased != true || seitan.Synonyms[0] != "weizenfleisch" || seitan.Packages[0].Amount != "250" {
		t.Fatalf("created: %+v", seitan)
	}

	// Versioned updates.
	if rr := member.do("PATCH", base+"/"+seitan.Id, map[string]any{"gramsPerPiece": "100"}, nil); rr.Code != 428 {
		t.Fatalf("missing If-Match: %d", rr.Code)
	}
	if rr := member.do("PATCH", base+"/"+seitan.Id, map[string]any{"gramsPerPiece": "100"}, map[string]string{"If-Match": `"v7"`}); rr.Code != 412 {
		t.Fatalf("stale If-Match: %d", rr.Code)
	}
	rr = member.do("PATCH", base+"/"+seitan.Id, map[string]any{"gramsPerPiece": "0.5", "name": map[string]string{"de": "Seitan", "en": "Seitan"}},
		map[string]string{"If-Match": `"v1"`})
	if rr.Code != 200 || rr.Header().Get("ETag") != `"v2"` || *decodeJSON[Ingredient](t, rr).GramsPerPiece != "1/2" {
		t.Fatalf("update: %d %s", rr.Code, rr.Body)
	}
	rr = member.do("PATCH", base+"/"+seitan.Id, map[string]any{"gramsPerPiece": ""}, map[string]string{"If-Match": "*"})
	if rr.Code != 200 || decodeJSON[Ingredient](t, rr).GramsPerPiece != nil {
		t.Fatalf("clear factor: %d %s", rr.Code, rr.Body)
	}
	rr = member.do("PATCH", base+"/"+seitan.Id, map[string]any{"dimension": "weight", "densityGPerMl": "1e9"}, map[string]string{"If-Match": "*"})
	if rr.Code != 422 {
		t.Fatalf("invalid update: %d %s", rr.Code, rr.Body)
	}

	// Matching prefers the household's own ingredient and uses the unit.
	rr = member.do("POST", base+"/match", map[string]any{"items": []map[string]string{
		{"text": "Weizenfleisch"}, {"text": "rote Paprika", "unit": "piece"}, {"text": "paprika", "unit": "tsp"}, {"text": "Drachenfrucht-Sirup"},
	}}, nil)
	if rr.Code != 200 {
		t.Fatalf("match: %d %s", rr.Code, rr.Body)
	}
	res := decodeJSON[IngredientMatchResponse](t, rr).Results
	if len(res) != 4 || res[0].Candidates[0].Ingredient.Id != seitan.Id || !res[0].Confident ||
		res[1].Candidates[0].Ingredient.Id != "bell_pepper" || res[2].Candidates[0].Ingredient.Id != "paprika_powder" ||
		res[3].Confident {
		t.Fatalf("match results: %s", rr.Body)
	}
	if !strings.Contains(rr.Body.String(), `"candidates":[]`) {
		t.Fatalf("no candidates must be an empty array: %s", rr.Body)
	}
	if rr := member.do("POST", base+"/match", map[string]any{"items": []map[string]string{}}, nil); rr.Code != 422 {
		t.Fatalf("empty match: %d", rr.Code)
	}
	if rr := member.do("POST", base+"/match", map[string]any{"items": []map[string]string{{"text": "x", "unit": "cup"}}}, nil); rr.Code != 422 {
		t.Fatalf("unknown unit: %d", rr.Code)
	}

	// Another household does not see the ingredient.
	_, other := e.owner("cleo@example.org")
	cleo := e.signedIn("cleo@example.org")
	if rr := cleo.do("GET", "/api/v1/households/"+other.ID+"/ingredients/"+seitan.Id, nil, nil); rr.Code != 404 {
		t.Fatalf("foreign ingredient: %d", rr.Code)
	}

	if rr := member.do("DELETE", base+"/"+seitan.Id, nil, nil); rr.Code != 204 {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body)
	}
	if rr := member.do("GET", base+"/"+seitan.Id, nil, nil); rr.Code != 404 {
		t.Fatalf("deleted: %d", rr.Code)
	}
	if rr := member.do("GET", base+"/onion", nil, nil); rr.Code != 200 || rr.Header().Get("ETag") == "" {
		t.Fatalf("built-in: %d", rr.Code)
	}
}

func TestIngredientScopes(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	owner := e.signedIn("anna@example.org")
	base := "/api/v1/households/" + h.ID + "/ingredients"
	_, reader := createServiceAccount(t, owner, h.ID, map[string]any{"name": "Reader", "scopes": []string{"recipes:read"}})
	_, writer := createServiceAccount(t, owner, h.ID, map[string]any{"name": "Writer", "scopes": []string{"recipes:write"}})
	body := map[string]any{"name": map[string]string{"en": "Jackfruit"}, "dimension": "mass", "category": "canned"}

	r := e.bearer(reader.Token)
	if rr := r.do("GET", base, nil, nil); rr.Code != 200 {
		t.Fatalf("reader list: %d", rr.Code)
	}
	if rr := r.do("POST", base+"/match", map[string]any{"items": []map[string]string{{"text": "Zwiebel"}}}, nil); rr.Code != 200 {
		t.Fatalf("reader match: %d", rr.Code)
	}
	if rr := r.do("POST", base, body, nil); rr.Code != 403 || problemType(t, rr) != ProblemInsufficientScope {
		t.Fatalf("reader create: %d", rr.Code)
	}

	w := e.bearer(writer.Token)
	rr := w.do("POST", base, body, nil)
	if rr.Code != 201 {
		t.Fatalf("writer create: %d %s", rr.Code, rr.Body)
	}
	if rr := w.do("GET", base, nil, nil); rr.Code != 403 {
		t.Fatalf("writer without recipes:read lists: %d", rr.Code)
	}
	// The audit trail names the service account.
	rr = owner.do("GET", "/api/v1/households/"+h.ID+"/audit-events", nil, nil)
	if !strings.Contains(rr.Body.String(), `"ingredient.created"`) || !strings.Contains(rr.Body.String(), writer.ServiceAccount.Id) {
		t.Fatalf("audit: %s", rr.Body)
	}
}

// Idempotency keys are scoped per service account: agents of two
// households using the same key must not collide.
func TestIdempotencyKeysPerServiceAccount(t *testing.T) {
	e := newEnv(t)
	_, h1 := e.owner("anna@example.org")
	_, h2 := e.owner("bob@example.org")
	_, a1 := createServiceAccount(t, e.signedIn("anna@example.org"), h1.ID, map[string]any{"name": "A", "scopes": []string{"recipes:write"}})
	_, a2 := createServiceAccount(t, e.signedIn("bob@example.org"), h2.ID, map[string]any{"name": "B", "scopes": []string{"recipes:write"}})
	body := map[string]any{"name": map[string]string{"en": "Jackfruit"}, "dimension": "mass", "category": "canned"}
	key := map[string]string{"Idempotency-Key": "same-key"}
	r1 := e.bearer(a1.Token).do("POST", "/api/v1/households/"+h1.ID+"/ingredients", body, key)
	r2 := e.bearer(a2.Token).do("POST", "/api/v1/households/"+h2.ID+"/ingredients", body, key)
	if r1.Code != 201 || r2.Code != 201 || r2.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("second agent got %d (replayed %q): %s", r2.Code, r2.Header().Get("Idempotent-Replayed"), r2.Body)
	}
	if decodeJSON[Ingredient](t, r1).Id == decodeJSON[Ingredient](t, r2).Id {
		t.Fatal("second agent received the first agent's ingredient")
	}
	// A retry by the same agent replays.
	if rr := e.bearer(a1.Token).do("POST", "/api/v1/households/"+h1.ID+"/ingredients", body, key); rr.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("retry not replayed: %d", rr.Code)
	}
}
