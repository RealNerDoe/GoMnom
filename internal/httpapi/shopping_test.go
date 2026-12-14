// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

// publishedWeek runs the vote of 2026-W51 through the API to a plan.
func publishedWeek(t *testing.T) (*env, string, *client, *client) {
	t.Helper()
	return publishedWeekIn(t, newEnvAt)
}

// publishedWeekIn is publishedWeek in an environment made by mk.
func publishedWeekIn(t *testing.T, mk func(*testing.T, func() time.Time) *env) (*env, string, *client, *client) {
	t.Helper()
	berlin, _ := time.LoadLocation("Europe/Berlin")
	clock := &testClock{t: time.Date(2026, 12, 6, 10, 0, 0, 0, berlin)}
	e := mk(t, clock.now)
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "ben@example.org", household.RoleMember)
	if _, err := e.svc.SeedRecipesAsOperator(context.Background(), h.ID); err != nil {
		t.Fatal(err)
	}
	anna, ben := e.signedIn("anna@example.org"), e.signedIn("ben@example.org")
	base := "/api/v1/households/" + h.ID + "/cycles"
	c := decodeJSON[Cycle](t, anna.do("GET", base+"/current", nil, nil))
	votes := map[string]string{}
	for _, p := range c.Proposals {
		votes[p.Id] = "like"
	}
	for _, u := range []*client{anna, ben} {
		if rr := u.do("PUT", base+"/2026-W51/votes", map[string]any{"votes": votes}, nil); rr.Code != 200 {
			t.Fatalf("vote: %d %s", rr.Code, rr.Body)
		}
		if rr := u.do("PUT", base+"/2026-W51/submitted", map[string]bool{"done": true}, nil); rr.Code != 200 {
			t.Fatalf("submit: %d", rr.Code)
		}
	}
	if _, err := e.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	return e, h.ID, anna, ben
}

func TestShoppingThroughTheAPI(t *testing.T) {
	e, hh, anna, ben := publishedWeek(t)
	base := "/api/v1/households/" + hh + "/shopping/2026-W51"

	rr := ben.do("GET", base, nil, nil)
	list := decodeJSON[ShoppingList](t, rr)
	if rr.Code != 200 || list.PlanVersion != 1 || len(list.Items) == 0 || rr.Header().Get("ETag") != ETag(list.Version) {
		t.Fatalf("list: %d %s", rr.Code, rr.Body)
	}
	var item ShoppingItem
	for _, it := range list.Items {
		if it.Buy != nil && it.Unit != nil && *it.Unit == "g" {
			item = it
			break
		}
	}
	if item.Id == "" || item.Need == nil || item.ToBuy == nil {
		t.Fatalf("no item in grams with need and buy: %+v", list.Items[0])
	}

	// Checking needs no version.
	rr = anna.do("PATCH", "/api/v1/households/"+hh+"/shopping-items/"+item.Id, map[string]any{"checked": true}, nil)
	if got := decodeJSON[ShoppingItem](t, rr); rr.Code != 200 || !got.Checked || got.CheckedBy == nil {
		t.Fatalf("check: %d %s", rr.Code, rr.Body)
	}

	// Manual items: parallel edits answer 412, not a silent overwrite.
	rr = anna.do("POST", base+"/items", map[string]any{"name": "Kerzen", "amount": "2"}, nil)
	manual := decodeJSON[ShoppingItem](t, rr)
	if rr.Code != 201 || !manual.Manual || manual.Category != "other" {
		t.Fatalf("add: %d %s", rr.Code, rr.Body)
	}
	itemURL := "/api/v1/households/" + hh + "/shopping-items/" + manual.Id
	if rr := anna.do("PATCH", itemURL, map[string]any{"amount": "3"}, map[string]string{"If-Match": ETag(manual.Version)}); rr.Code != 200 {
		t.Fatalf("edit: %d %s", rr.Code, rr.Body)
	}
	if rr := ben.do("PATCH", itemURL, map[string]any{"amount": "4"}, map[string]string{"If-Match": ETag(manual.Version)}); rr.Code != 412 {
		t.Fatalf("stale edit: %d %s", rr.Code, rr.Body)
	}
	if rr := ben.do("PATCH", itemURL, map[string]any{"amount": "4"}, nil); rr.Code != 428 {
		t.Fatalf("edit without If-Match: %d %s", rr.Code, rr.Body)
	}

	// Offline operations come back one by one.
	rr = ben.do("POST", base+"/ops", map[string]any{"ops": []map[string]any{
		{"id": "a", "kind": "uncheck", "itemId": item.Id},
		{"id": "b", "kind": "set_amount", "itemId": manual.Id, "version": manual.Version, "amount": "5"},
	}}, nil)
	res := decodeJSON[ShoppingOpResults](t, rr)
	if rr.Code != 200 || len(res.Results) != 2 || res.Results[0].Status != "applied" || res.Results[1].Status != "conflict" ||
		res.Results[1].Item == nil || *res.Results[1].Item.Amount != "3" {
		t.Fatalf("ops: %d %s", rr.Code, rr.Body)
	}

	// Text export.
	rr = anna.do("GET", base+"/text?lang=de", nil, nil)
	if rr.Code != 200 || !strings.HasPrefix(rr.Header().Get("Content-Type"), "text/plain") || !strings.Contains(rr.Body.String(), "- Kerzen: 3\n") {
		t.Fatalf("text: %d %s", rr.Code, rr.Body)
	}

	// Pantry: stock above the need leaves nothing to buy.
	pantry := "/api/v1/households/" + hh + "/pantry/" + *item.IngredientId + "/g"
	if rr := anna.do("PUT", pantry, map[string]any{"amount": "100000", "minAmount": ""}, nil); rr.Code != 200 {
		t.Fatalf("pantry: %d %s", rr.Code, rr.Body)
	}
	for _, it := range decodeJSON[ShoppingList](t, anna.do("GET", base, nil, nil)).Items {
		if it.Id == item.Id && (it.ToBuy == nil || *it.ToBuy != "0") {
			t.Fatalf("with stock: %+v", it)
		}
	}
	if pl := decodeJSON[PantryList](t, ben.do("GET", "/api/v1/households/"+hh+"/pantry", nil, nil)); len(pl.Items) != 1 || pl.Items[0].Amount != "100000" {
		t.Fatalf("pantry list: %+v", pl)
	}

	// Cooked counts once.
	cooked := "/api/v1/households/" + hh + "/plans/2026-W51/cookings/0/cooked"
	if rr := anna.do("POST", cooked, nil, nil); rr.Code != 204 {
		t.Fatalf("cooked: %d %s", rr.Code, rr.Body)
	}
	if rr := anna.do("POST", cooked, nil, nil); rr.Code != 409 {
		t.Fatalf("cooked twice: %d %s", rr.Code, rr.Body)
	}

	// Tokens need shopping:read.
	_, cal := createServiceAccount(t, anna, hh, map[string]any{"name": "Kalender", "scopes": []string{"calendar:read"}})
	if rr := e.bearer(cal.Token).do("GET", base, nil, nil); rr.Code != 403 {
		t.Fatalf("calendar token: %d", rr.Code)
	}
	_, shop := createServiceAccount(t, anna, hh, map[string]any{"name": "Display", "scopes": []string{"shopping:read"}})
	if rr := e.bearer(shop.Token).do("GET", base+"/text", nil, nil); rr.Code != 200 {
		t.Fatalf("shopping token: %d %s", rr.Code, rr.Body)
	}
}

func TestShoppingEventsStream(t *testing.T) {
	e, hh, anna, ben := publishedWeek(t)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/households/"+hh+"/events", nil)
	req.Host = "localhost"
	req.AddCookie(ben.cookie)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() && sc.Text() != "" { // retry and the connected comment
	}
	// Anna adds an item; Ben's stream names the week right away.
	if rr := anna.do("POST", "/api/v1/households/"+hh+"/shopping/2026-W51/items", map[string]any{"name": "Kerzen"}, nil); rr.Code != 201 {
		t.Fatalf("add: %d", rr.Code)
	}
	var got []string
	for sc.Scan() && sc.Text() != "" {
		got = append(got, sc.Text())
	}
	if len(got) != 2 || got[0] != "event: shopping" || !strings.Contains(got[1], `"week":"2026-W51"`) {
		t.Fatalf("event: %q (%v)", got, sc.Err())
	}
}

func TestShoppingEventsStreamEndsAfterSignOut(t *testing.T) {
	old := keepAlive
	keepAlive = 50 * time.Millisecond
	defer func() { keepAlive = old }()
	e, hh, _, ben := publishedWeek(t)
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/households/"+hh+"/events", nil)
	req.Host = "localhost"
	req.AddCookie(ben.cookie)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("stream: %d", resp.StatusCode)
	}
	if rr := ben.do("POST", "/api/v1/auth/logout", nil, nil); rr.Code != 204 {
		t.Fatalf("logout: %d", rr.Code)
	}
	// The stream closes at the next keep-alive instead of running on.
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatalf("stream did not end cleanly: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("stream outlived the session")
	}
}

// Prices are part of the list's costs: a new reference price or purchase
// shows in the stored list at once, not only after the next plan or pantry
// change (reported by an AI app after set_reference_price).
func TestShoppingCostsFollowPrices(t *testing.T) {
	_, hh, anna, _ := publishedWeek(t)
	base := "/api/v1/households/" + hh
	list := func() ShoppingList {
		t.Helper()
		return decodeJSON[ShoppingList](t, anna.do("GET", base+"/shopping/2026-W51", nil, nil))
	}
	before := list()
	var target ShoppingItem
	for _, it := range before.Items {
		if it.IngredientId != nil && it.CostMinor == nil && it.Unit != nil && (*it.Unit == "g" || *it.Unit == "piece" || *it.Unit == "ml") {
			target = it
			break
		}
	}
	if target.Id == "" {
		t.Fatal("no unpriced item on the list")
	}
	unit := *target.Unit
	ref := base + "/ingredients/" + *target.IngredientId + "/reference-price"
	if rr := anna.do("PUT", ref, map[string]any{"priceMinor": 1000, "amount": "1", "unit": unit, "basis": "estimated", "source": "test"}, nil); rr.Code != 200 {
		t.Fatalf("reference price: %d %s", rr.Code, rr.Body)
	}
	costOf := func(l ShoppingList) *int64 {
		for _, it := range l.Items {
			if it.Id == target.Id {
				return it.CostMinor
			}
		}
		t.Fatal("item gone")
		return nil
	}
	after := list()
	if c := costOf(after); c == nil || *c <= 0 || after.KnownMinor <= before.KnownMinor {
		t.Fatalf("reference price not in the list: cost %v, known %d → %d", c, before.KnownMinor, after.KnownMinor)
	}
	if rr := anna.do("DELETE", ref, nil, nil); rr.Code != 204 {
		t.Fatalf("remove reference price: %d", rr.Code)
	}
	if c := costOf(list()); c != nil {
		t.Fatalf("removed reference price still counted: %d", *c)
	}
	if rr := anna.do("POST", base+"/ingredients/"+*target.IngredientId+"/prices", map[string]any{"priceMinor": 500, "amount": "1", "unit": unit}, nil); rr.Code != 201 {
		t.Fatalf("price: %d %s", rr.Code, rr.Body)
	}
	if c := costOf(list()); c == nil || *c <= 0 {
		t.Fatal("purchase not in the list")
	}
}

func TestCancelCookingThroughTheAPI(t *testing.T) {
	e, hh, anna, ben := publishedWeek(t)
	plan := "/api/v1/households/" + hh + "/plans/2026-W51"
	cancel := plan + "/cookings/1/cancellation"
	got := anna.do("GET", plan, nil, nil)
	etag := got.Header().Get("ETag")
	if rr := anna.do("PUT", cancel, map[string]string{"mode": "skip"}, nil); rr.Code != 428 {
		t.Fatalf("without If-Match: %d", rr.Code)
	}
	if rr := ben.do("PUT", cancel, map[string]string{"mode": "skip"}, map[string]string{"If-Match": etag}); rr.Code != 403 {
		t.Fatalf("member: %d", rr.Code)
	}
	if rr := anna.do("PUT", cancel, map[string]string{"mode": "sometimes"}, map[string]string{"If-Match": etag}); rr.Code != 400 && rr.Code != 422 {
		t.Fatalf("unknown mode: %d", rr.Code)
	}
	rr := anna.do("PUT", cancel, map[string]string{"mode": "skip"}, map[string]string{"If-Match": etag})
	if rr.Code != 200 {
		t.Fatalf("cancel: %d %s", rr.Code, rr.Body)
	}
	p := decodeJSON[MealPlan](t, rr)
	var canceled int
	for _, d := range p.Days {
		if d.Canceled != nil {
			canceled++
			if !d.Canceled.CookingDay || d.Canceled.Mode != CanceledCookingModeSkip || len(d.Meals) != 0 {
				t.Fatalf("canceled day: %+v", d)
			}
		}
	}
	if canceled != 1 || len(p.Cookings) != 4 || rr.Header().Get("ETag") == etag {
		t.Fatalf("after cancel: %d days, %d cookings", canceled, len(p.Cookings))
	}
	// The old ETag is stale now.
	if rr := anna.do("DELETE", cancel, nil, map[string]string{"If-Match": etag}); rr.Code != 412 {
		t.Fatalf("stale undo: %d", rr.Code)
	}
	// Cooked dishes say so.
	if rr := anna.do("POST", plan+"/cookings/0/cooked", nil, nil); rr.Code != 204 {
		t.Fatalf("cooked: %d", rr.Code)
	}
	p = decodeJSON[MealPlan](t, anna.do("GET", plan, nil, nil))
	for _, c := range p.Cookings {
		if (c.SlotIndex == 0) != (c.Cooked != nil && *c.Cooked) {
			t.Fatalf("cooked flag of slot %d: %v", c.SlotIndex, c.Cooked)
		}
	}
	_ = e
}
