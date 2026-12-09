// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/api"
	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

const testPassword = "correct horse battery"

type env struct {
	t   *testing.T
	db  *storage.DB
	svc *service.Service
	h   http.Handler
}

func newEnv(t *testing.T) *env { return newEnvAt(t, nil) }

// newEnvAt uses now as the service clock (nil: real time).
func newEnvAt(t *testing.T, now func() time.Time) *env {
	t.Helper()
	db := testDB(t, true)
	hasher := auth.NewHasher(auth.Argon2Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32}, 4)
	svc := service.New(db, hasher, service.DefaultOptions, now, nil)
	if err := svc.SyncCatalog(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConfigureTwoFactor(context.Background(), service.Require2FAOff, ""); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{UIEnabled: true, DefaultTimezone: time.UTC}
	h := NewHandler(Deps{Config: cfg, DB: db, Service: svc, Idempotency: storage.NewIdempotencyStore(db, nil)})
	return &env{t: t, db: db, svc: svc, h: h}
}

// owner creates a user owning a new household.
func (e *env) owner(email string) (storage.User, storage.Household) {
	e.t.Helper()
	u, h, err := e.svc.CreateOwner(context.Background(), service.CreateOwnerInput{
		Email: email, DisplayName: strings.Split(email, "@")[0], Password: testPassword, Locale: "en",
		HouseholdName: "Home of " + email, Timezone: "Europe/Berlin",
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return u, h
}

// join adds a new user with a password to a household with role.
func (e *env) join(householdID, email string, role household.Role) storage.User {
	e.t.Helper()
	ctx := context.Background()
	now := time.Now()
	u := storage.User{ID: storage.NewID(), Email: email, DisplayName: strings.Split(email, "@")[0], Locale: "de", CreatedAt: now, UpdatedAt: now}
	if err := storage.InsertUser(ctx, e.db.W, u); err != nil {
		e.t.Fatal(err)
	}
	if err := e.svc.SetPasswordByEmail(ctx, email, testPassword); err != nil {
		e.t.Fatal(err)
	}
	if err := storage.InsertMembership(ctx, e.db.W, storage.Membership{HouseholdID: householdID, UserID: u.ID, Role: string(role), CreatedAt: now}); err != nil {
		e.t.Fatal(err)
	}
	return u
}

// client is a browser-like session: it keeps the cookie and CSRF token.
type client struct {
	e      *env
	host   string
	cookie *http.Cookie
	csrf   string
	token  string // service account bearer token
}

func (e *env) client() *client { return &client{e: e, host: "localhost"} }

func (c *client) do(method, path string, body any, hdr map[string]string) *httptest.ResponseRecorder {
	c.e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if s, ok := body.(string); ok {
			buf.WriteString(s)
		} else if err := json.NewEncoder(&buf).Encode(body); err != nil {
			c.e.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Host = c.host
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.csrf != "" && isUnsafe(method) {
		req.Header.Set(csrfHeader, c.csrf)
	}
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rr := httptest.NewRecorder()
	c.e.h.ServeHTTP(rr, req)
	for _, ck := range rr.Result().Cookies() {
		if strings.HasSuffix(ck.Name, "gomnom_session") {
			if ck.MaxAge < 0 {
				c.cookie = nil
			} else {
				c.cookie = ck
			}
		}
	}
	return rr
}

func (c *client) login(email, password string) *httptest.ResponseRecorder {
	rr := c.do("POST", "/api/v1/auth/password-login", map[string]string{"email": email, "password": password}, nil)
	if rr.Code == 200 {
		var me Me
		_ = json.Unmarshal(rr.Body.Bytes(), &me)
		c.csrf = me.CsrfToken
	}
	return rr
}

func (e *env) signedIn(email string) *client {
	e.t.Helper()
	c := e.client()
	if rr := c.login(email, testPassword); rr.Code != 200 {
		e.t.Fatalf("login %s: %d %s", email, rr.Code, rr.Body)
	}
	return c
}

func problemType(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	return strings.TrimPrefix(decodeProblem(t, rr).Type, ProblemTypePrefix)
}

func TestLoginLogoutFlow(t *testing.T) {
	e := newEnv(t)
	u, h := e.owner("anna@example.org")
	c := e.client()

	if rr := c.do("GET", "/api/v1/me", nil, nil); rr.Code != 401 || problemType(t, rr) != ProblemUnauthenticated {
		t.Fatalf("anonymous /me: %d", rr.Code)
	}
	if rr := c.login("anna@example.org", "wrong password!"); rr.Code != 401 || problemType(t, rr) != ProblemInvalidCredentials {
		t.Fatalf("wrong password: %d", rr.Code)
	}
	if rr := c.login("nobody@example.org", testPassword); rr.Code != 401 || problemType(t, rr) != ProblemInvalidCredentials {
		t.Fatalf("unknown account must look like a wrong password: %d", rr.Code)
	}

	rr := c.login("  Anna@Example.org ", testPassword)
	if rr.Code != 200 {
		t.Fatalf("login: %d %s", rr.Code, rr.Body)
	}
	var me Me
	if err := json.Unmarshal(rr.Body.Bytes(), &me); err != nil {
		t.Fatal(err)
	}
	if me.User.Id != u.ID || len(me.Households) != 1 || me.Households[0].Id != h.ID || me.Households[0].Role != "owner" || me.CsrfToken == "" {
		t.Fatalf("me = %+v", me)
	}
	ck := c.cookie
	if ck == nil || ck.Name != cookieSecure || !ck.Secure || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" {
		t.Fatalf("cookie = %+v", ck)
	}
	if rr := c.do("GET", "/api/v1/me", nil, nil); rr.Code != 200 {
		t.Fatalf("/me with cookie: %d", rr.Code)
	}

	rr = c.do("POST", "/api/v1/auth/logout", nil, nil)
	if rr.Code != 204 || rr.Header().Get("Clear-Site-Data") == "" || c.cookie != nil {
		t.Fatalf("logout: %d %v cookie=%v", rr.Code, rr.Header(), c.cookie)
	}
	c.cookie = ck // replaying the old cookie must not work
	if rr := c.do("GET", "/api/v1/me", nil, nil); rr.Code != 401 {
		t.Fatalf("old cookie after logout: %d", rr.Code)
	}
}

func TestPlainHTTPUsesUnprefixedCookie(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.client()
	c.host = "meals.lan:8080"
	if rr := c.login("anna@example.org", testPassword); rr.Code != 200 {
		t.Fatal(rr.Code)
	}
	if c.cookie.Name != cookieInsecure || c.cookie.Secure {
		t.Fatalf("cookie = %+v", c.cookie)
	}
	if rr := c.do("GET", "/api/v1/me", nil, nil); rr.Code != 200 {
		t.Fatalf("/me: %d", rr.Code)
	}
}

func TestCSRFProtection(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	body := map[string]string{"displayName": "Anna B."}

	if rr := c.do("PATCH", "/api/v1/me", body, map[string]string{csrfHeader: ""}); rr.Code != 403 || problemType(t, rr) != ProblemCSRF {
		t.Fatalf("missing token: %d", rr.Code)
	}
	if rr := c.do("PATCH", "/api/v1/me", body, map[string]string{csrfHeader: "forged"}); rr.Code != 403 {
		t.Fatalf("wrong token: %d", rr.Code)
	}
	if rr := c.do("PATCH", "/api/v1/me", body, map[string]string{"Sec-Fetch-Site": "cross-site"}); rr.Code != 403 {
		t.Fatalf("cross-site: %d", rr.Code)
	}
	if rr := c.do("PATCH", "/api/v1/me", body, map[string]string{"Origin": "https://evil.example"}); rr.Code != 403 {
		t.Fatalf("foreign origin: %d", rr.Code)
	}
	rr := c.do("PATCH", "/api/v1/me", body, map[string]string{"Origin": "http://localhost", "Sec-Fetch-Site": "same-origin"})
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "Anna B.") {
		t.Fatalf("valid request: %d %s", rr.Code, rr.Body)
	}
	// Login itself is protected against login CSRF by the origin check.
	anon := e.client()
	if rr := anon.do("POST", "/api/v1/auth/password-login", map[string]string{"email": "anna@example.org", "password": testPassword},
		map[string]string{"Sec-Fetch-Site": "cross-site"}); rr.Code != 403 {
		t.Fatalf("cross-site login: %d", rr.Code)
	}
}

func TestLoginRateLimitPerAccount(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.client()
	for i := 0; i < 5; i++ {
		if rr := c.login("anna@example.org", "wrong password!"); rr.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rr.Code)
		}
	}
	rr := c.login("anna@example.org", testPassword)
	if rr.Code != 429 || rr.Header().Get("Retry-After") == "" {
		t.Fatalf("locked account: %d %v", rr.Code, rr.Header())
	}
	// Another account from the same address is unaffected.
	e.owner("ben@example.org")
	if rr := c.login("ben@example.org", testPassword); rr.Code != 200 {
		t.Fatalf("other account: %d", rr.Code)
	}
}

func TestSessionsAndPasswordChange(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	phone := e.signedIn("anna@example.org")
	laptop := e.signedIn("anna@example.org")

	rr := laptop.do("GET", "/api/v1/me/sessions", nil, nil)
	var list SessionList
	_ = json.Unmarshal(rr.Body.Bytes(), &list)
	if rr.Code != 200 || len(list.Items) != 2 {
		t.Fatalf("sessions: %d %s", rr.Code, rr.Body)
	}
	var phoneID string
	for _, s := range list.Items {
		if !s.Current {
			phoneID = s.Id
		}
	}
	if rr := laptop.do("DELETE", "/api/v1/me/sessions/"+phoneID, nil, nil); rr.Code != 204 {
		t.Fatalf("revoke: %d", rr.Code)
	}
	if rr := phone.do("GET", "/api/v1/me", nil, nil); rr.Code != 401 {
		t.Fatalf("revoked session still valid: %d", rr.Code)
	}

	phone = e.signedIn("anna@example.org")
	if rr := laptop.do("PUT", "/api/v1/me/password", map[string]string{"currentPassword": "nope", "newPassword": "another long password"}, nil); rr.Code != 422 {
		t.Fatalf("wrong current password: %d", rr.Code)
	}
	if rr := laptop.do("PUT", "/api/v1/me/password", map[string]string{"currentPassword": testPassword, "newPassword": "short"}, nil); rr.Code != 422 {
		t.Fatalf("weak password: %d", rr.Code)
	}
	if rr := laptop.do("PUT", "/api/v1/me/password", map[string]string{"currentPassword": testPassword, "newPassword": "another long password"}, nil); rr.Code != 204 {
		t.Fatalf("change: %d %s", rr.Code, rr.Body)
	}
	if rr := phone.do("GET", "/api/v1/me", nil, nil); rr.Code != 401 {
		t.Fatalf("other sessions must be signed out: %d", rr.Code)
	}
	if rr := laptop.do("GET", "/api/v1/me", nil, nil); rr.Code != 200 {
		t.Fatalf("current session must survive: %d", rr.Code)
	}
	if rr := e.client().login("anna@example.org", "another long password"); rr.Code != 200 {
		t.Fatalf("login with new password: %d", rr.Code)
	}
}

func TestHouseholdVersioningAndValidation(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "carl@example.org", household.RoleMember)
	c := e.signedIn("anna@example.org")
	path := "/api/v1/households/" + h.ID

	rr := c.do("GET", path, nil, nil)
	etag := rr.Header().Get("ETag")
	var got Household
	_ = json.Unmarshal(rr.Body.Bytes(), &got)
	if rr.Code != 200 || etag != `"v1"` || got.MyRole == nil || *got.MyRole != "owner" || len(got.Profile.SlotTemplate) != 5 {
		t.Fatalf("get: %d etag=%q %+v", rr.Code, etag, got)
	}

	rename := map[string]string{"name": "Our flat"}
	if rr := c.do("PATCH", path, rename, nil); rr.Code != 428 {
		t.Fatalf("missing If-Match: %d", rr.Code)
	}
	if rr := c.do("PATCH", path, rename, map[string]string{"If-Match": `"v7"`}); rr.Code != 412 {
		t.Fatalf("stale If-Match: %d", rr.Code)
	}
	rr = c.do("PATCH", path, rename, map[string]string{"If-Match": etag})
	if rr.Code != 200 || rr.Header().Get("ETag") != `"v2"` || !strings.Contains(rr.Body.String(), "Our flat") {
		t.Fatalf("update: %d %v %s", rr.Code, rr.Header(), rr.Body)
	}
	if rr := c.do("PATCH", path, map[string]string{"name": "Lost update"}, map[string]string{"If-Match": etag}); rr.Code != 412 {
		t.Fatalf("concurrent update with old ETag must not overwrite: %d", rr.Code)
	}
	// Behind nginx with gzip or brotli the ETag arrives weakened; it still names version 2.
	if rr := c.do("PATCH", path, map[string]string{"name": "Our flat"}, map[string]string{"If-Match": `W/"v2"`}); rr.Code != 200 || rr.Header().Get("ETag") != `"v3"` {
		t.Fatalf("weak If-Match of the current version: %d %s", rr.Code, rr.Body)
	}
	if rr := c.do("PATCH", path, map[string]string{"name": "Lost update"}, map[string]string{"If-Match": `W/"v2"`}); rr.Code != 412 {
		t.Fatalf("weak If-Match of an old version must not overwrite: %d", rr.Code)
	}

	prof := got.Profile
	prof.SlotTemplate[1].Weekday = "tuesday" // overlaps the Monday batch
	prof.Devices = append(prof.Devices, "teleporter")
	rr = c.do("PATCH", path, map[string]any{"profile": prof}, map[string]string{"If-Match": `"v3"`})
	if rr.Code != 422 {
		t.Fatalf("invalid profile: %d %s", rr.Code, rr.Body)
	}
	p := decodeProblem(t, rr)
	if p.Errors == nil || len(*p.Errors) < 2 {
		t.Fatalf("field errors missing: %+v", p)
	}

	member := e.signedIn("carl@example.org")
	if rr := member.do("PATCH", path, rename, map[string]string{"If-Match": "*"}); rr.Code != 403 {
		t.Fatalf("member may not edit the profile: %d", rr.Code)
	}
}

func TestMemberRulesAndPrivacy(t *testing.T) {
	e := newEnv(t)
	anna, h := e.owner("anna@example.org")
	ada := e.join(h.ID, "ada@example.org", household.RoleAdmin)
	carl := e.join(h.ID, "carl@example.org", household.RoleMember)
	owner, admin, member := e.signedIn("anna@example.org"), e.signedIn("ada@example.org"), e.signedIn("carl@example.org")
	base := "/api/v1/households/" + h.ID + "/members/"

	if rr := owner.do("PATCH", base+anna.ID, map[string]string{"role": "member"}, nil); rr.Code != 409 || problemType(t, rr) != ProblemLastOwner {
		t.Fatalf("last owner demotion: %d", rr.Code)
	}
	if rr := admin.do("PATCH", base+carl.ID, map[string]string{"role": "owner"}, nil); rr.Code != 403 {
		t.Fatalf("admin promoting to owner: %d", rr.Code)
	}
	if rr := admin.do("PATCH", base+anna.ID, map[string]string{"role": "member"}, nil); rr.Code != 403 {
		t.Fatalf("admin demoting owner: %d", rr.Code)
	}
	if rr := member.do("PATCH", base+carl.ID, map[string]string{"role": "admin"}, nil); rr.Code != 403 {
		t.Fatalf("member promoting self: %d", rr.Code)
	}
	if rr := owner.do("PATCH", base+carl.ID, map[string]any{"allergens": []string{"milk"}}, nil); rr.Code != 403 {
		t.Fatalf("allergens of others: %d", rr.Code)
	}
	if rr := member.do("PATCH", base+carl.ID, map[string]any{"allergens": []string{"peanuts", "milk"}}, nil); rr.Code != 200 ||
		!strings.Contains(rr.Body.String(), `"allergens":["milk","peanuts"]`) {
		t.Fatalf("own allergens: %d %s", rr.Code, rr.Body)
	}

	rr := member.do("GET", "/api/v1/households/"+h.ID+"/members", nil, nil)
	var list MemberList
	_ = json.Unmarshal(rr.Body.Bytes(), &list)
	for _, m := range list.Items {
		self := m.UserId == carl.ID
		if (m.Email != nil) != self || (m.Allergens != nil) != self {
			t.Errorf("member view of %s leaks data: email=%v allergens=%v", m.DisplayName, m.Email, m.Allergens)
		}
	}
	rr = owner.do("GET", "/api/v1/households/"+h.ID+"/members", nil, nil)
	list = MemberList{} // decoding into the old value would keep its fields
	_ = json.Unmarshal(rr.Body.Bytes(), &list)
	for _, m := range list.Items {
		if m.Email == nil {
			t.Errorf("owner should see e-mail of %s", m.DisplayName)
		}
		if m.UserId == carl.ID && m.Allergens != nil {
			t.Error("owner must not see others' allergens")
		}
	}

	if rr := admin.do("DELETE", base+carl.ID, nil, nil); rr.Code != 204 {
		t.Fatalf("admin removes member: %d", rr.Code)
	}
	if rr := member.do("GET", "/api/v1/households/"+h.ID, nil, nil); rr.Code != 404 {
		t.Fatalf("removed member must lose access immediately: %d", rr.Code)
	}
	if rr := admin.do("DELETE", base+ada.ID, nil, nil); rr.Code != 204 {
		t.Fatalf("leave: %d", rr.Code)
	}
	if rr := owner.do("DELETE", base+anna.ID, nil, nil); rr.Code != 409 {
		t.Fatalf("last owner leaving: %d", rr.Code)
	}

	rr = owner.do("GET", "/api/v1/households/"+h.ID+"/audit-events?limit=2", nil, nil)
	var page AuditEventList
	_ = json.Unmarshal(rr.Body.Bytes(), &page)
	if rr.Code != 200 || len(page.Items) != 2 || page.NextCursor == nil || page.Items[0].Action != "member.left" {
		t.Fatalf("audit: %d %s", rr.Code, rr.Body)
	}
	rr = owner.do("GET", "/api/v1/households/"+h.ID+"/audit-events?limit=200&cursor="+*page.NextCursor, nil, nil)
	_ = json.Unmarshal(rr.Body.Bytes(), &page)
	if rr.Code != 200 || len(page.Items) == 0 || strings.Contains(rr.Body.String(), "peanuts") {
		t.Fatalf("audit page 2: %d %s", rr.Code, rr.Body)
	}
}

func TestCreateHouseholdAndSwitch(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	rr := c.do("POST", "/api/v1/households", map[string]string{"name": "Holiday home", "timezone": "Europe/Lisbon"}, map[string]string{"Idempotency-Key": "create-1"})
	if rr.Code != 201 || rr.Header().Get("Location") == "" || rr.Header().Get("ETag") != `"v1"` {
		t.Fatalf("create: %d %v %s", rr.Code, rr.Header(), rr.Body)
	}
	again := c.do("POST", "/api/v1/households", map[string]string{"name": "Holiday home", "timezone": "Europe/Lisbon"}, map[string]string{"Idempotency-Key": "create-1"})
	if again.Code != 201 || again.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("idempotent retry: %d %v", again.Code, again.Header())
	}
	rr = c.do("GET", "/api/v1/households", nil, nil)
	var list HouseholdSummaryList
	_ = json.Unmarshal(rr.Body.Bytes(), &list)
	if len(list.Items) != 2 {
		t.Fatalf("households: %s", rr.Body)
	}
	if rr := c.do("POST", "/api/v1/households", map[string]string{"name": "x", "timezone": "Mars/Base"}, nil); rr.Code != 422 {
		t.Fatalf("bad timezone: %d", rr.Code)
	}
}

// specOperations lists (method, path) of every operation in the contract.
func specOperations(t *testing.T) [][2]string {
	t.Helper()
	pathRe := regexp.MustCompile(`^  (/\S*):\s*$`)
	opRe := regexp.MustCompile(`^    (get|post|put|patch|delete):\s*$`)
	var ops [][2]string
	var cur string
	sc := bufio.NewScanner(bytes.NewReader(api.Spec))
	for sc.Scan() {
		line := sc.Text()
		if m := pathRe.FindStringSubmatch(line); m != nil {
			cur = m[1]
			continue
		}
		if strings.HasPrefix(line, "components:") {
			break
		}
		if m := opRe.FindStringSubmatch(line); m != nil && cur != "" {
			ops = append(ops, [2]string{strings.ToUpper(m[1]), cur})
		}
	}
	if len(ops) < 10 {
		t.Fatalf("spec parsing found only %d operations", len(ops))
	}
	return ops
}

// TestTenantIsolation calls every household-scoped operation of the
// contract with another household's ID: the answer must always be 404.
func TestTenantIsolation(t *testing.T) {
	e := newEnv(t)
	anna, _ := e.owner("anna@example.org")
	_, foreign := e.owner("bob@example.org")
	c := e.signedIn("anna@example.org")
	tested := 0
	for _, op := range specOperations(t) {
		method, path := op[0], op[1]
		if !strings.Contains(path, "{householdId}") {
			continue
		}
		target := strings.NewReplacer("{householdId}", foreign.ID, "{userId}", anna.ID, "{version}", "1").Replace(path)
		target = regexp.MustCompile(`\{[a-zA-Z]+\}`).ReplaceAllString(target, storage.NewID())
		var body any
		if method != "GET" && method != "DELETE" {
			body = "{}"
		}
		rr := c.do(method, "/api/v1"+target, body, map[string]string{"If-Match": "*"})
		if rr.Code != 404 {
			t.Errorf("%s %s with a foreign household: %d %s", method, path, rr.Code, rr.Body)
		}
		tested++
	}
	if tested < 6 {
		t.Fatalf("only %d household operations tested", tested)
	}
}

// TestEveryOperationNeedsAuthentication guards against new endpoints that
// forget the session check.
func TestEveryOperationNeedsAuthentication(t *testing.T) {
	e := newEnv(t)
	public := map[string]bool{
		"GET /system/info": true, "GET /openapi.yaml": true, "POST /auth/logout": true,
		"POST /auth/password-login": true, "POST /auth/passkey-login/options": true,
		"POST /auth/second-factor": true, "POST /auth/second-factor/passkey-options": true, // the pending token is the credential (ADR 0016)
		"POST /auth/passkey-login": true, "POST /auth/recovery-login": true,
		"POST /invitations/preview": true, "POST /invitations/register": true,
		"GET /auth/methods": true, "POST /auth/oidc/start": true, "GET /auth/oidc/callback": true,
		"GET /calendar/{token}":                 true, // the secret URL is the credential (E19)
		"POST /auth/email-verification/confirm": true, // the token is the credential; it only confirms an address
		"POST /auth/signup":                     true, // public when enabled; 403 otherwise
	}
	c := e.client()
	for _, op := range specOperations(t) {
		key := op[0] + " " + op[1]
		if public[key] {
			continue
		}
		target := regexp.MustCompile(`\{[a-zA-Z]+\}`).ReplaceAllString(strings.ReplaceAll(op[1], "{version}", "1"), storage.NewID())
		var body any
		if op[0] != "GET" && op[0] != "DELETE" {
			body = "{}"
		}
		if rr := c.do(op[0], "/api/v1"+target, body, map[string]string{"If-Match": "*"}); rr.Code != 401 {
			t.Errorf("%s without session: %d", key, rr.Code)
		}
	}
}

func TestNavTabs(t *testing.T) {
	e := newEnv(t)
	e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	var me Me
	call := func(method string, body any) int {
		rr := c.do(method, "/api/v1/me", body, nil)
		_ = json.Unmarshal(rr.Body.Bytes(), &me)
		return rr.Code
	}
	if code := call("GET", nil); code != 200 || len(me.User.NavTabs) != 5 || me.User.NavTabs[0] != NavTabOverview {
		t.Fatalf("default tabs: %d %v", code, me.User.NavTabs)
	}
	if code := call("PATCH", map[string]any{"navTabs": []string{"shopping", "vote"}}); code != 200 {
		t.Fatalf("set tabs: %d", code)
	}
	if got := me.User.NavTabs; len(got) != 2 || got[0] != NavTabShopping || got[1] != NavTabVote {
		t.Fatalf("tabs: %v", got)
	}
	for _, bad := range [][]string{{}, {"shopping", "shopping"}, {"recipes"}} {
		if rr := c.do("PATCH", "/api/v1/me", map[string]any{"navTabs": bad}, nil); rr.Code != 422 && rr.Code != 400 {
			t.Errorf("%v accepted: %d", bad, rr.Code)
		}
	}
	// Other fields leave the tabs alone.
	if code := call("PATCH", map[string]any{"displayName": "Anna B."}); code != 200 || len(me.User.NavTabs) != 2 {
		t.Fatalf("tabs lost: %v", me.User.NavTabs)
	}
}

// Audit finding R4: names with line breaks are refused.
func TestNamesWithoutControlCharacters(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	c := e.signedIn("anna@example.org")
	if rr := c.do("PATCH", "/api/v1/me", map[string]string{"displayName": "Anna\n\nhttps://evil.example"}, nil); rr.Code != 422 {
		t.Fatalf("display name with line breaks: %d", rr.Code)
	}
	if rr := c.do("POST", "/api/v1/households", map[string]string{"name": "Home\nhttps://evil.example"}, nil); rr.Code != 422 {
		t.Fatalf("household name with a line break: %d", rr.Code)
	}
	if rr := c.do("PATCH", "/api/v1/me", map[string]string{"displayName": "Anna Müller"}, nil); rr.Code != 200 {
		t.Fatalf("normal name: %d", rr.Code)
	}
	_ = h
}
