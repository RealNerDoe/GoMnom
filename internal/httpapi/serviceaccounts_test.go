// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

// bearer is an API client authenticating with a service token.
func (e *env) bearer(token string) *client {
	c := e.client()
	c.token = token
	return c
}

func createServiceAccount(t *testing.T, c *client, householdID string, body map[string]any) (int, ServiceAccountWithToken) {
	t.Helper()
	rr := c.do("POST", "/api/v1/households/"+householdID+"/service-accounts", body, nil)
	var out ServiceAccountWithToken
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return rr.Code, out
}

func TestServiceAccountTokenRules(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	_, other := e.owner("bob@example.org")
	owner := e.signedIn("anna@example.org")

	code, acc := createServiceAccount(t, owner, h.ID, map[string]any{"name": "Agent", "scopes": []string{"household:read", "jobs:claim"}})
	if code != 201 || !regexp.MustCompile(`^gmn_[A-Za-z0-9_-]{43}$`).MatchString(acc.Token) || acc.ServiceAccount.TokenHint == nil ||
		!strings.HasPrefix(acc.Token, *acc.ServiceAccount.TokenHint) {
		t.Fatalf("create: %d %+v", code, acc)
	}
	agent := e.bearer(acc.Token)

	rr := agent.do("GET", "/api/v1/service-accounts/me", nil, nil)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"householdId":"`+h.ID+`"`) {
		t.Fatalf("whoami: %d %s", rr.Code, rr.Body)
	}
	rr = agent.do("GET", "/api/v1/households/"+h.ID, nil, nil)
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "myRole") {
		t.Fatalf("household with token: %d %s", rr.Code, rr.Body)
	}
	if rr := agent.do("GET", "/api/v1/households/"+other.ID, nil, nil); rr.Code != 404 {
		t.Fatalf("foreign household with token: %d", rr.Code)
	}
	// User-only operations are forbidden for tokens, whatever the scopes.
	for _, op := range [][2]string{
		{"GET", "/api/v1/me"},
		{"GET", "/api/v1/households/" + h.ID + "/members"},
		{"PATCH", "/api/v1/households/" + h.ID},
		{"POST", "/api/v1/households/" + h.ID + "/invitations"},
		{"GET", "/api/v1/households/" + h.ID + "/service-accounts"},
	} {
		var body any
		if op[0] != "GET" {
			body = "{}"
		}
		if rr := agent.do(op[0], op[1], body, map[string]string{"If-Match": "*"}); rr.Code != 403 {
			t.Errorf("%s %s with token: %d", op[0], op[1], rr.Code)
		}
	}

	// A token without household:read cannot read the household.
	_, narrow := createServiceAccount(t, owner, h.ID, map[string]any{"name": "Calendar", "scopes": []string{"calendar:read"}})
	rr = e.bearer(narrow.Token).do("GET", "/api/v1/households/"+h.ID, nil, nil)
	if rr.Code != 403 || problemType(t, rr) != ProblemInsufficientScope || !strings.Contains(rr.Header().Get("WWW-Authenticate"), "insufficient_scope") {
		t.Fatalf("missing scope: %d %v", rr.Code, rr.Header())
	}

	// Unknown and malformed tokens.
	for _, tok := range []string{"gmn_" + strings.Repeat("A", 43), "not-a-token"} {
		if rr := e.bearer(tok).do("GET", "/api/v1/service-accounts/me", nil, nil); rr.Code != 401 || problemType(t, rr) != ProblemInvalidToken {
			t.Errorf("token %q: %d", tok, rr.Code)
		}
	}
	if rr := e.client().do("GET", "/api/v1/service-accounts/me", nil, map[string]string{"Authorization": "Basic YTpi"}); rr.Code != 401 || problemType(t, rr) != ProblemInvalidToken {
		t.Errorf("wrong authorization scheme: %d", rr.Code)
	}
}

func TestBearerIgnoresCookiesAndNeedsNoCSRF(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	owner := e.signedIn("anna@example.org")
	_, acc := createServiceAccount(t, owner, h.ID, map[string]any{"name": "Agent", "scopes": []string{"household:read"}})

	// A browser session cookie plus a bearer token: the token wins, so the
	// request is not treated as the (more powerful) user.
	mixed := e.bearer(acc.Token)
	mixed.cookie = owner.cookie
	mixed.csrf = owner.csrf
	if rr := mixed.do("GET", "/api/v1/me", nil, nil); rr.Code != 403 {
		t.Fatalf("cookie must be ignored with bearer: %d", rr.Code)
	}
	// Cross-site headers do not matter for bearer requests.
	if rr := e.bearer(acc.Token).do("GET", "/api/v1/households/"+h.ID, nil, map[string]string{"Sec-Fetch-Site": "cross-site"}); rr.Code != 200 {
		t.Fatalf("bearer GET: %d", rr.Code)
	}
	// A user session cannot call the token self-description.
	if rr := owner.do("GET", "/api/v1/service-accounts/me", nil, nil); rr.Code != 403 {
		t.Fatalf("session on /service-accounts/me: %d", rr.Code)
	}
}

func TestServiceAccountLifecycle(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "ada@example.org", household.RoleAdmin)
	e.join(h.ID, "carl@example.org", household.RoleMember)
	owner, admin, member := e.signedIn("anna@example.org"), e.signedIn("ada@example.org"), e.signedIn("carl@example.org")
	base := "/api/v1/households/" + h.ID + "/service-accounts"

	if code, _ := createServiceAccount(t, member, h.ID, map[string]any{"name": "x", "scopes": []string{"household:read"}}); code != 403 {
		t.Fatalf("member creating: %d", code)
	}
	if code, _ := createServiceAccount(t, owner, h.ID, map[string]any{"name": "x", "scopes": []string{"admin:all"}}); code != 400 && code != 422 {
		t.Fatalf("unknown scope: %d", code)
	}
	if code, _ := createServiceAccount(t, owner, h.ID, map[string]any{"name": "x", "scopes": []string{"household:read"}, "expiresInDays": 400}); code != 422 {
		t.Fatalf("too long validity: %d", code)
	}
	code, acc := createServiceAccount(t, admin, h.ID, map[string]any{"name": "Agent", "scopes": []string{"household:read"}, "expiresInDays": 30})
	if code != 201 {
		t.Fatalf("admin creating: %d", code)
	}
	exp := acc.ServiceAccount.ExpiresAt.Sub(acc.ServiceAccount.CreatedAt)
	if exp < 30*24*time.Hour-time.Minute || exp > 30*24*time.Hour+time.Minute {
		t.Fatalf("validity: %v", exp)
	}
	id := acc.ServiceAccount.Id

	rr := owner.do("GET", base, nil, nil)
	if rr.Code != 200 || strings.Contains(rr.Body.String(), acc.Token) || !strings.Contains(rr.Body.String(), "Agent") {
		t.Fatalf("list must not reveal tokens: %d %s", rr.Code, rr.Body)
	}

	// Using the token records the time of use.
	e.bearer(acc.Token).do("GET", "/api/v1/service-accounts/me", nil, nil)
	rr = owner.do("GET", base, nil, nil)
	if !strings.Contains(rr.Body.String(), "lastUsedAt") {
		t.Fatalf("last use not recorded: %s", rr.Body)
	}

	// Rotation: the old token stops working at once.
	rr = owner.do("POST", base+"/"+id+"/rotate", map[string]any{}, nil)
	var rotated ServiceAccountWithToken
	_ = json.Unmarshal(rr.Body.Bytes(), &rotated)
	if rr.Code != 200 || rotated.Token == acc.Token {
		t.Fatalf("rotate: %d %s", rr.Code, rr.Body)
	}
	if rr := e.bearer(acc.Token).do("GET", "/api/v1/service-accounts/me", nil, nil); rr.Code != 401 {
		t.Fatalf("old token after rotation: %d", rr.Code)
	}
	if rr := e.bearer(rotated.Token).do("GET", "/api/v1/service-accounts/me", nil, nil); rr.Code != 200 {
		t.Fatalf("new token: %d", rr.Code)
	}

	// Scope changes apply immediately.
	rr = owner.do("PATCH", base+"/"+id, map[string]any{"scopes": []string{"calendar:read"}}, nil)
	if rr.Code != 200 {
		t.Fatalf("change scopes: %d %s", rr.Code, rr.Body)
	}
	if rr := e.bearer(rotated.Token).do("GET", "/api/v1/households/"+h.ID, nil, nil); rr.Code != 403 {
		t.Fatalf("removed scope still works: %d", rr.Code)
	}

	// Creating, rotating and changing scopes need a recent sign-in; renaming does not.
	if _, err := e.db.W.Exec(`UPDATE sessions SET authenticated_at = ?`, time.Now().Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if rr := owner.do("POST", base+"/"+id+"/rotate", map[string]any{}, nil); rr.Code != 403 || problemType(t, rr) != ProblemReauthRequired {
		t.Fatalf("rotate without recent sign-in: %d", rr.Code)
	}
	if rr := owner.do("PATCH", base+"/"+id, map[string]any{"name": "Kitchen agent"}, nil); rr.Code != 200 {
		t.Fatalf("rename: %d", rr.Code)
	}

	if rr := owner.do("DELETE", base+"/"+id, nil, nil); rr.Code != 204 {
		t.Fatalf("delete: %d", rr.Code)
	}
	if rr := e.bearer(rotated.Token).do("GET", "/api/v1/service-accounts/me", nil, nil); rr.Code != 401 {
		t.Fatalf("token of deleted account: %d", rr.Code)
	}

	// Expired tokens are rejected.
	owner.do("POST", "/api/v1/auth/reauthenticate", map[string]string{"password": testPassword}, nil)
	_, short := createServiceAccount(t, owner, h.ID, map[string]any{"name": "Short", "scopes": []string{"household:read"}, "expiresInDays": 1})
	if _, err := e.db.W.Exec(`UPDATE service_tokens SET expires_at = ?`, time.Now().Add(-time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if rr := e.bearer(short.Token).do("GET", "/api/v1/service-accounts/me", nil, nil); rr.Code != 401 {
		t.Fatalf("expired token: %d", rr.Code)
	}
}
