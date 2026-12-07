// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

func TestDietThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "ben@example.org", household.RoleMember)
	ben := e.signedIn("ben@example.org")

	d := decodeJSON[Diet](t, ben.do("GET", "/api/v1/me/diet", nil, nil))
	if len(d.Allergens) != 0 || len(d.ExcludedIngredients) != 0 {
		t.Fatalf("empty: %+v", d)
	}
	if rr := ben.do("PUT", "/api/v1/me/diet", map[string]any{"allergens": []string{}, "excludedIngredients": []string{"nope"}}, nil); rr.Code != 422 {
		t.Fatalf("unknown ingredient: %d %s", rr.Code, rr.Body)
	}
	rr := ben.do("PUT", "/api/v1/me/diet", map[string]any{"allergens": []string{"celery"}, "excludedIngredients": []string{"apple"}}, nil)
	d = decodeJSON[Diet](t, rr)
	if rr.Code != 200 || len(d.Allergens) != 1 || d.Allergens[0] != "celery" || len(d.ExcludedIngredients) != 1 ||
		d.ExcludedIngredients[0].Id != "apple" || d.ExcludedIngredients[0].Name.De == nil {
		t.Fatalf("saved: %d %s", rr.Code, rr.Body)
	}
	// Others never see them; the member list shows allergens only to oneself.
	anna := e.signedIn("anna@example.org")
	if body := anna.do("GET", "/api/v1/households/"+h.ID+"/members", nil, nil).Body.String(); containsAny(body, "celery", "apple") {
		t.Fatalf("member list leaks the diet: %s", body)
	}
}
