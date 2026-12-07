// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) set(t time.Time) { c.mu.Lock(); defer c.mu.Unlock(); c.t = t }

func TestVoteThroughTheAPI(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	clock := &testClock{t: time.Date(2026, 12, 6, 10, 0, 0, 0, berlin)} // Sunday, vote for 2026-W51 is open
	e := newEnvAt(t, clock.now)
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "ben@example.org", household.RoleMember)
	if _, err := e.svc.SeedRecipesAsOperator(context.Background(), h.ID); err != nil {
		t.Fatal(err)
	}
	anna, ben := e.signedIn("anna@example.org"), e.signedIn("ben@example.org")
	base := "/api/v1/households/" + h.ID + "/cycles"

	// The cycle is created on demand and its due transitions run at once:
	// the vote is open without waiting for the scheduler.
	rr := anna.do("GET", base+"/current", nil, nil)
	c := decodeJSON[Cycle](t, rr)
	if rr.Code != 200 || c.Week != "2026-W51" {
		t.Fatalf("current: %d %s", rr.Code, rr.Body)
	}
	if c.Status != "voting" || len(c.Proposals) != 10 || c.Slots.Single != 3 || c.Slots.Batch != 2 || c.VetoBudget != 3 {
		t.Fatalf("voting: %+v", c)
	}
	first := c.Proposals[0].Id

	rr = anna.do("PUT", base+"/2026-W51/votes", map[string]any{"votes": map[string]string{first: "love", c.Proposals[1].Id: "veto"}}, nil)
	c = decodeJSON[Cycle](t, rr)
	if rr.Code != 200 || c.Proposals[0].MyVote == nil || *c.Proposals[0].MyVote != "love" || c.VetosUsed != 1 {
		t.Fatalf("vote: %d %s", rr.Code, rr.Body)
	}
	// Others see that Anna is voting, not how.
	c = decodeJSON[Cycle](t, ben.do("GET", base+"/2026-W51", nil, nil))
	if c.Proposals[0].MyVote != nil || c.Proposals[0].Score != nil || strings.Contains(fmtParticipants(c), "anna:done") {
		t.Fatalf("visibility: %+v", c.Proposals[0])
	}
	if !strings.Contains(fmtParticipants(c), "anna:voting") || !strings.Contains(fmtParticipants(c), "ben:not_started") {
		t.Fatalf("participation: %s", fmtParticipants(c))
	}
	if rr := anna.do("PUT", base+"/2026-W51/votes", map[string]any{"votes": map[string]string{first: "great"}}, nil); rr.Code != 400 && rr.Code != 422 {
		t.Fatalf("invalid vote: %d", rr.Code)
	}

	for _, u := range []*client{anna, ben} {
		if rr := u.do("PUT", base+"/2026-W51/submitted", map[string]bool{"done": true}, nil); rr.Code != 200 || !decodeJSON[Cycle](t, rr).Submitted {
			t.Fatalf("submit: %d %s", rr.Code, rr.Body)
		}
	}
	if _, err := e.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	c = decodeJSON[Cycle](t, ben.do("GET", base+"/2026-W51", nil, nil))
	if c.Status != "published" || !c.ClosedEarly || len(c.Decisions["single"].Winners) != 3 || c.Proposals[0].Score == nil {
		t.Fatalf("published: %+v", c)
	}
	for _, p := range c.Proposals {
		if p.Id == c.Proposals[1].Id && p.Winner {
			t.Fatal("a vetoed proposal won")
		}
	}
	if rr := anna.do("PUT", base+"/2026-W51/votes", map[string]any{"votes": map[string]string{first: "like"}}, nil); rr.Code != 409 || problemType(t, rr) != ProblemVotingClosed {
		t.Fatalf("vote after close: %d", rr.Code)
	}
	if rr := anna.do("PUT", base+"/2026-W51/runoff/single", map[string]any{"picks": []string{}}, nil); rr.Code != 409 || problemType(t, rr) != ProblemNoRunoff {
		t.Fatalf("runoff picks without runoff: %d", rr.Code)
	}
	list := decodeJSON[CycleSummaryList](t, anna.do("GET", base, nil, nil))
	if len(list.Items) == 0 || list.Items[0].Week < "2026-W51" {
		t.Fatalf("list: %+v", list)
	}
	if rr := anna.do("GET", base+"/2031-W01", nil, nil); rr.Code != 404 {
		t.Fatalf("unknown week: %d", rr.Code)
	}

	// The plan exists with the decision; a calendar token may read it.
	plans := "/api/v1/households/" + h.ID + "/plans/2026-W51"
	rr = ben.do("GET", plans, nil, nil)
	plan := decodeJSON[MealPlan](t, rr)
	if rr.Code != 200 || plan.Version != 1 || len(plan.Days) != 7 || len(plan.Cookings) != 5 || rr.Header().Get("ETag") != `"v1"` {
		t.Fatalf("plan: %d %s", rr.Code, rr.Body)
	}
	_, cal := createServiceAccount(t, anna, h.ID, map[string]any{"name": "Kalender", "scopes": []string{"calendar:read"}})
	if rr := e.bearer(cal.Token).do("GET", plans, nil, nil); rr.Code != 200 {
		t.Fatalf("calendar token: %d", rr.Code)
	}
	clock.set(time.Date(2026, 12, 10, 12, 0, 0, 0, berlin))
	if rr := ben.do("PUT", "/api/v1/households/"+h.ID+"/absences/2026-12-15", nil, nil); rr.Code != 204 {
		t.Fatalf("absence: %d %s", rr.Code, rr.Body)
	}
	if rr := ben.do("PUT", "/api/v1/households/"+h.ID+"/absences/someday", nil, nil); rr.Code != 422 {
		t.Fatalf("bad day: %d", rr.Code)
	}
	plan = decodeJSON[MealPlan](t, ben.do("GET", plans, nil, nil))
	if plan.Version != 2 || plan.Days[1].Eaters != 1 || plan.Reason != "absence" {
		t.Fatalf("after absence: v%d eaters %d", plan.Version, plan.Days[1].Eaters)
	}
	if list := decodeJSON[AbsenceList](t, anna.do("GET", "/api/v1/households/"+h.ID+"/absences?from=2026-12-14&to=2026-12-20", nil, nil)); len(list.Items) != 1 {
		t.Fatalf("absences: %+v", list)
	}
	if rr := ben.do("PUT", plans, map[string]any{"assignments": map[string]string{}}, map[string]string{"If-Match": `"v2"`}); rr.Code != 403 {
		t.Fatalf("member changes plan: %d", rr.Code)
	}
	if rr := anna.do("PUT", plans, map[string]any{"assignments": map[string]string{}}, nil); rr.Code != 428 {
		t.Fatalf("plan change without If-Match: %d", rr.Code)
	}
	rr = anna.do("PUT", plans, map[string]any{"assignments": map[string]string{"0": plan.Cookings[3].DishId}}, map[string]string{"If-Match": `"v2"`})
	if rr.Code != 422 {
		t.Fatalf("batch slot with a single dish: %d %s", rr.Code, rr.Body)
	}

	// Calendar feed: a secret URL with dish names only, revocable.
	if rr := ben.do("GET", "/api/v1/households/"+h.ID+"/calendar-feed", nil, nil); rr.Code != 200 || decodeJSON[CalendarFeed](t, rr).Active {
		t.Fatalf("no feed yet: %d %s", rr.Code, rr.Body)
	}
	rr = ben.do("POST", "/api/v1/households/"+h.ID+"/calendar-feed", nil, nil)
	feed := decodeJSON[CalendarFeedCreated](t, rr)
	if rr.Code != 201 || !strings.Contains(feed.Url, "/api/v1/calendar/gmc_") || !strings.HasSuffix(feed.Url, ".ics") {
		t.Fatalf("feed: %d %s", rr.Code, rr.Body)
	}
	icsPath := feed.Url[strings.Index(feed.Url, "/api/v1/"):]
	rr = e.client().do("GET", icsPath, nil, nil) // no session: the URL is the secret
	ics := rr.Body.String()
	if rr.Code != 200 || !strings.HasPrefix(rr.Header().Get("Content-Type"), "text/calendar") || !strings.Contains(ics, "BEGIN:VCALENDAR\r\n") ||
		!strings.Contains(ics, "SUMMARY:"+icalEscape(plan.Days[0].Meals[0].Title)) || strings.Contains(ics, "anna") || strings.Contains(ics, h.Name) {
		t.Fatalf("ics: %d %s", rr.Code, ics)
	}
	if n := strings.Count(ics, "BEGIN:VEVENT"); n != 7 {
		t.Fatalf("events: %d", n)
	}
	if rr := ben.do("GET", "/api/v1/households/"+h.ID+"/calendar-feed", nil, nil); rr.Code != 200 || !decodeJSON[CalendarFeed](t, rr).Active {
		t.Fatalf("feed info: %d", rr.Code)
	}
	if rr := ben.do("DELETE", "/api/v1/households/"+h.ID+"/calendar-feed", nil, nil); rr.Code != 204 {
		t.Fatalf("revoke: %d", rr.Code)
	}
	if rr := e.client().do("GET", icsPath, nil, nil); rr.Code != 404 {
		t.Fatalf("revoked feed: %d", rr.Code)
	}
	if rr := e.client().do("GET", "/api/v1/calendar/gmc_nope.ics", nil, nil); rr.Code != 404 {
		t.Fatalf("unknown feed: %d", rr.Code)
	}

	// Admin actions: members are refused, a published cycle cannot be canceled.
	if rr := ben.do("POST", base+"/2026-W52/skip", nil, nil); rr.Code != 403 {
		t.Fatalf("member skips: %d", rr.Code)
	}
	if rr := anna.do("POST", base+"/2026-W52/skip", nil, nil); rr.Code != 200 || decodeJSON[Cycle](t, rr).Status != "skipped" {
		t.Fatalf("skip: %d %s", rr.Code, rr.Body)
	}
	if rr := anna.do("POST", base+"/2026-W51/cancel", nil, nil); rr.Code != 409 || problemType(t, rr) != ProblemCycleState {
		t.Fatalf("cancel published: %d", rr.Code)
	}
}

func fmtParticipants(c Cycle) string {
	var parts []string
	for _, p := range c.Participation {
		parts = append(parts, p.DisplayName+":"+string(p.State))
	}
	return strings.Join(parts, ",")
}

func icalEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`).Replace(s)
}
