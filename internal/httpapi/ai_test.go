// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/config"
)

func TestAgentJobsThroughTheAPI(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	clock := &testClock{t: time.Date(2026, 12, 3, 10, 0, 0, 0, berlin)}
	e := newEnvAt(t, clock.now)
	e.svc.ConfigureAI(config.AIModeExternalAgent, nil, nil)
	_, h := e.owner("anna@example.org")
	if _, err := e.svc.SeedRecipesAsOperator(context.Background(), h.ID); err != nil {
		t.Fatal(err)
	}
	anna := e.signedIn("anna@example.org")
	base := "/api/v1/households/" + h.ID + "/ai"

	rr := anna.do("GET", base, nil, nil)
	st := decodeJSON[AIStatus](t, rr)
	if st.Enabled || st.Mode != "external_agent" || rr.Header().Get("ETag") != `"v0"` {
		t.Fatalf("status: %+v %s", st, rr.Header().Get("ETag"))
	}
	if rr := anna.do("PUT", base, map[string]any{"enabled": true, "budgetCents": 300, "recipesPerCycle": 1}, nil); rr.Code != 428 {
		t.Fatalf("without If-Match: %d", rr.Code)
	}
	rr = anna.do("PUT", base, map[string]any{"enabled": true, "budgetCents": 300, "recipesPerCycle": 1}, map[string]string{"If-Match": `"v0"`})
	if rr.Code != 200 || rr.Header().Get("ETag") != `"v1"` {
		t.Fatalf("enable: %d %s", rr.Code, rr.Body)
	}

	code, acc := createServiceAccount(t, anna, h.ID, map[string]any{"name": "Küchenagent", "scopes": []string{"jobs:claim", "jobs:complete"}})
	if code != 201 {
		t.Fatalf("service account: %d", code)
	}
	agent := e.bearer(acc.Token)
	if rr := agent.do("POST", "/api/v1/agent/jobs/claim", nil, nil); rr.Code != 204 {
		t.Fatalf("empty queue: %d %s", rr.Code, rr.Body)
	}
	if _, err := e.svc.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rr := anna.do("POST", "/api/v1/agent/jobs/claim", map[string]any{}, nil); rr.Code != 403 {
		t.Fatalf("member claiming: %d", rr.Code)
	}
	job := decodeJSON[AgentJob](t, agent.do("POST", "/api/v1/agent/jobs/claim", map[string]any{"kinds": []string{"recipe.generate"}}, nil))
	if job.LeaseToken == nil || job.Kind != "recipe.generate" || job.Input["catalog"] == nil {
		t.Fatalf("job: %+v", job)
	}
	if rr := agent.do("GET", "/api/v1/agent/schemas/recipe.generate", nil, nil); rr.Code != 200 ||
		!strings.HasPrefix(rr.Header().Get("Content-Type"), "application/schema+json") {
		t.Fatalf("schema: %d %s", rr.Code, rr.Header().Get("Content-Type"))
	}
	jobURL := "/api/v1/agent/jobs/" + job.Id
	if rr := agent.do("POST", jobURL+"/heartbeat", map[string]any{"leaseToken": "gml_wrong"}, nil); rr.Code != 409 {
		t.Fatalf("wrong lease: %d", rr.Code)
	}

	want := job.Input["want"].(map[string]any)
	class := "single"
	if want["single"] == nil {
		class = "batch"
	}
	recipe := map[string]any{"title": "KI-Linsentopf", "language": "de", "servings": 2, "activeMinutes": 10, "totalMinutes": 25,
		"tags": []string{}, "devices": []string{"stove"}, "batchSuitable": true, "shelfLifeDays": 3,
		"ingredients": []map[string]any{{"name": "Rote Linsen", "amount": "150", "unit": "g"}},
		"steps":       []map[string]any{{"text": "Köcheln."}}}
	result := map[string]any{"recipes": []map[string]any{{"class": class, "recipe": recipe}}, "reuse": []any{}}
	rr = agent.do("POST", jobURL+"/complete", map[string]any{"leaseToken": *job.LeaseToken, "result": result}, nil)
	var p Problem
	_ = json.Unmarshal(rr.Body.Bytes(), &p)
	if rr.Code != 422 || p.RemainingCorrections == nil || *p.RemainingCorrections != 2 || p.Errors == nil ||
		(*p.Errors)[0].Field != "/recipes/0/recipe/ingredients/0/ingredientId" {
		t.Fatalf("rejected: %d %s", rr.Code, rr.Body)
	}
	recipe["ingredients"] = []map[string]any{{"ingredientId": "red_lentils", "name": "Rote Linsen", "amount": "150", "unit": "g"}}
	state := decodeJSON[AgentJobState](t, agent.do("POST", jobURL+"/complete", map[string]any{"leaseToken": *job.LeaseToken, "result": result}, nil))
	if state.Status != "completed" {
		t.Fatalf("complete: %+v", state)
	}

	jobs := decodeJSON[AIJobList](t, anna.do("GET", base+"/jobs?kind=recipe.generate", nil, nil))
	if len(jobs.Items) != 1 || jobs.Items[0].ProducedBy == nil || *jobs.Items[0].ProducedBy != "agent: Küchenagent" {
		t.Fatalf("jobs: %+v", jobs.Items)
	}
	if rr := anna.do("POST", base+"/jobs/"+job.Id+"/apply", nil, nil); rr.Code != 422 {
		t.Fatalf("applying a generation job: %d", rr.Code)
	}
	if st := decodeJSON[AIStatus](t, anna.do("GET", base, nil, nil)); len(st.Agents) != 1 || st.Agents[0].LastUsedAt == nil {
		t.Fatalf("agents: %+v", st.Agents)
	}
}
