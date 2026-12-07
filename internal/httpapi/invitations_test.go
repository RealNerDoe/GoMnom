// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

func createInvitation(t *testing.T, c *client, householdID string, body map[string]any) (int, InvitationCreated) {
	t.Helper()
	rr := c.do("POST", "/api/v1/households/"+householdID+"/invitations", body, nil)
	var out InvitationCreated
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return rr.Code, out
}

func TestInvitationRegistrationFlow(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	owner := e.signedIn("anna@example.org")

	code, inv := createInvitation(t, owner, h.ID, map[string]any{"role": "member", "label": "Ben"})
	if code != 201 || inv.Token == "" || !strings.HasSuffix(inv.Url, "/invite#"+inv.Token) || inv.Invitation.Label != "Ben" {
		t.Fatalf("create: %d %+v", code, inv)
	}
	if !strings.HasPrefix(inv.Url, "http://localhost/") {
		t.Fatalf("link origin: %s", inv.Url)
	}
	days := inv.Invitation.ExpiresAt.Sub(inv.Invitation.CreatedAt)
	if days < 7*24*time.Hour-time.Minute || days > 7*24*time.Hour+time.Minute {
		t.Fatalf("default expiry: %v", days)
	}

	anon := e.client()
	rr := anon.do("POST", "/api/v1/invitations/preview", map[string]string{"token": inv.Token}, nil)
	var prev InvitationPreview
	_ = json.Unmarshal(rr.Body.Bytes(), &prev)
	if rr.Code != 200 || prev.HouseholdName != h.Name || prev.InvitedBy != "anna" || prev.Role != "member" {
		t.Fatalf("preview: %d %s", rr.Code, rr.Body)
	}

	reg := map[string]any{"token": inv.Token, "email": "ben@example.org", "displayName": "Ben", "password": "a long password!", "locale": "de"}
	if rr := anon.do("POST", "/api/v1/invitations/register", map[string]any{"token": inv.Token, "email": "ben@example.org", "displayName": "Ben", "password": "short"}, nil); rr.Code != 422 {
		t.Fatalf("weak password: %d", rr.Code)
	}
	rr = anon.do("POST", "/api/v1/invitations/register", reg, nil)
	if rr.Code != 200 || anon.cookie == nil {
		t.Fatalf("register: %d %s", rr.Code, rr.Body)
	}
	var me Me
	_ = json.Unmarshal(rr.Body.Bytes(), &me)
	if len(me.Households) != 1 || me.Households[0].Id != h.ID || me.Households[0].Role != "member" || me.User.Locale != "de" {
		t.Fatalf("me after register: %+v", me)
	}

	// The link is used up: neither preview nor a second registration work.
	if rr := e.client().do("POST", "/api/v1/invitations/preview", map[string]string{"token": inv.Token}, nil); rr.Code != 410 || problemType(t, rr) != ProblemInvitationInvalid {
		t.Fatalf("preview of used invitation: %d", rr.Code)
	}
	reg["email"] = "carl@example.org"
	if rr := e.client().do("POST", "/api/v1/invitations/register", reg, nil); rr.Code != 410 {
		t.Fatalf("second registration: %d", rr.Code)
	}
	// The new member signs in with the chosen password.
	if rr := e.client().login("ben@example.org", "a long password!"); rr.Code != 200 {
		t.Fatalf("login of registered member: %d", rr.Code)
	}
}

func TestInvitationAcceptByExistingUser(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	e.owner("ben@example.org") // has his own household already
	owner := e.signedIn("anna@example.org")
	ben := e.signedIn("ben@example.org")

	_, inv := createInvitation(t, owner, h.ID, map[string]any{"role": "admin"})
	rr := ben.do("POST", "/api/v1/invitations/accept", map[string]string{"token": inv.Token}, nil)
	var me Me
	_ = json.Unmarshal(rr.Body.Bytes(), &me)
	if rr.Code != 200 || len(me.Households) != 2 {
		t.Fatalf("accept: %d %s", rr.Code, rr.Body)
	}
	_, again := createInvitation(t, owner, h.ID, map[string]any{"role": "member"})
	if rr := ben.do("POST", "/api/v1/invitations/accept", map[string]string{"token": again.Token}, nil); rr.Code != 409 || problemType(t, rr) != ProblemAlreadyMember {
		t.Fatalf("accept twice: %d", rr.Code)
	}
	if rr := e.client().do("POST", "/api/v1/invitations/accept", map[string]string{"token": again.Token}, nil); rr.Code != 401 {
		t.Fatalf("accept without session: %d", rr.Code)
	}
}

func TestInvitationRulesRevokeAndExpiry(t *testing.T) {
	e := newEnv(t)
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "ada@example.org", household.RoleAdmin)
	e.join(h.ID, "carl@example.org", household.RoleMember)
	owner, admin, member := e.signedIn("anna@example.org"), e.signedIn("ada@example.org"), e.signedIn("carl@example.org")

	if code, _ := createInvitation(t, admin, h.ID, map[string]any{"role": "admin"}); code != 403 {
		t.Fatalf("admin inviting an admin: %d", code)
	}
	if code, _ := createInvitation(t, admin, h.ID, map[string]any{"role": "member"}); code != 201 {
		t.Fatalf("admin inviting a member: %d", code)
	}
	if code, _ := createInvitation(t, member, h.ID, map[string]any{"role": "member"}); code != 403 {
		t.Fatalf("member inviting: %d", code)
	}
	if code, _ := createInvitation(t, owner, h.ID, map[string]any{"role": "member", "expiresInDays": 31}); code != 422 {
		t.Fatalf("expiry above 30 days: %d", code)
	}

	_, inv := createInvitation(t, owner, h.ID, map[string]any{"role": "member", "expiresInDays": 1})
	rr := owner.do("GET", "/api/v1/households/"+h.ID+"/invitations", nil, nil)
	var list InvitationList
	_ = json.Unmarshal(rr.Body.Bytes(), &list)
	if rr.Code != 200 || len(list.Items) != 2 || strings.Contains(rr.Body.String(), inv.Token) {
		t.Fatalf("list must show open invitations without tokens: %d %s", rr.Code, rr.Body)
	}
	if rr := member.do("GET", "/api/v1/households/"+h.ID+"/invitations", nil, nil); rr.Code != 403 {
		t.Fatalf("member listing invitations: %d", rr.Code)
	}
	if rr := owner.do("DELETE", "/api/v1/households/"+h.ID+"/invitations/"+inv.Invitation.Id, nil, nil); rr.Code != 204 {
		t.Fatalf("revoke: %d", rr.Code)
	}
	if rr := e.client().do("POST", "/api/v1/invitations/preview", map[string]string{"token": inv.Token}, nil); rr.Code != 410 {
		t.Fatalf("revoked invitation: %d", rr.Code)
	}

	_, old := createInvitation(t, owner, h.ID, map[string]any{"role": "member", "expiresInDays": 1})
	if _, err := e.db.W.Exec(`UPDATE invitations SET expires_at = ? WHERE id = ?`, time.Now().Add(-time.Minute).UnixMilli(), old.Invitation.Id); err != nil {
		t.Fatal(err)
	}
	if rr := e.client().do("POST", "/api/v1/invitations/preview", map[string]string{"token": old.Token}, nil); rr.Code != 410 {
		t.Fatalf("expired invitation: %d", rr.Code)
	}
	if rr := e.client().do("POST", "/api/v1/invitations/preview", map[string]string{"token": "made-up"}, nil); rr.Code != 410 {
		t.Fatalf("unknown token: %d", rr.Code)
	}
}

func TestInvitationGuessingIsRateLimited(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	limited := false
	for i := 0; i < 30; i++ {
		rr := c.do("POST", "/api/v1/invitations/preview", map[string]string{"token": "guess"}, nil)
		if rr.Code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("token guessing is not rate limited")
	}
}

func TestTransferOwnershipAndDeleteHousehold(t *testing.T) {
	e := newEnv(t)
	anna, h := e.owner("anna@example.org")
	carl := e.join(h.ID, "carl@example.org", household.RoleMember)
	owner, member := e.signedIn("anna@example.org"), e.signedIn("carl@example.org")
	base := "/api/v1/households/" + h.ID

	if rr := member.do("POST", base+"/transfer-ownership", map[string]string{"userId": anna.ID}, nil); rr.Code != 403 {
		t.Fatalf("member transferring: %d", rr.Code)
	}
	if rr := owner.do("POST", base+"/transfer-ownership", map[string]string{"userId": carl.ID}, nil); rr.Code != 204 {
		t.Fatalf("transfer: %d %s", rr.Code, rr.Body)
	}
	rr := owner.do("GET", base, nil, nil)
	if !strings.Contains(rr.Body.String(), `"myRole":"admin"`) {
		t.Fatalf("previous owner should be admin: %s", rr.Body)
	}
	if rr := owner.do("DELETE", base, nil, nil); rr.Code != 403 {
		t.Fatalf("admin deleting household: %d", rr.Code)
	}

	// Deleting needs a recent sign-in.
	if _, err := e.db.W.Exec(`UPDATE sessions SET authenticated_at = ?`, time.Now().Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if rr := member.do("DELETE", base, nil, nil); rr.Code != 403 || problemType(t, rr) != ProblemReauthRequired {
		t.Fatalf("delete without recent sign-in: %d", rr.Code)
	}
	member.do("POST", "/api/v1/auth/reauthenticate", map[string]string{"password": testPassword}, nil)
	if rr := member.do("DELETE", base, nil, nil); rr.Code != 204 {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body)
	}
	if rr := owner.do("GET", base, nil, nil); rr.Code != 404 {
		t.Fatalf("household still visible: %d", rr.Code)
	}
	var n int
	if err := e.db.R.QueryRow(`SELECT count(*) FROM memberships WHERE household_id = ?`, h.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("memberships left: %d %v", n, err)
	}
}
