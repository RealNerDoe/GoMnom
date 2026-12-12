// SPDX-License-Identifier: MPL-2.0

// Package mcpagent exposes GoMnom to Model Context Protocol clients: the
// agent job API, recipes and the ingredient catalog. It is a thin adapter:
// every call goes to the HTTP API with the caller's bearer token, nothing
// touches the database, so permissions, validation and audit are the
// API's. It runs on stdio (gomnom mcp) and behind the server's remote MCP
// endpoint (/mcp, ADR 0013).
package mcpagent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/ai"
)

// ProtocolVersion is the newest MCP revision this server speaks.
const ProtocolVersion = "2025-11-25"

var supportedVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// Server answers MCP requests by calling the GoMnom API.
type Server struct {
	BaseURL string // e.g. https://meals.example.org
	Token   string // service account token (gmn_…) or OAuth access token (gmo_…)
	Version string // GoMnom build, reported as server version
	HTTP    *http.Client

	self *self // cached /service-accounts/me
}

type self struct {
	HouseholdID string   `json:"householdId"`
	Scopes      []string `json:"scopes"`
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
	scope       string         // scope the tool needs; tools/list hides the others
}

func object(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

var (
	readOnly   = map[string]any{"readOnlyHint": true, "openWorldHint": false}
	additive   = map[string]any{"readOnlyHint": false, "destructiveHint": false, "openWorldHint": false}
	str        = map[string]any{"type": "string"}
	limitParam = map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "description": "At most this many results (default 20)."}
	jobKinds   = map[string]any{"type": "string", "enum": []string{"recipe.generate", "mealplan.suggest_order", "ingredient.suggest_mapping"}}
	priceUnit  = map[string]any{"type": "string", "enum": []string{"g", "kg", "ml", "l", "piece", "can", "pack", "bunch"}}
	tools      = []tool{
		{Name: "claim_job", Title: "Claim a job", scope: "jobs:claim", Annotations: additive,
			Description: "Lease the oldest waiting GoMnom job of the household. Returns the job with its input and a " +
				"lease token, or says that none is waiting. The lease lasts five minutes; call heartbeat_job for longer work.",
			InputSchema: object(map[string]any{"kinds": map[string]any{"type": "array", "items": jobKinds}})},
		{Name: "get_result_schema", Title: "Result schema of a job kind", scope: "jobs:claim", Annotations: readOnly,
			Description: "The JSON Schema the result of a job kind must match.",
			InputSchema: object(map[string]any{"kind": jobKinds}, "kind")},
		{Name: "heartbeat_job", Title: "Extend a job lease", scope: "jobs:claim", Annotations: additive,
			Description: "Extend a job's lease by five minutes.",
			InputSchema: object(map[string]any{"jobId": str, "leaseToken": str}, "jobId", "leaseToken")},
		{Name: "complete_job", Title: "Deliver a job result", scope: "jobs:complete", Annotations: additive,
			Description: "Deliver a job's result. GoMnom validates it; on rejection the answer lists the " +
				"problems and how many corrections remain, so fix them and call complete_job again with the same lease.",
			InputSchema: object(map[string]any{"jobId": str, "leaseToken": str, "result": map[string]any{"type": "object"}}, "jobId", "leaseToken", "result")},
		{Name: "fail_job", Title: "Give a job back", scope: "jobs:complete", Annotations: additive,
			Description: "Give a job back with a reason, e.g. when no valid result is possible.",
			InputSchema: object(map[string]any{"jobId": str, "leaseToken": str, "reason": str}, "jobId", "leaseToken", "reason")},
		{Name: "search_recipes", Title: "Search recipes", scope: "recipes:read", Annotations: readOnly,
			Description: "Search the household's recipe collection by text (title, ingredients) and tag. Use it to avoid " +
				"adding a recipe that already exists. Returns short summaries with IDs.",
			InputSchema: object(map[string]any{"query": str, "tag": str, "limit": limitParam})},
		{Name: "get_recipe", Title: "Read a recipe", scope: "recipes:read", Annotations: readOnly,
			Description: "The full recipe with ingredients, steps, allergens and diets derived by GoMnom.",
			InputSchema: object(map[string]any{"recipeId": str}, "recipeId")},
		{Name: "search_ingredients", Title: "Search the ingredient catalog", scope: "recipes:read", Annotations: readOnly,
			Description: "Find catalog ingredients by German or English name or synonym. Every line of a new recipe needs " +
				"an ingredientId from this catalog, so look up each ingredient before add_recipe.",
			InputSchema: object(map[string]any{"query": str, "limit": limitParam}, "query")},
		{Name: "list_ingredients", Title: "List ingredients with gaps", scope: "recipes:read", Annotations: readOnly,
			Description: "Ingredients of the household with their nutrition values (with basis and source), the newest price " +
				"observation and the reference price. Filter missing=nutrition (no values or some nutrient unknown), price (no " +
				"usable price at all), observation (no current observation) or reference (no reference price). Page with cursor.",
			InputSchema: object(map[string]any{"missing": map[string]any{"type": "string", "enum": []string{"nutrition", "price", "observation", "reference"}},
				"cursor": str, "limit": limitParam})},
		{Name: "get_ingredient_data", Title: "Nutrition and prices of an ingredient", scope: "recipes:read", Annotations: readOnly,
			Description: "Nutrition values with basis, source and who entered them, recent price observations and the reference " +
				"price of one ingredient, plus which price a calculation uses now (current, outdated, reference or unknown).",
			InputSchema: object(map[string]any{"ingredientId": str}, "ingredientId")},
		{Name: "set_ingredient_nutrition", Title: "Set nutrition values", scope: "nutrition:write", Annotations: additive,
			Description: "Set the household's nutrition values per 100 g of an ingredient. Only the nutrients you give change; " +
				"if the household has no own values yet, they replace the instance's values for this household, so give every " +
				"nutrient you know. basis: official (a food composition database, sourceRef required, e.g. an FDC ID), " +
				"manufacturer (a product label, sourceRef required) or estimated (an average without a checkable source). " +
				"Never present an estimate as official.",
			InputSchema: object(map[string]any{"ingredientId": str,
				"per100g": map[string]any{"type": "object", "description": "Values per 100 g: kcal and grams of protein, fat, saturatedFat, carbs, sugar, fiber, salt.",
					"properties": nutrientProps(), "additionalProperties": false},
				"basis":     map[string]any{"type": "string", "enum": []string{"official", "manufacturer", "estimated"}},
				"source":    map[string]any{"type": "string", "maxLength": 80, "description": "E.g. USDA FoodData Central, a product name, or estimate."},
				"sourceRef": map[string]any{"type": "string", "maxLength": 200, "description": "Checkable reference: database ID, product, URL."},
				"asOf":      map[string]any{"type": "string", "description": "YYYY-MM-DD or YYYY-MM of the data."}},
				"ingredientId", "per100g", "basis", "source")},
		{Name: "add_price_observation", Title: "Record a purchase", scope: "prices:write", Annotations: additive,
			Description: "Record what the household actually paid, e.g. from a receipt, in the household's currency (smallest " +
				"unit, e.g. cents). Only real purchases: for researched or estimated prices use set_reference_price.",
			InputSchema: object(map[string]any{"ingredientId": str, "priceMinor": map[string]any{"type": "integer", "minimum": 0},
				"amount": map[string]any{"type": "string", "description": "E.g. 500 for 500 g."}, "unit": priceUnit,
				"store": str, "observedOn": map[string]any{"type": "string", "description": "YYYY-MM-DD; default today."},
				"source": map[string]any{"type": "string", "description": "E.g. receipt."}}, "ingredientId", "priceMinor", "amount", "unit")},
		{Name: "set_reference_price", Title: "Set a reference price", scope: "prices:estimate", Annotations: additive,
			Description: "Set or replace the household's reference price of an ingredient: a researched or estimated price used " +
				"when there is no usable observation. It never enters the price history. basis: researched (with source and, " +
				"if possible, sourceRef) or estimated.",
			InputSchema: object(map[string]any{"ingredientId": str, "priceMinor": map[string]any{"type": "integer", "minimum": 0},
				"amount": map[string]any{"type": "string"}, "unit": priceUnit,
				"basis":     map[string]any{"type": "string", "enum": []string{"researched", "estimated"}},
				"source":    map[string]any{"type": "string", "maxLength": 80},
				"sourceRef": map[string]any{"type": "string", "maxLength": 200},
				"region":    map[string]any{"type": "string", "maxLength": 60},
				"asOf":      map[string]any{"type": "string", "description": "YYYY-MM-DD of the data; default today."}},
				"ingredientId", "priceMinor", "amount", "unit", "basis", "source")},
		{Name: "get_mealplan", Title: "Read the meal plan of a week", scope: "calendar:read", Annotations: readOnly,
			Description: "The decided meal plan of a week: which dishes (recipe IDs and titles) are cooked on which day, " +
				"for how many people, leftovers and warnings. Give week (e.g. 2026-W51) or any date in it (YYYY-MM-DD); " +
				"without either, the current week. The coming week has a plan once its vote is over.",
			InputSchema: object(map[string]any{"week": str, "date": str})},
		{Name: "get_shopping_list", Title: "Read the shopping list of a week", scope: "shopping:read", Annotations: readOnly,
			Description: "The shopping list of a week, computed from the meal plan: per item the ingredientId, what is " +
				"needed, what the pantry covers, what to buy rounded to packages, and the cost from the household's prices " +
				"(currency and whether the price is current, outdated or a reference price). Manual items and checked state " +
				"included. Week or date as for get_mealplan. Use it to research prices for what is actually bought.",
			InputSchema: object(map[string]any{"week": str, "date": str})},
		{Name: "assign_stores", Title: "Set where to buy list items", scope: "shopping:write", Annotations: additive,
			Description: "Write the result of your price research into a week's shopping list: per item (ids from " +
				"get_shopping_list) the store to buy it at (e.g. ALDI Nord Lurup) and a short product note (e.g. product, " +
				"package and price). The list then shows the items grouped by store. Call it again at any time with newer " +
				"results; it overwrites. Checked items are already bought: they are skipped and listed as such. An empty " +
				"store clears it. Week or date as for get_mealplan.",
			InputSchema: object(map[string]any{"week": str, "date": str,
				"items": map[string]any{"type": "array", "minItems": 1, "maxItems": 500, "items": object(map[string]any{
					"itemId":      str,
					"store":       map[string]any{"type": "string", "maxLength": 40},
					"productNote": map[string]any{"type": "string", "maxLength": 120}}, "itemId", "store")}}, "items")},
		{Name: "add_recipe", Title: "Add a recipe", scope: "recipes:write", Annotations: additive,
			Description: "Add a new recipe to the household's collection. It is marked as added by an agent and can be " +
				"proposed from the next weekly vote on; a running vote does not change. GoMnom validates it and derives " +
				"allergens and diets from the catalog. Search first so you do not add duplicates. Look up every ingredient " +
				"with search_ingredients and use its ingredientId. Only if nothing in the catalog is that ingredient, omit " +
				"ingredientId: the line stays unmapped until a member maps it, and until then the recipe may be held back " +
				"from votes because diets and allergens cannot be checked. Never pick a merely similar ingredient instead.",
			InputSchema: object(map[string]any{"recipe": recipeSchema(), "note": map[string]any{"type": "string", "maxLength": 200,
				"description": "Optional single-line note, e.g. where the idea came from."}}, "recipe")},
	}
)

// nutrients are the per-100-g values of set_ingredient_nutrition.
var nutrients = []string{"kcal", "protein", "fat", "saturatedFat", "carbs", "sugar", "fiber", "salt"}

func nutrientProps() map[string]any {
	out := map[string]any{}
	for _, k := range nutrients {
		out[k] = map[string]any{"type": "number", "minimum": 0}
	}
	return out
}

// recipeSchema is the recipe object of the recipe.generate result schema,
// which already requires catalog ingredient IDs.
func recipeSchema() map[string]any {
	raw, ok := ai.Schema("recipe.generate")
	if !ok {
		return map[string]any{"type": "object"}
	}
	var doc struct {
		Properties struct {
			Recipes struct {
				Items struct {
					Properties struct {
						Recipe map[string]any `json:"recipe"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"recipes"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Properties.Recipes.Items.Properties.Recipe == nil {
		return map[string]any{"type": "object"}
	}
	r := doc.Properties.Recipes.Items.Properties.Recipe
	// Unlike a generation job, an agent may add lines outside the catalog.
	if ings, ok := r["properties"].(map[string]any)["ingredients"].(map[string]any); ok {
		if line, ok := ings["items"].(map[string]any); ok {
			line["required"] = slices.DeleteFunc(slices.Clone(anySlice(line["required"])), func(v any) bool { return v == "ingredientId" })
			if props, ok := line["properties"].(map[string]any); ok {
				props["ingredientId"] = map[string]any{"type": "string",
					"description": "An id from search_ingredients. Omit only if the catalog has no such ingredient."}
			}
		}
	}
	return r
}

func anySlice(v any) []any {
	s, _ := v.([]any)
	return s
}

// Serve reads newline-delimited JSON-RPC messages from r and writes the
// answers to w until r ends or ctx is canceled.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 8<<20)
	for sc.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		out, ok := s.HandleMessage(ctx, line)
		if !ok {
			continue
		}
		if _, err := w.Write(append(out, '\n')); err != nil {
			return err
		}
	}
	return sc.Err()
}

// HandleMessage answers one JSON-RPC message. ok is false for
// notifications, which get no answer.
func (s *Server) HandleMessage(ctx context.Context, msg []byte) (out []byte, ok bool) {
	var req rpcRequest
	if err := json.Unmarshal(msg, &req); err != nil || req.Method == "" {
		b, _ := json.Marshal(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}})
		return b, true
	}
	if len(req.ID) == 0 {
		return nil, false // notification, e.g. notifications/initialized
	}
	res, rerr := s.handle(ctx, req)
	b, err := json.Marshal(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res, Error: rerr})
	if err != nil {
		b, _ = json.Marshal(rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{-32603, "internal error"}})
	}
	return b, true
}

func (s *Server) handle(ctx context.Context, req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := ProtocolVersion
		if slices.Contains(supportedVersions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "gomnom", "title": "GoMnom", "version": s.Version},
			"instructions": "GoMnom is a household meal planner. Recipes: search before adding, look up every ingredient " +
				"in the catalog and use its id, never relax the household's diets, allergens or appliances. New recipes " +
				"join the collection and can be proposed from the next weekly vote. Jobs: claim a job, read its input, " +
				"build a result that matches the kind's schema, then complete it.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.visibleTools(ctx)}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{-32602, "invalid params"}
		}
		text, err := s.call(ctx, p.Name, p.Arguments)
		if errors.Is(err, errUnknownTool) {
			return nil, &rpcError{-32602, err.Error()}
		}
		if err != nil {
			return toolResult(err.Error(), true), nil
		}
		return toolResult(text, false), nil
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

// visibleTools lists the tools the token's scopes allow; all of them when
// the scopes cannot be read.
func (s *Server) visibleTools(ctx context.Context) []tool {
	me, err := s.whoami(ctx)
	if err != nil {
		return tools
	}
	out := []tool{}
	for _, t := range tools {
		if slices.Contains(me.Scopes, t.scope) {
			out = append(out, t)
		}
	}
	return out
}

func (s *Server) whoami(ctx context.Context) (*self, error) {
	if s.self != nil {
		return s.self, nil
	}
	out, _, err := s.api(ctx, http.MethodGet, "/service-accounts/me", nil)
	if err != nil {
		return nil, err
	}
	var me self
	if err := json.Unmarshal([]byte(out), &me); err != nil || me.HouseholdID == "" {
		return nil, errors.New("GoMnom did not say which household this token belongs to")
	}
	s.self = &me
	return s.self, nil
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isError}
}

var errUnknownTool = errors.New("unknown tool")

type args struct {
	Kinds      []string       `json:"kinds"`
	Kind       string         `json:"kind"`
	JobID      string         `json:"jobId"`
	LeaseToken string         `json:"leaseToken"`
	Result     map[string]any `json:"result"`
	Reason     string         `json:"reason"`
	Query      string         `json:"query"`
	Tag        string         `json:"tag"`
	Limit      int            `json:"limit"`
	RecipeID   string         `json:"recipeId"`
	Recipe     map[string]any `json:"recipe"`
	Note       string         `json:"note"`
	// Catalog data (ADR 0018).
	IngredientID string             `json:"ingredientId"`
	Missing      string             `json:"missing"`
	Cursor       string             `json:"cursor"`
	Per100g      map[string]float64 `json:"per100g"`
	Basis        string             `json:"basis"`
	Source       string             `json:"source"`
	SourceRef    string             `json:"sourceRef"`
	AsOf         string             `json:"asOf"`
	PriceMinor   *int64             `json:"priceMinor"`
	Amount       string             `json:"amount"`
	Unit         string             `json:"unit"`
	Store        string             `json:"store"`
	ObservedOn   string             `json:"observedOn"`
	Region       string             `json:"region"`
	// Plans and shopping lists.
	Week  string           `json:"week"`
	Date  string           `json:"date"`
	Items []storeAssignArg `json:"items"`
}

type storeAssignArg struct {
	ItemID      string `json:"itemId"`
	Store       string `json:"store"`
	ProductNote string `json:"productNote,omitempty"`
}

func (a args) limit() int {
	if a.Limit < 1 || a.Limit > 50 {
		return 20
	}
	return a.Limit
}

func (s *Server) call(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	var a args
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", fmt.Errorf("invalid arguments: %w", err)
		}
	}
	job := "/agent/jobs/" + url.PathEscape(a.JobID)
	switch name {
	case "claim_job":
		body := map[string]any{}
		if len(a.Kinds) > 0 {
			body["kinds"] = a.Kinds
		}
		out, status, err := s.api(ctx, http.MethodPost, "/agent/jobs/claim", body)
		if status == http.StatusNoContent {
			return "No job is waiting.", err
		}
		return out, err
	case "get_result_schema":
		out, _, err := s.api(ctx, http.MethodGet, "/agent/schemas/"+url.PathEscape(a.Kind), nil)
		return out, err
	case "heartbeat_job":
		out, _, err := s.api(ctx, http.MethodPost, job+"/heartbeat", map[string]any{"leaseToken": a.LeaseToken})
		return out, err
	case "complete_job":
		out, _, err := s.api(ctx, http.MethodPost, job+"/complete", map[string]any{"leaseToken": a.LeaseToken, "result": a.Result})
		return out, err
	case "fail_job":
		out, _, err := s.api(ctx, http.MethodPost, job+"/fail", map[string]any{"leaseToken": a.LeaseToken, "reason": a.Reason})
		return out, err
	case "search_recipes":
		return s.searchRecipes(ctx, a)
	case "get_recipe":
		hh, err := s.household(ctx)
		if err != nil {
			return "", err
		}
		out, _, err := s.api(ctx, http.MethodGet, hh+"/recipes/"+url.PathEscape(a.RecipeID), nil)
		return out, err
	case "search_ingredients":
		return s.searchIngredients(ctx, a)
	case "add_recipe":
		return s.addRecipe(ctx, a)
	case "get_mealplan", "get_shopping_list", "assign_stores":
		return s.planTool(ctx, name, a)
	case "list_ingredients", "get_ingredient_data", "set_ingredient_nutrition", "add_price_observation", "set_reference_price":
		return s.catalogTool(ctx, name, a)
	}
	return "", fmt.Errorf("%w %q", errUnknownTool, name)
}

// household returns the API path prefix of the token's household.
func (s *Server) household(ctx context.Context) (string, error) {
	me, err := s.whoami(ctx)
	if err != nil {
		return "", err
	}
	return "/households/" + url.PathEscape(me.HouseholdID), nil
}

func (s *Server) searchRecipes(ctx context.Context, a args) (string, error) {
	hh, err := s.household(ctx)
	if err != nil {
		return "", err
	}
	q := url.Values{"limit": {strconv.Itoa(a.limit())}}
	if a.Query != "" {
		q.Set("q", a.Query)
	}
	if a.Tag != "" {
		q.Set("tag", a.Tag)
	}
	out, _, err := s.api(ctx, http.MethodGet, hh+"/recipes?"+q.Encode(), nil)
	return out, err
}

type catalogEntry struct {
	ID        string            `json:"id"`
	Name      map[string]string `json:"name"`
	Synonyms  []string          `json:"synonyms,omitempty"`
	Dimension string            `json:"dimension"`
	Category  string            `json:"category"`
	Allergens []string          `json:"allergens,omitempty"`
	Excludes  []string          `json:"excludesDiets,omitempty"`
	Purchased bool              `json:"purchased"`
}

func (s *Server) searchIngredients(ctx context.Context, a args) (string, error) {
	query := strings.ToLower(strings.TrimSpace(a.Query))
	if query == "" {
		return "", errors.New("query must not be empty")
	}
	hh, err := s.household(ctx)
	if err != nil {
		return "", err
	}
	out, _, err := s.api(ctx, http.MethodGet, hh+"/ingredients", nil)
	if err != nil {
		return "", err
	}
	var list struct {
		Items []catalogEntry `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return "", errors.New("unexpected catalog answer")
	}
	// Exact names first, then names that start with the query, then the rest.
	type hit struct {
		e    catalogEntry
		rank int
	}
	var hits []hit
	for _, e := range list.Items {
		names := []string{strings.ToLower(e.Name["de"]), strings.ToLower(e.Name["en"])}
		for _, syn := range e.Synonyms {
			names = append(names, strings.ToLower(syn))
		}
		rank := -1
		for _, n := range names {
			switch {
			case n == "":
			case n == query:
				rank = 0
			case strings.HasPrefix(n, query) && (rank < 0 || rank > 1):
				rank = 1
			case strings.Contains(n, query) && rank < 0:
				rank = 2
			}
		}
		if rank >= 0 {
			hits = append(hits, hit{e, rank})
		}
	}
	slices.SortStableFunc(hits, func(x, y hit) int { return x.rank - y.rank })
	res := make([]catalogEntry, 0, a.limit())
	for i := 0; i < len(hits) && i < a.limit(); i++ {
		res = append(res, hits[i].e)
	}
	b, err := json.Marshal(map[string]any{"items": res, "total": len(hits)})
	return string(b), err
}

func (s *Server) addRecipe(ctx context.Context, a args) (string, error) {
	if a.Recipe == nil {
		return "", errors.New("recipe is required")
	}
	hh, err := s.household(ctx)
	if err != nil {
		return "", err
	}
	body := map[string]any{"content": a.Recipe}
	if note := strings.TrimSpace(a.Note); note != "" {
		body["note"] = note
	}
	out, _, err := s.api(ctx, http.MethodPost, hh+"/recipes", body)
	if err != nil {
		return "", err
	}
	var created struct {
		ID      string `json:"id"`
		Content struct {
			Title       string `json:"title"`
			Ingredients []struct {
				IngredientID string `json:"ingredientId"`
				Name         string `json:"name"`
			} `json:"ingredients"`
		} `json:"content"`
		Derived map[string]any `json:"derived"`
	}
	if json.Unmarshal([]byte(out), &created) != nil || created.ID == "" {
		created.ID = "" // unexpected shape: pass the API answer on as it is
	}
	if created.ID == "" {
		return out, nil
	}
	res := map[string]any{"id": created.ID, "title": created.Content.Title, "derived": created.Derived,
		"message": "Added to the recipe collection. It can be proposed from the next weekly vote on."}
	var unmapped []string
	for _, l := range created.Content.Ingredients {
		if l.IngredientID == "" {
			unmapped = append(unmapped, l.Name)
		}
	}
	if len(unmapped) > 0 {
		res["unmappedLines"] = unmapped
		res["message"] = "Added to the recipe collection. Some lines are not in the catalog (unmappedLines): until a member " +
			"maps them in the recipe editor, diets and allergens cannot be checked and the recipe may not be proposed for votes. " +
			"Tell the user which lines to map."
	}
	b, err := json.Marshal(res)
	return string(b), err
}

// api calls the GoMnom API; problems come back as errors with the
// server's answer, so the model sees the validation details.
func (s *Server) api(ctx context.Context, method, path string, body any) (string, int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return "", 0, err
		}
		rd = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.BaseURL, "/")+"/api/v1"+path, rd)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := s.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("GoMnom is not reachable: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", resp.StatusCode, err
	}
	if resp.StatusCode >= 400 {
		return "", resp.StatusCode, fmt.Errorf("GoMnom answered %d: %s", resp.StatusCode, data)
	}
	return string(data), resp.StatusCode, nil
}
