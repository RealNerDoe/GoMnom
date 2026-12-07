// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// mockIdP is a minimal OpenID Connect provider: discovery, authorize
// (auto-approve as the configured subject), token with PKCE check, JWKS.
type mockIdP struct {
	t        *testing.T
	srv      *httptest.Server
	key      *rsa.PrivateKey
	clientID string

	mu    sync.Mutex
	codes map[string]pending

	// What the next authorization returns, and deliberate faults.
	Subject, Email string
	WrongNonce     bool
	WrongAudience  bool
	ForeignKey     bool
}

type pending struct {
	nonce, challenge, redirect, subject, email string
}

func newMockIdP(t *testing.T) *mockIdP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	m := &mockIdP{t: t, key: key, clientID: "gomnom-test", codes: map[string]pending{}, Subject: "user-1", Email: "anna@example.org"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		base := m.srv.URL
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token",
			"jwks_uri": base + "/jwks", "response_types_supported": []string{"code"},
			"subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"},
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &m.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != m.clientID || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" {
			http.Error(w, "bad authorization request", http.StatusBadRequest)
			return
		}
		code := auth.NewToken("")
		m.mu.Lock()
		m.codes[code] = pending{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), subject: m.Subject, email: m.Email}
		m.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		m.mu.Lock()
		p, ok := m.codes[r.Form.Get("code")]
		delete(m.codes, r.Form.Get("code"))
		m.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || r.Form.Get("redirect_uri") != p.redirect || base64.RawURLEncoding.EncodeToString(sum[:]) != p.challenge {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		nonce, aud, key := p.nonce, m.clientID, m.key
		if m.WrongNonce {
			nonce = "something-else"
		}
		if m.WrongAudience {
			aud = "another-client"
		}
		if m.ForeignKey {
			key, _ = rsa.GenerateKey(rand.Reader, 2048)
		}
		now := time.Now()
		claims, _ := json.Marshal(map[string]any{"iss": m.srv.URL, "sub": p.subject, "aud": aud, "iat": now.Unix(),
			"exp": now.Add(5 * time.Minute).Unix(), "nonce": nonce, "email": p.email, "email_verified": true})
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
		if err != nil {
			t.Error(err)
			return
		}
		jws, _ := signer.Sign(claims)
		idToken, _ := jws.CompactSerialize()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 300, "id_token": idToken})
	})
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	return m
}

// authorize plays the browser at the provider and returns the callback URL.
func (m *mockIdP) authorize(t *testing.T, authURL string) *url.URL {
	t.Helper()
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(authURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("authorize: %d", resp.StatusCode)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func newOIDCEnv(t *testing.T) (*env, *mockIdP) {
	t.Helper()
	idp := newMockIdP(t)
	e := newEnv(t)
	e.svc.ConfigureOIDC(config.OIDC{IssuerURL: idp.srv.URL, ClientID: idp.clientID, ClientSecret: "secret", DisplayName: "Test ID",
		Scopes: []string{"openid", "email"}}, idp.srv.Client())
	return e, idp
}

// oidcRoundTrip starts at GoMnom (login or link), passes the provider and
// returns the callback response.
func oidcRoundTrip(t *testing.T, e *env, idp *mockIdP, c *client, startPath string, body any) *httptest.ResponseRecorder {
	t.Helper()
	rr := c.do("POST", startPath, body, nil)
	if rr.Code != 200 {
		t.Fatalf("start %s: %d %s", startPath, rr.Code, rr.Body)
	}
	var red RedirectURL
	_ = json.Unmarshal(rr.Body.Bytes(), &red)
	var stateCookie *http.Cookie
	for _, ck := range rr.Result().Cookies() {
		if ck.Name == oidcStateCookie {
			stateCookie = ck
		}
	}
	if stateCookie == nil || !stateCookie.HttpOnly || stateCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("state cookie: %+v", stateCookie)
	}
	cb := idp.authorize(t, red.Url)
	if !strings.HasSuffix(cb.Path, "/api/v1/auth/oidc/callback") {
		t.Fatalf("redirect_uri: %s", cb)
	}
	req := httptest.NewRequest("GET", cb.RequestURI(), nil)
	req.Host = c.host
	req.AddCookie(stateCookie)
	out := httptest.NewRecorder()
	e.h.ServeHTTP(out, req)
	for _, ck := range out.Result().Cookies() {
		if strings.HasSuffix(ck.Name, "gomnom_session") && ck.MaxAge >= 0 {
			c.cookie = ck
		}
	}
	return out
}

func TestOIDCLinkThenLogin(t *testing.T) {
	e, idp := newOIDCEnv(t)
	e.owner("anna@example.org")
	anna := e.signedIn("anna@example.org")

	rr := e.client().do("GET", "/api/v1/auth/methods", nil, nil)
	if !strings.Contains(rr.Body.String(), `"name":"Test ID"`) {
		t.Fatalf("methods: %s", rr.Body)
	}

	cb := oidcRoundTrip(t, e, idp, anna, "/api/v1/me/identities", nil)
	if cb.Code != 302 || cb.Header().Get("Location") != "/account?oidc=linked" {
		t.Fatalf("link callback: %d %v", cb.Code, cb.Header())
	}
	rr = anna.do("GET", "/api/v1/me/identities", nil, nil)
	if !strings.Contains(rr.Body.String(), `"provider":"Test ID"`) || !strings.Contains(rr.Body.String(), `"available":true`) {
		t.Fatalf("identities: %s", rr.Body)
	}

	browser := e.client()
	cb = oidcRoundTrip(t, e, idp, browser, "/api/v1/auth/oidc/start", map[string]string{"next": "/household"})
	if cb.Code != 302 || cb.Header().Get("Location") != "/household" || browser.cookie == nil {
		t.Fatalf("login callback: %d %v", cb.Code, cb.Header())
	}
	rr = browser.do("GET", "/api/v1/me", nil, nil)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "anna@example.org") {
		t.Fatalf("/me after OIDC login: %d %s", rr.Code, rr.Body)
	}
	var me Me
	_ = json.Unmarshal(rr.Body.Bytes(), &me)
	browser.csrf = me.CsrfToken
	rr = browser.do("GET", "/api/v1/me/sessions", nil, nil)
	if !strings.Contains(rr.Body.String(), `"method":"oidc"`) {
		t.Fatalf("session method: %s", rr.Body)
	}

	// An open redirect via "next" is not possible.
	cb = oidcRoundTrip(t, e, idp, e.client(), "/api/v1/auth/oidc/start", map[string]string{"next": "//evil.example/x"})
	if cb.Header().Get("Location") != "/" {
		t.Fatalf("next not sanitized: %v", cb.Header())
	}
}

func TestOIDCNeverMatchesByEmail(t *testing.T) {
	e, idp := newOIDCEnv(t)
	e.owner("anna@example.org")
	idp.Email = "anna@example.org" // same address, but not linked
	cb := oidcRoundTrip(t, e, idp, e.client(), "/api/v1/auth/oidc/start", map[string]string{})
	if cb.Header().Get("Location") != "/login?oidc=unlinked" {
		t.Fatalf("unlinked identity: %v", cb.Header())
	}
}

func TestOIDCRejectsForgedOrMismatchedResponses(t *testing.T) {
	cases := map[string]func(*mockIdP){
		"wrong nonce":    func(m *mockIdP) { m.WrongNonce = true },
		"wrong audience": func(m *mockIdP) { m.WrongAudience = true },
		"foreign key":    func(m *mockIdP) { m.ForeignKey = true },
	}
	for name, fault := range cases {
		t.Run(name, func(t *testing.T) {
			e, idp := newOIDCEnv(t)
			e.owner("anna@example.org")
			anna := e.signedIn("anna@example.org")
			oidcRoundTrip(t, e, idp, anna, "/api/v1/me/identities", nil)
			fault(idp)
			browser := e.client()
			cb := oidcRoundTrip(t, e, idp, browser, "/api/v1/auth/oidc/start", map[string]string{})
			if cb.Header().Get("Location") != "/login?oidc=failed" || browser.cookie != nil {
				t.Fatalf("%s accepted: %v", name, cb.Header())
			}
		})
	}
}

func TestOIDCStateIsBoundToTheBrowser(t *testing.T) {
	e, idp := newOIDCEnv(t)
	victim := e.client()
	rr := victim.do("POST", "/api/v1/auth/oidc/start", map[string]string{}, nil)
	var red RedirectURL
	_ = json.Unmarshal(rr.Body.Bytes(), &red)
	cb := idp.authorize(t, red.Url)

	// The callback URL used without the matching cookie (another browser).
	req := httptest.NewRequest("GET", cb.RequestURI(), nil)
	req.Host = "localhost"
	out := httptest.NewRecorder()
	e.h.ServeHTTP(out, req)
	if out.Header().Get("Location") != "/login?oidc=failed" {
		t.Fatalf("callback without state cookie: %v", out.Header())
	}

	// A canceled authorization consumes the state.
	rr = victim.do("POST", "/api/v1/auth/oidc/start", map[string]string{}, nil)
	var stateCookie *http.Cookie
	for _, ck := range rr.Result().Cookies() {
		if ck.Name == oidcStateCookie {
			stateCookie = ck
		}
	}
	req = httptest.NewRequest("GET", "/api/v1/auth/oidc/callback?error=access_denied&state="+url.QueryEscape(stateCookie.Value), nil)
	req.Host = "localhost"
	req.AddCookie(stateCookie)
	out = httptest.NewRecorder()
	e.h.ServeHTTP(out, req)
	if out.Header().Get("Location") != "/login?oidc=failed" {
		t.Fatalf("canceled: %v", out.Header())
	}
	var n int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM oidc_states WHERE id = ?`, auth.HashToken(stateCookie.Value)).Scan(&n); err != nil || n != 0 {
		t.Fatalf("state not consumed: %d %v", n, err)
	}
}

func TestOIDCIdentityLinkedOnceAndLastMethod(t *testing.T) {
	e, idp := newOIDCEnv(t)
	anna, _ := e.owner("anna@example.org")
	e.owner("bob@example.org")
	annaC, bobC := e.signedIn("anna@example.org"), e.signedIn("bob@example.org")
	oidcRoundTrip(t, e, idp, annaC, "/api/v1/me/identities", nil)
	if cb := oidcRoundTrip(t, e, idp, bobC, "/api/v1/me/identities", nil); cb.Header().Get("Location") != "/account?oidc=taken" {
		t.Fatalf("identity linked twice: %v", cb.Header())
	}

	ids, err := storage.ListOIDCIdentities(t.Context(), e.db.R, anna.ID)
	if err != nil || len(ids) != 1 {
		t.Fatalf("identities: %v %v", ids, err)
	}
	// With only OIDC left, unlinking is refused.
	if _, err := e.db.W.Exec(`DELETE FROM password_credentials WHERE user_id = ?`, anna.ID); err != nil {
		t.Fatal(err)
	}
	if rr := annaC.do("DELETE", "/api/v1/me/identities/"+ids[0].ID, nil, nil); rr.Code != 409 || problemType(t, rr) != ProblemLastCredential {
		t.Fatalf("unlink last method: %d %s", rr.Code, rr.Body)
	}
	if err := e.svc.SetPasswordByEmail(t.Context(), "anna@example.org", testPassword); err != nil {
		t.Fatal(err)
	}
	annaC = e.signedIn("anna@example.org")
	if rr := annaC.do("DELETE", "/api/v1/me/identities/"+ids[0].ID, nil, nil); rr.Code != 204 {
		t.Fatalf("unlink: %d %s", rr.Code, rr.Body)
	}
	// Linking needs a recent sign-in.
	if _, err := e.db.W.Exec(`UPDATE sessions SET authenticated_at = ?`, time.Now().Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if rr := annaC.do("POST", "/api/v1/me/identities", nil, nil); rr.Code != 403 || problemType(t, rr) != ProblemReauthRequired {
		t.Fatalf("link without recent sign-in: %d", rr.Code)
	}
}

func TestOIDCDisabled(t *testing.T) {
	e := newEnv(t)
	rr := e.client().do("GET", "/api/v1/auth/methods", nil, nil)
	if strings.Contains(rr.Body.String(), "oidc") {
		t.Fatalf("methods without OIDC: %s", rr.Body)
	}
	if rr := e.client().do("POST", "/api/v1/auth/oidc/start", map[string]string{}, nil); rr.Code != 404 {
		t.Fatalf("start without OIDC: %d", rr.Code)
	}
}

func TestOIDCProviderDownAtStart(t *testing.T) {
	e := newEnv(t)
	e.svc.ConfigureOIDC(config.OIDC{IssuerURL: "http://127.0.0.1:1", ClientID: "x", DisplayName: "Down"}, nil)
	if rr := e.client().do("POST", "/api/v1/auth/oidc/start", map[string]string{}, nil); rr.Code != 502 || problemType(t, rr) != ProblemOIDCUnavailable {
		t.Fatalf("provider down: %d %s", rr.Code, rr.Body)
	}
}
