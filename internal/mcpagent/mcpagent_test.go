// SPDX-License-Identifier: MPL-2.0

package mcpagent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/service"
)

func TestServe(t *testing.T) {
	var completed map[string]any
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gmn_test" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/v1/service-accounts/me":
			_, _ = io.WriteString(w, `{"householdId":"h1","scopes":["jobs:claim","jobs:complete"]}`)
		case "/api/v1/agent/jobs/claim":
			w.WriteHeader(http.StatusNoContent)
		case "/api/v1/agent/jobs/j1/complete":
			_ = json.NewDecoder(r.Body).Decode(&completed)
			w.WriteHeader(422)
			_, _ = io.WriteString(w, `{"title":"Validation failed","remainingCorrections":2}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()

	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"claim_job","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"complete_job","arguments":{"jobId":"j1","leaseToken":"gml_x","result":{"recipes":[]}}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"rm_rf","arguments":{}}}`,
		`not json`,
	}, "\n")
	var out bytes.Buffer
	s := &Server{BaseURL: api.URL + "/", Token: "gmn_test", Version: "test"}
	if err := s.Serve(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	var res []map[string]any
	dec := json.NewDecoder(&out)
	for dec.More() {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		res = append(res, m)
	}
	if len(res) != 6 {
		t.Fatalf("%d answers (notifications get none): %v", len(res), res)
	}
	if v := res[0]["result"].(map[string]any)["protocolVersion"]; v != "2025-03-26" {
		t.Errorf("negotiated %v", v)
	}
	if n := len(res[1]["result"].(map[string]any)["tools"].([]any)); n != 5 {
		t.Errorf("%d tools", n)
	}
	text := func(i int) (string, bool) {
		r := res[i]["result"].(map[string]any)
		return r["content"].([]any)[0].(map[string]any)["text"].(string), r["isError"].(bool)
	}
	if s, isErr := text(2); isErr || s != "No job is waiting." {
		t.Errorf("claim: %q %v", s, isErr)
	}
	if s, isErr := text(3); !isErr || !strings.Contains(s, "remainingCorrections") || completed["leaseToken"] != "gml_x" {
		t.Errorf("complete: %q %v %v", s, isErr, completed)
	}
	if res[4]["error"] == nil || res[5]["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Errorf("errors: %v %v", res[4], res[5])
	}
}

func TestRecipeTools(t *testing.T) {
	var posted map[string]any
	var query string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/service-accounts/me":
			_, _ = io.WriteString(w, `{"householdId":"h1","scopes":["recipes:read","recipes:write"]}`)
		case "/api/v1/households/h1/ingredients":
			_, _ = io.WriteString(w, `{"items":[
				{"id":"cherry","name":{"de":"Kirsche","en":"cherry"},"synonyms":["Sauerkirsche"],"dimension":"mass","category":"produce","purchased":true},
				{"id":"cherry_tomato","name":{"de":"Kirschtomate","en":"cherry tomato"},"dimension":"mass","category":"produce","purchased":true},
				{"id":"onion","name":{"de":"Zwiebel","en":"onion"},"dimension":"piece","category":"produce","purchased":true}]}`)
		case "/api/v1/households/h1/recipes":
			if r.Method == http.MethodGet {
				query = r.URL.RawQuery
				_, _ = io.WriteString(w, `{"items":[]}`)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&posted)
			w.WriteHeader(201)
			_, _ = io.WriteString(w, `{"id":"r1","content":{"title":"Kirschmichel"},"derived":{"allergens":[],"diets":["vegetarian"]}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	s := &Server{BaseURL: api.URL, Token: "gmo_test"}
	call := func(name, args string) (string, bool) {
		t.Helper()
		out, ok := s.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+name+`","arguments":`+args+`}}`))
		if !ok {
			t.Fatal("no answer")
		}
		var res struct {
			Result struct {
				Content []struct{ Text string } `json:"content"`
				IsError bool                    `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatal(err)
		}
		return res.Result.Content[0].Text, res.Result.IsError
	}

	out, _ := s.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	for _, want := range []string{"search_recipes", "get_recipe", "search_ingredients", "add_recipe"} {
		if !strings.Contains(string(out), `"`+want+`"`) {
			t.Errorf("tools/list misses %s", want)
		}
	}
	if strings.Contains(string(out), "claim_job") {
		t.Error("job tools shown without job scopes")
	}

	text, isErr := call("search_ingredients", `{"query":"kirsch"}`)
	var hits struct {
		Items []struct{ ID string } `json:"items"`
	}
	if err := json.Unmarshal([]byte(text), &hits); isErr || err != nil || len(hits.Items) != 2 || hits.Items[0].ID != "cherry" {
		t.Errorf("search_ingredients: %s", text)
	}
	if text, _ = call("search_ingredients", `{"query":"sauerkirsche"}`); !strings.Contains(text, `"cherry"`) || strings.Contains(text, "cherry_tomato") {
		t.Errorf("synonym search: %s", text)
	}

	if _, isErr = call("search_recipes", `{"query":"Kirsch","limit":5}`); isErr || !strings.Contains(query, "q=Kirsch") || !strings.Contains(query, "limit=5") {
		t.Errorf("search_recipes query %q", query)
	}

	// Lines outside the catalog stay unmapped, as after a URL import.
	if text, isErr = call("add_recipe", `{"recipe":{"title":"X","ingredients":[{"name":"Mehl","amount":"1","unit":"g"}]}}`); isErr || posted == nil {
		t.Errorf("unmapped line rejected: %s", text)
	}
	var schema struct {
		Properties struct {
			Ingredients struct {
				Items struct {
					Required []string `json:"required"`
				} `json:"items"`
			} `json:"ingredients"`
		} `json:"properties"`
	}
	if b, _ := json.Marshal(recipeSchema()); json.Unmarshal(b, &schema) != nil || slices.Contains(schema.Properties.Ingredients.Items.Required, "ingredientId") ||
		!slices.Contains(schema.Properties.Ingredients.Items.Required, "name") {
		t.Errorf("add_recipe schema still requires ingredientId: %+v", schema)
	}
	posted = nil
	text, isErr = call("add_recipe", `{"recipe":{"title":"Kirschmichel","ingredients":[{"ingredientId":"cherry","name":"Kirschen","amount":"300","unit":"g"}]},"note":"from chat"}`)
	if isErr || !strings.Contains(text, `"id":"r1"`) || posted["note"] != "from chat" || posted["content"] == nil {
		t.Errorf("add_recipe: %s %v", text, posted)
	}
}

// Every tool must be reachable: its scope has to be one an OAuth app can
// be granted, or the tool never shows up for ChatGPT and Claude.
func TestToolScopesAreGrantable(t *testing.T) {
	for _, tl := range tools {
		if !slices.Contains(service.MCPScopes, tl.scope) {
			t.Errorf("tool %s needs %q, which apps cannot be granted (service.MCPScopes)", tl.Name, tl.scope)
		}
	}
}
