// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// newMCPEnv is an instance at http://localhost with the remote MCP
// endpoint on.
func newMCPEnv(t *testing.T) *env { return newMCPEnvAt(t, nil) }

// newMCPEnvAt is newMCPEnv with now as the service clock (nil: real time).
func newMCPEnvAt(t *testing.T, now func() time.Time) *env {
	t.Helper()
	db := testDB(t, true)
	hasher := auth.NewHasher(auth.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32}, 4)
	svc := service.New(db, hasher, service.DefaultOptions, now, nil)
	if err := svc.SyncCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("http://localhost")
	cfg := config.Config{UIEnabled: true, DefaultTimezone: time.UTC, PublicBaseURL: base, MCPHTTPEnabled: true}
	if !cfg.MCPHTTP() {
		t.Fatal("MCP endpoint should be on for a loopback base URL")
	}
	svc.ConfigureOAuth(cfg.MCPHTTP(), base, nil)
	svc.ConfigureAI(config.AIModeExternalAgent, nil, nil)
	h := NewHandler(Deps{Config: cfg, DB: db, Service: svc, Idempotency: storage.NewIdempotencyStore(db, nil)})
	return &env{t: t, db: db, svc: svc, h: h}
}

func pkce() (verifier, challenge string) {
	verifier = strings.Repeat("v", 20) + auth.NewToken("")
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func form(c *client, path string, v url.Values) *httptest.ResponseRecorder {
	c.e.t.Helper()
	return c.do("POST", path, v.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
}

type tokenAnswer struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
}

func decodeToken(t *testing.T, rr *httptest.ResponseRecorder) tokenAnswer {
	t.Helper()
	var a tokenAnswer
	if err := json.Unmarshal(rr.Body.Bytes(), &a); err != nil {
		t.Fatalf("token answer %d: %s", rr.Code, rr.Body)
	}
	return a
}

// rpc sends one JSON-RPC message to /mcp.
func rpc(c *client, method string, params any) *httptest.ResponseRecorder {
	c.e.t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	return c.do("POST", "/mcp", string(body), map[string]string{"Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-06-18"})
}

func toolText(t *testing.T, rr *httptest.ResponseRecorder) (string, bool) {
	t.Helper()
	var res struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
			IsError bool                    `json:"isError"`
		} `json:"result"`
	}
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &res) != nil || len(res.Result.Content) == 0 {
		t.Fatalf("tool call: %d %s", rr.Code, rr.Body)
	}
	return res.Result.Content[0].Text, res.Result.IsError
}

// connect runs the authorization code flow for person (a signed-in
// client) and returns the tokens.
func connect(t *testing.T, e *env, person *client, householdID string, scopes []string) (tokenAnswer, string) {
	t.Helper()
	return connectGranting(t, e, person, householdID, scopes, scopes)
}

// connectGranting runs the OAuth flow where the app asks for requested and
// the person grants granted.
func connectGranting(t *testing.T, e *env, person *client, householdID string, requested, granted []string) (tokenAnswer, string) {
	t.Helper()
	return connectInspecting(t, e, person, householdID, requested, granted, nil)
}

// connectInspecting is connectGranting; inspect sees the consent request
// before the person approves it.
func connectInspecting(t *testing.T, e *env, person *client, householdID string, requested, granted []string, inspect func(requestID string)) (tokenAnswer, string) {
	t.Helper()
	scopes := requested
	app := e.client()
	rr := app.do("POST", "/oauth/register", map[string]any{"client_name": "Test App", "redirect_uris": []string{"http://127.0.0.1:33418/callback"},
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}}, nil)
	var reg struct {
		ClientID string `json:"client_id"`
	}
	if rr.Code != 201 || json.Unmarshal(rr.Body.Bytes(), &reg) != nil || reg.ClientID == "" {
		t.Fatalf("register: %d %s", rr.Code, rr.Body)
	}
	verifier, challenge := pkce()
	redirect := "http://127.0.0.1:51234/callback" // another port than registered: allowed on loopback
	q := url.Values{"client_id": {reg.ClientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {"xyz"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}, "scope": {strings.Join(scopes, " ")}, "resource": {"http://localhost/mcp"}}
	rr = app.do("GET", "/oauth/authorize?"+q.Encode(), nil, nil)
	loc, _ := url.Parse(rr.Header().Get("Location"))
	if rr.Code != 302 || loc == nil || loc.Path != "/connect" || loc.Query().Get("request") == "" {
		t.Fatalf("authorize: %d %s", rr.Code, rr.Header().Get("Location"))
	}
	reqID := loc.Query().Get("request")
	if inspect != nil {
		inspect(reqID)
	}
	rr = person.do("POST", "/api/v1/oauth/requests/"+reqID+"/approve", map[string]any{"householdId": householdID, "scopes": granted}, nil)
	var ok OAuthRedirect
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &ok) != nil {
		t.Fatalf("approve: %d %s", rr.Code, rr.Body)
	}
	back, _ := url.Parse(ok.RedirectUrl)
	if !strings.HasPrefix(ok.RedirectUrl, redirect+"?") || back.Query().Get("state") != "xyz" || back.Query().Get("iss") != "http://localhost" {
		t.Fatalf("redirect: %s", ok.RedirectUrl)
	}
	code := back.Query().Get("code")
	exchange := url.Values{"grant_type": {"authorization_code"}, "client_id": {reg.ClientID}, "code": {code}, "redirect_uri": {redirect},
		"code_verifier": {verifier}, "resource": {"http://localhost/mcp"}}
	tok := decodeToken(t, form(app, "/oauth/token", exchange))
	if !strings.HasPrefix(tok.AccessToken, "gmo_") || !strings.HasPrefix(tok.RefreshToken, "gmr_") || tok.ExpiresIn != 3600 {
		t.Fatalf("tokens: %+v", tok)
	}
	return tok, reg.ClientID
}

func TestMCPDiscoveryAndChallenge(t *testing.T) {
	e := newMCPEnv(t)
	c := e.client()
	rr := c.do("GET", "/.well-known/oauth-protected-resource/mcp", nil, nil)
	var prm map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &prm)
	if rr.Code != 200 || prm["resource"] != "http://localhost/mcp" || rr.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("resource metadata: %d %s", rr.Code, rr.Body)
	}
	rr = c.do("GET", "/.well-known/oauth-authorization-server", nil, nil)
	var asm map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &asm)
	if rr.Code != 200 || asm["issuer"] != "http://localhost" || asm["token_endpoint"] != "http://localhost/oauth/token" ||
		asm["client_id_metadata_document_supported"] != true {
		t.Fatalf("server metadata: %d %s", rr.Code, rr.Body)
	}
	rr = rpc(c, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if rr.Code != 401 || !strings.Contains(rr.Header().Get("WWW-Authenticate"), `resource_metadata="http://localhost/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("challenge: %d %v", rr.Code, rr.Header())
	}
	if rr := c.do("GET", "/mcp", nil, nil); rr.Code != 405 {
		t.Fatalf("GET /mcp: %d", rr.Code)
	}
	// Bad registrations and authorization requests.
	if rr := c.do("POST", "/oauth/register", map[string]any{"redirect_uris": []string{"myapp://callback"}}, nil); rr.Code != 400 ||
		!strings.Contains(rr.Body.String(), "invalid_redirect_uri") {
		t.Fatalf("custom scheme registered: %d %s", rr.Code, rr.Body)
	}
	if rr := c.do("POST", "/oauth/register", map[string]any{"redirect_uris": []string{"http://evil.example/cb"}}, nil); rr.Code != 400 {
		t.Fatalf("plain http registered: %d", rr.Code)
	}
	// Clients that declare a secret-based method or extra redirect URIs are
	// registered as public clients with the usable URIs only.
	rr = c.do("POST", "/oauth/register", map[string]any{"client_name": "Confidential", "token_endpoint_auth_method": "client_secret_basic",
		"grant_types": []string{"authorization_code", "refresh_token", "client_credentials"}, "response_types": []string{"code"},
		"redirect_uris": []string{"myapp://callback", "https://app.example/oauth/callback"}}, nil)
	var conf struct {
		ClientID     string   `json:"client_id"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
		RedirectURIs []string `json:"redirect_uris"`
	}
	if rr.Code != 201 || json.Unmarshal(rr.Body.Bytes(), &conf) != nil || conf.AuthMethod != "none" ||
		len(conf.RedirectURIs) != 1 || conf.RedirectURIs[0] != "https://app.example/oauth/callback" {
		t.Fatalf("confidential client: %d %s", rr.Code, rr.Body)
	}
	rr = c.do("POST", "/oauth/register", map[string]any{"client_name": "X", "redirect_uris": []string{"https://app.example/cb"}}, nil)
	var reg struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &reg)
	_, challenge := pkce()
	q := url.Values{"client_id": {reg.ClientID}, "redirect_uri": {"https://evil.example/cb"}, "response_type": {"code"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}}
	if rr := c.do("GET", "/oauth/authorize?"+q.Encode(), nil, nil); rr.Code != 400 || rr.Header().Get("Location") != "" {
		t.Fatalf("unregistered redirect: %d %s", rr.Code, rr.Header().Get("Location"))
	}
	q.Set("redirect_uri", "https://app.example/cb")
	q.Set("code_challenge_method", "plain")
	q.Set("state", "s1")
	rr = c.do("GET", "/oauth/authorize?"+q.Encode(), nil, nil)
	if loc := rr.Header().Get("Location"); rr.Code != 302 || !strings.HasPrefix(loc, "https://app.example/cb?") ||
		!strings.Contains(loc, "error=invalid_request") || !strings.Contains(loc, "state=s1") {
		t.Fatalf("plain PKCE: %d %s", rr.Code, loc)
	}
	q.Set("code_challenge_method", "S256")
	q.Set("resource", "https://other.example/mcp")
	if rr := c.do("GET", "/oauth/authorize?"+q.Encode(), nil, nil); !strings.Contains(rr.Header().Get("Location"), "error=invalid_target") {
		t.Fatalf("foreign resource: %s", rr.Header().Get("Location"))
	}
}

func TestMCPOAuthFlowActsAsThePerson(t *testing.T) {
	e := newMCPEnv(t)
	_, h := e.owner("anna@example.org")
	ben := e.join(h.ID, "ben@example.org", household.RoleMember)
	benC := e.signedIn("ben@example.org")
	anna := e.signedIn("anna@example.org")

	// The consent page offers a member only the recipe permissions.
	app := e.client()
	rr := app.do("POST", "/oauth/register", map[string]any{"client_name": "Chat", "redirect_uris": []string{"https://chat.example/cb"}}, nil)
	var reg struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &reg)
	_, challenge := pkce()
	q := url.Values{"client_id": {reg.ClientID}, "redirect_uri": {"https://chat.example/cb"}, "response_type": {"code"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}}
	loc, _ := url.Parse(app.do("GET", "/oauth/authorize?"+q.Encode(), nil, nil).Header().Get("Location"))
	reqID := loc.Query().Get("request")
	if rr := e.client().do("GET", "/api/v1/oauth/requests/"+reqID, nil, nil); rr.Code != 401 {
		t.Fatalf("consent without sign-in: %d", rr.Code)
	}
	cr := decodeJSON[OAuthConsentRequest](t, benC.do("GET", "/api/v1/oauth/requests/"+reqID, nil, nil))
	if cr.ClientName != "Chat" || cr.RedirectHost != "chat.example" || len(cr.Households) != 1 || len(cr.Households[0].Scopes) != 8 { // all but the two job scopes
		t.Fatalf("consent request: %+v", cr)
	}
	if rr := benC.do("POST", "/api/v1/oauth/requests/"+reqID+"/approve", map[string]any{"householdId": h.ID, "scopes": []string{"jobs:claim"}}, nil); rr.Code != 403 {
		t.Fatalf("member granting jobs: %d %s", rr.Code, rr.Body)
	}
	rr = benC.do("POST", "/api/v1/oauth/requests/"+reqID+"/deny", nil, nil)
	if d := decodeJSON[OAuthRedirect](t, rr); !strings.Contains(d.RedirectUrl, "error=access_denied") {
		t.Fatalf("deny: %+v", d)
	}
	if rr := benC.do("GET", "/api/v1/oauth/requests/"+reqID, nil, nil); rr.Code != 404 {
		t.Fatalf("request after deny: %d", rr.Code)
	}

	tok, clientID := connect(t, e, benC, h.ID, []string{"recipes:read", "recipes:write"})
	if tok.Scope != "recipes:read recipes:write" {
		t.Fatalf("scope %q", tok.Scope)
	}
	mcp := e.bearer(tok.AccessToken)

	rr = rpc(mcp, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t"}})
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"protocolVersion":"2025-06-18"`) {
		t.Fatalf("initialize: %d %s", rr.Code, rr.Body)
	}
	if rr := mcp.do("POST", "/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil); rr.Code != 202 || rr.Body.Len() != 0 {
		t.Fatalf("notification: %d %s", rr.Code, rr.Body)
	}
	rr = rpc(mcp, "tools/list", nil)
	if !strings.Contains(rr.Body.String(), `"add_recipe"`) || strings.Contains(rr.Body.String(), `"claim_job"`) {
		t.Fatalf("tools/list: %s", rr.Body)
	}
	text, isErr := toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "search_ingredients", "arguments": map[string]any{"query": "Zwiebel"}}))
	if isErr || !strings.Contains(text, `"id":"onion"`) {
		t.Fatalf("search_ingredients: %s", text)
	}
	recipe := map[string]any{"title": "Zwiebelkuchen aus dem Chat", "language": "de", "servings": 4, "activeMinutes": 30, "totalMinutes": 80,
		"tags": []string{}, "devices": []string{"oven"}, "batchSuitable": false, "shelfLifeDays": 2,
		"ingredients": []map[string]any{{"ingredientId": "onion", "name": "Zwiebeln", "amount": "4", "unit": "piece"}},
		"steps":       []map[string]any{{"text": "Backen."}}}
	text, isErr = toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "add_recipe", "arguments": map[string]any{"recipe": recipe}}))
	var added struct{ ID string }
	if isErr || json.Unmarshal([]byte(text), &added) != nil || added.ID == "" {
		t.Fatalf("add_recipe: %s", text)
	}
	// A line outside the catalog stays unmapped, and the agent is told so.
	recipe["title"] = "Zwiebelkuchen mit Schwarzkümmel"
	recipe["ingredients"] = []map[string]any{{"ingredientId": "onion", "name": "Zwiebeln", "amount": "4", "unit": "piece"},
		{"name": "Schwarzkümmel", "amount": "1", "unit": "tsp"}}
	text, isErr = toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "add_recipe", "arguments": map[string]any{"recipe": recipe}}))
	if isErr || !strings.Contains(text, `"unmappedLines":["Schwarzkümmel"]`) {
		t.Fatalf("add_recipe with an unmapped line: %s", text)
	}
	// The recipe is the member's, marked as added by an agent, and the
	// audit names the person and the app.
	r := decodeJSON[Recipe](t, anna.do("GET", "/api/v1/households/"+h.ID+"/recipes/"+added.ID, nil, nil))
	if r.Origin != "agent" {
		t.Fatalf("origin %q", r.Origin)
	}
	events, err := storage.ListAudit(context.Background(), e.db.R, h.ID, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	var created bool
	for _, ev := range events {
		if strings.HasPrefix(ev.Action, "recipe.") && ev.TargetID == added.ID {
			created = ev.ActorUserID == ben.ID && ev.Details["via"] == "Test App"
		}
	}
	if !created {
		t.Fatalf("audit of the recipe: %+v", events)
	}
	// Job tools stay closed even if called by name.
	if text, isErr := toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "claim_job", "arguments": map[string]any{}})); !isErr || !strings.Contains(text, "403") {
		t.Fatalf("claim without scope: %s", text)
	}

	// The access token is bound to /mcp: the REST API refuses it.
	if rr := mcp.do("GET", "/api/v1/service-accounts/me", nil, nil); rr.Code != 401 {
		t.Fatalf("OAuth token on REST: %d", rr.Code)
	}
	// Foreign origins are refused (DNS rebinding).
	if rr := mcp.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Origin": "https://evil.example"}); rr.Code != 403 {
		t.Fatalf("foreign origin: %d", rr.Code)
	}

	// Refresh rotates; reusing the old refresh token ends the connection.
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {tok.RefreshToken}}
	tok2 := decodeToken(t, form(e.client(), "/oauth/token", refresh))
	if tok2.AccessToken == "" || tok2.RefreshToken == tok.RefreshToken {
		t.Fatalf("refresh: %+v", tok2)
	}
	if rr := form(e.client(), "/oauth/token", refresh); rr.Code != 400 || decodeToken(t, rr).Error != "invalid_grant" {
		t.Fatalf("refresh reuse: %d %s", rr.Code, rr.Body)
	}
	if rr := rpc(e.bearer(tok2.AccessToken), "ping", nil); rr.Code != 401 {
		t.Fatalf("token after reuse detection: %d", rr.Code)
	}
}

func TestMCPConnectedAppsAndJobs(t *testing.T) {
	e := newMCPEnv(t)
	_, h := e.owner("anna@example.org")
	anna := e.signedIn("anna@example.org")
	ben := e.join(h.ID, "ben@example.org", household.RoleAdmin)
	benC := e.signedIn("ben@example.org")

	tok, _ := connect(t, e, benC, h.ID, []string{"jobs:claim", "jobs:complete", "recipes:read"})
	mcp := e.bearer(tok.AccessToken)
	if text, isErr := toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "claim_job", "arguments": map[string]any{}})); isErr || text != "No job is waiting." {
		t.Fatalf("claim as admin: %s", text)
	}

	// Owners see the household's connections; members their own.
	apps := decodeJSON[ConnectedAppList](t, anna.do("GET", "/api/v1/households/"+h.ID+"/connected-apps", nil, nil))
	if len(apps.Items) != 1 || apps.Items[0].UserName != "ben" || apps.Items[0].ClientName != "Test App" || apps.Items[0].LastUsedAt == nil {
		t.Fatalf("household apps: %+v", apps)
	}
	if mine := decodeJSON[ConnectedAppList](t, anna.do("GET", "/api/v1/me/connected-apps", nil, nil)); len(mine.Items) != 0 {
		t.Fatalf("anna's own apps: %+v", mine)
	}
	if rr := anna.do("DELETE", "/api/v1/me/connected-apps/"+apps.Items[0].Id, nil, nil); rr.Code != 404 {
		t.Fatalf("revoking someone else's app as own: %d", rr.Code)
	}

	// Demoted to member: the job tools stop working at once.
	if err := storage.UpdateMembership(context.Background(), e.db.W, storage.Membership{HouseholdID: h.ID, UserID: ben.ID, Role: "member"}); err != nil {
		t.Fatal(err)
	}
	if text, isErr := toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "claim_job", "arguments": map[string]any{}})); !isErr || !strings.Contains(text, "403") {
		t.Fatalf("claim after demotion: %s", text)
	}

	// The owner disconnects the app; its token is dead.
	if rr := anna.do("DELETE", "/api/v1/households/"+h.ID+"/connected-apps/"+apps.Items[0].Id, nil, nil); rr.Code != 204 {
		t.Fatalf("revoke: %d %s", rr.Code, rr.Body)
	}
	if rr := rpc(mcp, "ping", nil); rr.Code != 401 {
		t.Fatalf("after revoke: %d", rr.Code)
	}

	// Service account tokens work at /mcp too (Claude Code by URL).
	code, acc := createServiceAccount(t, anna, h.ID, map[string]any{"name": "Claude", "scopes": []string{"recipes:read"}})
	if code != 201 {
		t.Fatalf("service account: %d", code)
	}
	if text, isErr := toolText(t, rpc(e.bearer(acc.Token), "tools/call", map[string]any{"name": "search_recipes", "arguments": map[string]any{}})); isErr {
		t.Fatalf("service account at /mcp: %s", text)
	}

	// Leaving the household ends the connection, too.
	tok, _ = connect(t, e, benC, h.ID, []string{"recipes:read"})
	if err := storage.DeleteMembership(context.Background(), e.db.W, h.ID, ben.ID); err != nil {
		t.Fatal(err)
	}
	if rr := rpc(e.bearer(tok.AccessToken), "ping", nil); rr.Code != 401 {
		t.Fatalf("after leaving: %d", rr.Code)
	}
}

func TestMCPCodeReplayRevokes(t *testing.T) {
	e := newMCPEnv(t)
	_, h := e.owner("anna@example.org")
	anna := e.signedIn("anna@example.org")
	app := e.client()
	rr := app.do("POST", "/oauth/register", map[string]any{"redirect_uris": []string{"http://localhost:9999/cb"}}, nil)
	var reg struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &reg)
	verifier, challenge := pkce()
	q := url.Values{"client_id": {reg.ClientID}, "redirect_uri": {"http://localhost:9999/cb"}, "response_type": {"code"},
		"code_challenge": {challenge}, "code_challenge_method": {"S256"}}
	loc, _ := url.Parse(app.do("GET", "/oauth/authorize?"+q.Encode(), nil, nil).Header().Get("Location"))
	ok := decodeJSON[OAuthRedirect](t, anna.do("POST", "/api/v1/oauth/requests/"+loc.Query().Get("request")+"/approve",
		map[string]any{"householdId": h.ID, "scopes": []string{"recipes:read"}}, nil))
	back, _ := url.Parse(ok.RedirectUrl)
	ex := url.Values{"grant_type": {"authorization_code"}, "client_id": {reg.ClientID}, "code": {back.Query().Get("code")},
		"redirect_uri": {"http://localhost:9999/cb"}, "code_verifier": {"wrong" + verifier}}
	if rr := form(app, "/oauth/token", ex); decodeToken(t, rr).Error != "invalid_grant" {
		t.Fatalf("wrong verifier: %s", rr.Body)
	}
	ex.Set("code_verifier", verifier)
	if rr := form(app, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {"other"}, "code": {ex.Get("code")},
		"redirect_uri": {ex.Get("redirect_uri")}, "code_verifier": {verifier}}); decodeToken(t, rr).Error != "invalid_grant" {
		t.Fatalf("other client: %s", rr.Body)
	}
	// A client that authenticates with HTTP Basic (secret ignored) works too.
	basic := url.Values{}
	for k, v := range ex {
		if k != "client_id" {
			basic[k] = v
		}
	}
	tok := decodeToken(t, app.do("POST", "/oauth/token", basic.Encode(), map[string]string{
		"Content-Type": "application/x-www-form-urlencoded", "Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(reg.ClientID+":secret"))}))
	if tok.AccessToken == "" {
		t.Fatalf("exchange: %+v", tok)
	}
	if rr := form(app, "/oauth/token", ex); decodeToken(t, rr).Error != "invalid_grant" {
		t.Fatalf("code replay: %s", rr.Body)
	}
	if rr := rpc(e.bearer(tok.AccessToken), "ping", nil); rr.Code != 401 {
		t.Fatalf("token after code replay: %d", rr.Code)
	}
	// Revocation endpoint: always 200, ends the grant for a refresh token.
	if rr := form(app, "/oauth/revoke", url.Values{"token": {"gmr_unknown"}, "client_id": {reg.ClientID}}); rr.Code != 200 {
		t.Fatalf("revoke unknown: %d", rr.Code)
	}
}

func TestMCPDisabled(t *testing.T) {
	e := newEnv(t) // no public base URL: off
	if rr := e.client().do("POST", "/mcp", `{}`, nil); rr.Code != 404 {
		t.Fatalf("/mcp off: %d", rr.Code)
	}
	if rr := e.client().do("GET", "/.well-known/oauth-authorization-server", nil, nil); rr.Code != 404 {
		t.Fatalf("metadata off: %d", rr.Code)
	}
	for _, c := range []config.Config{
		{MCPHTTPEnabled: true, UIEnabled: true, PublicBaseURL: &url.URL{Scheme: "http", Host: "192.168.1.10:8080"}},
		{MCPHTTPEnabled: false, UIEnabled: true, PublicBaseURL: &url.URL{Scheme: "https", Host: "meals.example.org"}},
		{MCPHTTPEnabled: true, UIEnabled: false, PublicBaseURL: &url.URL{Scheme: "https", Host: "meals.example.org"}},
	} {
		if c.MCPHTTP() {
			t.Errorf("MCP on for %+v", c)
		}
	}
	if !(config.Config{MCPHTTPEnabled: true, UIEnabled: true, PublicBaseURL: &url.URL{Scheme: "https", Host: "meals.example.org"}}).MCPHTTP() {
		t.Error("MCP off for https")
	}
}

// TestMCPAppsEndWithTheAccount is the regression test for the audit
// finding M2: AI app connections do not outlive a disabled account or a
// password reset.
func TestMCPAppsEndWithTheAccount(t *testing.T) {
	e := newMCPEnv(t)
	anna, h := e.owner("anna@example.org")
	person := e.signedIn("anna@example.org")
	scopes := []string{"recipes:read"}
	ping := func(token string) int { return rpc(e.bearer(token), "ping", nil).Code }

	// Disabled without revocation (e.g. older data): the grant no longer counts.
	tok, client := connect(t, e, person, h.ID, scopes)
	if code := ping(tok.AccessToken); code != 200 {
		t.Fatalf("ping: %d", code)
	}
	if _, err := e.db.W.Exec(`UPDATE users SET disabled_at = 1 WHERE id = ?`, anna.ID); err != nil {
		t.Fatal(err)
	}
	if code := ping(tok.AccessToken); code != 401 {
		t.Fatalf("token of a disabled account: %d", code)
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {tok.RefreshToken}}
	if rr := form(e.client(), "/oauth/token", refresh); decodeToken(t, rr).Error != "invalid_grant" {
		t.Fatalf("refresh of a disabled account: %s", rr.Body)
	}
	if _, err := e.db.W.Exec(`UPDATE users SET disabled_at = NULL WHERE id = ?`, anna.ID); err != nil {
		t.Fatal(err)
	}

	// Disabling through the CLI, a CLI password reset and an own password
	// change revoke all connections.
	steps := []struct {
		name string
		act  func()
	}{
		{"disable", func() {
			if err := e.svc.OperatorSetDisabled(context.Background(), "anna@example.org", true); err != nil {
				t.Fatal(err)
			}
			if err := e.svc.OperatorSetDisabled(context.Background(), "anna@example.org", false); err != nil {
				t.Fatal(err)
			}
		}},
		{"set-password", func() {
			if err := e.svc.SetPasswordByEmail(context.Background(), "anna@example.org", testPassword); err != nil {
				t.Fatal(err)
			}
		}},
		// Last: the password differs afterwards.
		{"own change", func() {
			if rr := person.do("PUT", "/api/v1/me/password", map[string]string{"currentPassword": testPassword, "newPassword": testPassword + "!"}, nil); rr.Code != 204 {
				t.Fatalf("change password: %d %s", rr.Code, rr.Body)
			}
		}},
	}
	for _, step := range steps {
		name, act := step.name, step.act
		person = e.signedIn("anna@example.org")
		tok, _ := connect(t, e, person, h.ID, scopes)
		act()
		if code := ping(tok.AccessToken); code != 401 {
			t.Fatalf("%s: token still works (%d)", name, code)
		}
	}
}

// ADR 0018: an AI app fills gaps in nutrition values and reference prices
// through MCP, limited to the scopes the person granted.
func TestMCPCatalogTools(t *testing.T) {
	e := newMCPEnv(t)
	_, h := e.owner("anna@example.org")
	anna := e.signedIn("anna@example.org")
	tok, _ := connect(t, e, anna, h.ID, []string{"recipes:read", "nutrition:write", "prices:estimate"})
	mcp := e.bearer(tok.AccessToken)
	call := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		return toolText(t, rpc(mcp, "tools/call", map[string]any{"name": name, "arguments": args}))
	}

	list := rpc(mcp, "tools/list", nil).Body.String()
	for _, want := range []string{"list_ingredients", "get_ingredient_data", "set_ingredient_nutrition", "set_reference_price"} {
		if !strings.Contains(list, `"`+want+`"`) {
			t.Errorf("tools/list misses %s", want)
		}
	}
	if strings.Contains(list, `"add_price_observation"`) {
		t.Error("add_price_observation listed without prices:write")
	}
	if text, isErr := call("list_ingredients", map[string]any{"missing": "nutrition", "limit": 3}); isErr || !strings.Contains(text, `"nextCursor"`) {
		t.Fatalf("list_ingredients: %s", text)
	}
	// Two calls: the second changes only the given nutrient.
	if text, isErr := call("set_ingredient_nutrition", map[string]any{"ingredientId": "onion", "per100g": map[string]any{"kcal": 40, "fat": 0.1},
		"basis": "estimated", "source": "KI-Schätzung"}); isErr {
		t.Fatalf("set nutrition: %s", text)
	}
	if text, isErr := call("set_ingredient_nutrition", map[string]any{"ingredientId": "onion", "per100g": map[string]any{"protein": 1.1},
		"basis": "official", "source": "USDA FoodData Central"}); !isErr || !strings.Contains(text, "sourceRef") {
		t.Fatalf("official without reference: %s", text)
	}
	if _, isErr := call("set_ingredient_nutrition", map[string]any{"ingredientId": "onion", "per100g": map[string]any{"protein": 1.1},
		"basis": "estimated", "source": "KI-Schätzung"}); isErr {
		t.Fatal("second nutrition call failed")
	}
	if text, isErr := call("set_reference_price", map[string]any{"ingredientId": "onion", "priceMinor": 149, "amount": "1", "unit": "kg",
		"basis": "researched", "source": "shop website", "region": "Hamburg"}); isErr {
		t.Fatalf("reference: %s", text)
	}
	if text, isErr := call("add_price_observation", map[string]any{"ingredientId": "onion", "priceMinor": 1, "amount": "1", "unit": "kg"}); !isErr {
		t.Fatalf("observation without prices:write: %s", text)
	}
	text, _ := call("get_ingredient_data", map[string]any{"ingredientId": "onion"})
	var d IngredientData
	if json.Unmarshal([]byte(text), &d) != nil || d.Nutrition == nil || d.Nutrition.Per100g.Kcal == nil || d.Nutrition.Per100g.Protein == nil ||
		d.Nutrition.EnteredVia != "Test App" || d.Reference == nil || d.PriceStatus != "reference" {
		t.Fatalf("data: %s", text)
	}
}

// Apps remember the scopes they saw when they were set up; the person can
// grant newer ones they did not ask for, and the app learns them from the
// token response.
func TestMCPGrantMoreThanRequested(t *testing.T) {
	e := newMCPEnv(t)
	_, h := e.owner("anna@example.org")
	anna := e.signedIn("anna@example.org")
	tok, _ := connectGranting(t, e, anna, h.ID, []string{"recipes:read", "recipes:write"}, []string{"recipes:read", "recipes:write", "nutrition:write"})
	if tok.Scope != "nutrition:write recipes:read recipes:write" {
		t.Fatalf("granted scope: %q", tok.Scope)
	}
	if list := rpc(e.bearer(tok.AccessToken), "tools/list", nil).Body.String(); !strings.Contains(list, `"set_ingredient_nutrition"`) {
		t.Fatal("tools/list misses set_ingredient_nutrition")
	}
}

// An app set up before newer scopes existed (ChatGPT at rc5) keeps asking
// for its old list. The consent page still offers every scope the role
// allows, the person grants them, and tools/list, the new tools and token
// refresh all follow, for an owner and for a member.
func TestMCPExistingAppGetsNewScopes(t *testing.T) {
	e, hh, anna, ben := publishedWeekIn(t, newMCPEnvAt)
	old := []string{"recipes:read", "recipes:write", "jobs:claim", "jobs:complete"}
	added := []string{"calendar:read", "shopping:read", "shopping:write", "nutrition:write", "prices:write", "prices:estimate"}
	for _, tc := range []struct {
		name    string
		person  *client
		granted []string
		tools   int
	}{
		{"owner", anna, append(slices.Clone(old), added...), 17},
		{"member", ben, append([]string{"recipes:read", "recipes:write"}, added...), 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tok, clientID := connectInspecting(t, e, tc.person, hh, old, tc.granted, func(reqID string) {
				var req OAuthConsentRequest
				rr := tc.person.do("GET", "/api/v1/oauth/requests/"+reqID, nil, nil)
				if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &req) != nil {
					t.Fatalf("consent request: %d %s", rr.Code, rr.Body)
				}
				offered := req.Households[0].Scopes
				for _, sc := range added {
					if !slices.Contains(offered, Scope(sc)) {
						t.Errorf("consent page does not offer %s: %v", sc, offered)
					}
				}
			})
			want := slices.Clone(tc.granted)
			slices.Sort(want)
			if tok.Scope != strings.Join(want, " ") {
				t.Fatalf("granted scope: %q", tok.Scope)
			}
			mcp := e.bearer(tok.AccessToken)
			var list struct {
				Result struct {
					Tools []struct {
						Name string `json:"name"`
					} `json:"tools"`
				} `json:"result"`
			}
			if err := json.Unmarshal(rpc(mcp, "tools/list", nil).Body.Bytes(), &list); err != nil || len(list.Result.Tools) != tc.tools {
				t.Fatalf("tools/list: %d tools, want %d (%v)", len(list.Result.Tools), tc.tools, err)
			}
			if text, isErr := toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "get_mealplan", "arguments": map[string]any{"week": "2026-W51"}})); isErr || !strings.Contains(text, `"cookings"`) {
				t.Fatalf("get_mealplan: %s", text)
			}
			text, isErr := toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "get_shopping_list", "arguments": map[string]any{"date": "2026-12-16"}}))
			var shop struct {
				Items []struct {
					ID      string `json:"id"`
					Checked bool   `json:"checked"`
					Store   string `json:"store"`
				} `json:"items"`
			}
			if isErr || json.Unmarshal([]byte(text), &shop) != nil || len(shop.Items) < 2 {
				t.Fatalf("get_shopping_list: %s", text)
			}
			// Where to buy (ADR 0019): the person checks one item off, the app
			// assigns stores twice; the second call overwrites, the checked
			// item stays as it is.
			first, second := shop.Items[0].ID, shop.Items[1].ID
			if shop.Items[0].Checked {
				t.Fatal("fresh list has a checked item")
			}
			if rr := tc.person.do("PATCH", "/api/v1/households/"+hh+"/shopping-items/"+first, map[string]any{"checked": true}, nil); rr.Code != 200 {
				t.Fatalf("check: %d %s", rr.Code, rr.Body)
			}
			assign := func(store string) string {
				t.Helper()
				text, isErr := toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "assign_stores", "arguments": map[string]any{
					"week": "2026-W51", "items": []map[string]any{{"itemId": first, "store": store}, {"itemId": second, "store": store, "productNote": "1 kg, 1.99 €"}}}}))
				if isErr {
					t.Fatalf("assign_stores: %s", text)
				}
				return text
			}
			assign("REWE")
			if text := assign("ALDI Nord " + tc.name); !strings.Contains(text, `"skipped":["`+first+`"]`) || !strings.Contains(text, `"updated":["`+second+`"]`) {
				t.Fatalf("second assign_stores: %s", text)
			}
			got := decodeJSON[ShoppingList](t, tc.person.do("GET", "/api/v1/households/"+hh+"/shopping/2026-W51", nil, nil))
			for _, it := range got.Items {
				switch it.Id {
				case first:
					if it.Store != nil && *it.Store != "" {
						t.Errorf("checked item got a store: %q", *it.Store)
					}
				case second:
					if it.Store == nil || *it.Store != "ALDI Nord "+tc.name || it.ProductNote == nil || *it.ProductNote != "1 kg, 1.99 €" {
						t.Errorf("assigned item: %+v", it)
					}
				}
			}
			if rr := tc.person.do("GET", "/api/v1/households/"+hh+"/shopping/2026-W51/text?lang=de", nil, nil); !regexp.MustCompile(`ALDI Nord `+tc.name+`\n  [^- \n][^\n]*\n  - `).MatchString(rr.Body.String()) ||
				!strings.Contains(rr.Body.String(), "(1 kg, 1.99 €)") || !strings.Contains(rr.Body.String(), "Ohne Markt\n") {
				t.Errorf("text grouped by store:\n%s", rr.Body)
			}
			tc.person.do("PATCH", "/api/v1/households/"+hh+"/shopping-items/"+first, map[string]any{"checked": false}, nil)
			if text, _ := toolText(t, rpc(mcp, "tools/call", map[string]any{"name": "get_mealplan", "arguments": map[string]any{"week": "2027-W10"}})); !strings.Contains(text, "No meal plan for 2027-W10") {
				t.Fatalf("week without plan: %s", text)
			}
			// A refreshed token keeps the granted scopes.
			fresh := decodeToken(t, form(e.client(), "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID},
				"refresh_token": {tok.RefreshToken}}))
			if fresh.Scope != tok.Scope || fresh.AccessToken == "" {
				t.Fatalf("refresh: %+v", fresh)
			}
		})
	}
}
