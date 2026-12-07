// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/netguard"
)

const recipePage = `<html><head><script type="application/ld+json">
{"@context":"https://schema.org","@type":"Recipe","name":"Tomatensuppe","recipeYield":"2 Portionen","totalTime":"PT25M",
 "recipeIngredient":["2 Dosen gehackte Tomaten","1 Zwiebel","2 EL Olivenöl","1 Bund Koriander","etwas Liebe"],
 "recipeInstructions":[{"@type":"HowToStep","text":"Zwiebel anschwitzen."},{"@type":"HowToStep","text":"Tomaten zugeben, 15 Minuten köcheln."}]}
</script></head></html>`

func recipeSite(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/suppe":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(recipePage))
		case "/blog":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><p>Kein Rezept</p></html>"))
		case "/huge":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(strings.Repeat("x", 3<<20)))
		case "/to-metadata":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestImportRecipeFromURL(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	path := "/api/v1/households/" + h.ID + "/recipes/import-url"
	site := recipeSite(t)

	if rr := c.do("POST", path, map[string]string{"url": site.URL + "/suppe"}, nil); rr.Code != 404 {
		t.Fatalf("disabled: %d", rr.Code)
	}

	// The default guard blocks the local test server, and the error does
	// not reveal the address.
	e.svc.ConfigureURLImport(config.URLImport{Enabled: true}, netguard.New(netguard.Options{AllowAnyPort: true}))
	rr := c.do("POST", path, map[string]string{"url": site.URL + "/suppe"}, nil)
	if rr.Code != 422 || problemType(t, rr) != ProblemImportFailed || strings.Contains(rr.Body.String(), "127.0.0.1") {
		t.Fatalf("loopback: %d %s", rr.Code, rr.Body)
	}
	byName := strings.Replace(site.URL, "127.0.0.1", "localhost", 1)
	if rr := c.do("POST", path, map[string]string{"url": byName + "/suppe"}, nil); rr.Code != 422 || strings.Contains(rr.Body.String(), "127.0.0.1") {
		t.Fatalf("loopback by name: %d %s", rr.Code, rr.Body)
	}

	// With the test network allowed, as an operator would for a LAN server.
	e.svc.ConfigureURLImport(config.URLImport{Enabled: true, Burst: 10, Interval: time.Minute}, netguard.New(netguard.Options{
		AllowAnyPort: true, Allowed: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
	}))
	rr = c.do("POST", path, map[string]string{"url": site.URL + "/suppe"}, nil)
	if rr.Code != 201 {
		t.Fatalf("import: %d %s", rr.Code, rr.Body)
	}
	res := decodeJSON[UrlImportResult](t, rr)
	r := res.Recipe
	if r.Origin != "url" || *r.SourceUrl != site.URL+"/suppe" || r.Content.Servings != 2 || r.Content.TotalMinutes != 25 || len(r.Content.Steps) != 2 {
		t.Fatalf("recipe: %+v", r)
	}
	if res.Remapped < 3 || *r.Content.Ingredients[0].IngredientId != "canned_tomatoes" || r.Content.Ingredients[0].Unit != "can" {
		t.Fatalf("mapping: %d %+v", res.Remapped, r.Content.Ingredients)
	}
	// "etwas Liebe" stays as text and is flagged for review.
	if r.Content.Ingredients[4].IngredientId != nil || r.Derived.Diets.Vegan != "unknown" {
		t.Fatalf("unmapped line: %+v", r.Content.Ingredients[4])
	}
	if rr := c.do("POST", path, map[string]string{"url": site.URL + "/suppe"}, nil); rr.Code != 409 {
		t.Fatalf("second import: %d", rr.Code)
	}

	for p, reason := range map[string]string{
		"/blog": "no recipe data", "/huge": "too large", "/to-metadata": "cannot be used", "/missing": "could not be loaded",
	} {
		rr := c.do("POST", path, map[string]string{"url": site.URL + p}, nil)
		if rr.Code != 422 || !strings.Contains(rr.Body.String(), reason) {
			t.Errorf("%s: %d %s", p, rr.Code, rr.Body)
		}
	}
	for _, u := range []string{"file:///etc/passwd", "ftp://example.org/x", ""} {
		if rr := c.do("POST", path, map[string]string{"url": u}, nil); rr.Code != 422 {
			t.Errorf("%q: %d", u, rr.Code)
		}
	}
	// Rate limit per household: 10 attempts, then wait.
	var last int
	for range 10 {
		last = c.do("POST", path, map[string]string{"url": site.URL + "/blog"}, nil).Code
	}
	if last != 429 {
		t.Fatalf("rate limit: %d", last)
	}
}
