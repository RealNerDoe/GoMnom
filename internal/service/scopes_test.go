// SPDX-License-Identifier: MPL-2.0

package service

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The scope lists must move together: a scope missing in one of them is
// silently unavailable somewhere (ADR 0018 shipped twice with such gaps).
func TestScopeListsAgree(t *testing.T) {
	spec, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The Scope schema: "    Scope:" followed by its enum line.
	m := regexp.MustCompile(`(?m)^    Scope:\n(?:      .*\n)*?      enum: \[([^\]]*)\]`).FindSubmatch(spec)
	if m == nil {
		t.Fatal("Scope enum not found in api/openapi.yaml")
	}
	var api []string
	for _, s := range strings.Split(string(m[1]), ",") {
		api = append(api, strings.Trim(strings.TrimSpace(s), `"`))
	}
	if !slices.Equal(api, Scopes) {
		t.Errorf("api/openapi.yaml Scope enum %v differs from service.Scopes %v", api, Scopes)
	}
	for _, sc := range MCPScopes {
		if !slices.Contains(Scopes, sc) {
			t.Errorf("MCP scope %s is not a service account scope", sc)
		}
	}
	// Owners may grant every MCP scope to an app.
	if got := allowedScopes("owner"); !slices.Equal(got, MCPScopes) {
		t.Errorf("owner may grant %v, want all of %v", got, MCPScopes)
	}
}
