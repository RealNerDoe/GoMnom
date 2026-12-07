// SPDX-License-Identifier: MPL-2.0

package service

import "testing"

func TestOAuthRedirectRules(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://chatgpt.example/connector/callback": true,
		"http://127.0.0.1:33418/callback":            true,
		"http://localhost:5000/cb":                   true,
		"http://[::1]:8000/cb":                       true,
		"http://192.168.1.2/cb":                      false, // plain http only on loopback
		"http://meals.example.org/cb":                false,
		"myapp://callback":                           false, // custom schemes could be claimed by any app
		"https://app.example/cb#frag":                false,
		"https://user:pw@app.example/cb":             false,
		"javascript:alert(1)":                        false,
		"":                                           false,
	} {
		if got := validRedirect(raw); got != want {
			t.Errorf("validRedirect(%q) = %v", raw, got)
		}
	}
	reg := []string{"http://127.0.0.1:33418/callback", "https://app.example/cb"}
	for given, want := range map[string]bool{
		"http://127.0.0.1:33418/callback": true,
		"http://127.0.0.1:50000/callback": true, // loopback ports vary (RFC 8252)
		"http://127.0.0.1:50000/other":    false,
		"http://localhost:33418/callback": false, // another host
		"https://app.example/cb":          true,
		"https://app.example:8443/cb":     false, // ports only vary on loopback
		"https://app.example/cb?x=1":      false,
	} {
		if got := redirectMatches(reg, given); got != want {
			t.Errorf("redirectMatches(%q) = %v", given, got)
		}
	}
	if _, err := parseScopes("recipes:read household:read"); err == nil {
		t.Error("scope outside the MCP set accepted")
	}
	if s, err := parseScopes("recipes:read  recipes:read jobs:claim"); err != nil || len(s) != 2 {
		t.Errorf("parseScopes: %v %v", s, err)
	}
	if !pkceMatches("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM") {
		t.Error("RFC 7636 example does not match")
	}
	if pkceMatches("short", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM") {
		t.Error("short verifier accepted")
	}
}

// Client metadata documents of real apps declare secret-based methods,
// extra grant types and custom schemes; GoMnom keeps what it can use.
func TestClientMetadataIsLenient(t *testing.T) {
	meta := ClientRegistration{ClientName: "Claude", TokenEndpointAuthMethod: "private_key_jwt",
		GrantTypes: []string{"authorization_code", "refresh_token", "client_credentials"}, ResponseTypes: []string{"code", "token"},
		RedirectURIs: []string{"claude://oauth/callback", "https://claude.example/api/mcp/auth_callback", "https://claude.example/api/mcp/auth_callback"}}
	if err := checkClientMetadata(&meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.RedirectURIs) != 1 || meta.RedirectURIs[0] != "https://claude.example/api/mcp/auth_callback" {
		t.Errorf("redirect URIs: %v", meta.RedirectURIs)
	}
	none := ClientRegistration{RedirectURIs: []string{"myapp://cb", "http://example.org/cb"}}
	if err := checkClientMetadata(&none); err == nil {
		t.Error("client without a usable redirect URI accepted")
	}
}
