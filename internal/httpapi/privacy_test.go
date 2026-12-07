// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

func TestSignupExportAndDeletion(t *testing.T) {
	e := newEnv(t)
	body := map[string]any{"email": "neu@example.org", "displayName": "Neu", "password": testPassword, "householdName": "WG", "timezone": "Europe/Berlin"}
	if rr := e.client().do("POST", "/api/v1/auth/signup", body, nil); rr.Code != 403 || problemType(t, rr) != ProblemSignupDisabled {
		t.Fatalf("signup while disabled: %d %s", rr.Code, rr.Body)
	}
	if m := decodeJSON[AuthMethods](t, e.client().do("GET", "/api/v1/auth/methods", nil, nil)); m.Signup {
		t.Fatal("signup advertised while disabled")
	}
	e.svc.ConfigureHosting(true, service.DefaultQuotas)
	c := e.client()
	rr := c.do("POST", "/api/v1/auth/signup", body, nil)
	me := decodeJSON[Me](t, rr)
	if rr.Code != 201 || len(me.Households) != 1 || c.cookie == nil {
		t.Fatalf("signup: %d %s", rr.Code, rr.Body)
	}
	c.csrf = me.CsrfToken
	hh := me.Households[0].Id
	e.join(hh, "mitbewohner@example.org", household.RoleMember)

	rr = c.do("GET", "/api/v1/me/export", nil, nil)
	if rr.Code != 200 || !strings.Contains(rr.Header().Get("Content-Disposition"), "gomnom-account-") || !strings.Contains(rr.Body.String(), "neu@example.org") {
		t.Fatalf("export: %d %s", rr.Code, rr.Header())
	}
	rr = c.do("GET", "/api/v1/households/"+hh+"/export", nil, nil)
	if rr.Code != 200 || strings.Contains(rr.Body.String(), "mitbewohner@example.org") {
		t.Fatalf("household export: %d", rr.Code)
	}
	if rr := e.signedIn("mitbewohner@example.org").do("GET", "/api/v1/households/"+hh+"/export", nil, nil); rr.Code != 403 {
		t.Fatalf("member export: %d", rr.Code)
	}
	// The last owner of a shared household hands over first.
	if rr := c.do("DELETE", "/api/v1/me", nil, nil); rr.Code != 409 {
		t.Fatalf("delete as last owner: %d %s", rr.Code, rr.Body)
	}
	mate := e.signedIn("mitbewohner@example.org")
	if rr := mate.do("DELETE", "/api/v1/me", nil, nil); rr.Code != 204 || rr.Header().Get("Clear-Site-Data") == "" {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body)
	}
	if rr := mate.do("GET", "/api/v1/me", nil, nil); rr.Code != 401 {
		t.Fatalf("session after deletion: %d", rr.Code)
	}
}
