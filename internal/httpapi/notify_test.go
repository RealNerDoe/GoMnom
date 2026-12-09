// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"sync"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

type captureMail struct {
	mu   sync.Mutex
	sent []notify.Mail
}

func (c *captureMail) Send(_ context.Context, _ string, m notify.Mail) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sent = append(c.sent, m)
	return nil
}

type nopPush struct{}

func (nopPush) Send(context.Context, notify.Subscription, notify.Message, string) error { return nil }

func pushKeys(t *testing.T) map[string]string {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return map[string]string{"p256dh": base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(auth)}
}

func TestNotificationsThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	mail := &captureMail{}
	e.svc.ConfigureNotifications(service.NotifyConfig{Enabled: true, UI: true, PublicURL: "https://meals.example.org", Push: nopPush{}, VAPIDPublic: "BPub", Mail: mail})
	_, h := e.owner("anna@example.org")
	e.join(h.ID, "ben@example.org", household.RoleMember)
	anna, ben := e.signedIn("anna@example.org"), e.signedIn("ben@example.org")

	me := decodeJSON[MyNotifications](t, anna.do("GET", "/api/v1/me/notifications", nil, nil))
	if !me.PushAvailable || !me.MailAvailable || me.VapidPublicKey == nil || *me.VapidPublicKey != "BPub" || me.EmailVerifiedAt != nil {
		t.Fatalf("me: %+v", me)
	}
	if rr := anna.do("PUT", "/api/v1/me/notifications", map[string]any{"emailEnabled": true, "quietHours": map[string]string{"start": "22:00", "end": "7:00"}}, nil); rr.Code != 400 && rr.Code != 422 {
		t.Fatalf("bad quiet hours: %d", rr.Code)
	}
	me = decodeJSON[MyNotifications](t, anna.do("PUT", "/api/v1/me/notifications",
		map[string]any{"emailEnabled": false, "quietHours": map[string]string{"start": "22:00", "end": "07:00"}}, nil))
	if me.EmailEnabled || me.QuietHours == nil || me.QuietHours.End != "07:00" {
		t.Fatalf("prefs: %+v", me)
	}

	if rr := anna.do("POST", "/api/v1/me/push-devices", map[string]any{"endpoint": "http://push.example.org/x", "keys": pushKeys(t)}, nil); rr.Code != 422 {
		t.Fatalf("http endpoint: %d", rr.Code)
	}
	rr := anna.do("POST", "/api/v1/me/push-devices", map[string]any{"endpoint": "https://push.example.org/anna", "keys": pushKeys(t), "label": "Laptop"}, nil)
	if rr.Code != 201 {
		t.Fatalf("add device: %d %s", rr.Code, rr.Body)
	}
	device := decodeJSON[PushDevice](t, rr)
	if rr := ben.do("DELETE", "/api/v1/me/push-devices/"+device.Id, nil, nil); rr.Code != 404 {
		t.Fatalf("someone else's device: %d", rr.Code)
	}
	if rr := anna.do("DELETE", "/api/v1/me/push-devices/"+device.Id, nil, nil); rr.Code != 204 {
		t.Fatalf("remove device: %d", rr.Code)
	}

	// The link only confirms the address; it needs no session.
	if rr := anna.do("POST", "/api/v1/me/email-verification", nil, nil); rr.Code != 204 {
		t.Fatalf("verification: %d %s", rr.Code, rr.Body)
	}
	var text string
	for _, m := range mail.sent {
		if strings.Contains(m.Text, "/verify-email#") {
			text = m.Text
		}
	}
	token := strings.Fields(text[strings.Index(text, "#")+1:])[0]
	if rr := e.client().do("POST", "/api/v1/auth/email-verification/confirm", map[string]string{"token": token}, nil); rr.Code != 204 {
		t.Fatalf("confirm: %d %s", rr.Code, rr.Body)
	}
	if rr := e.client().do("POST", "/api/v1/auth/email-verification/confirm", map[string]string{"token": token}, nil); rr.Code != 404 {
		t.Fatalf("reuse: %d", rr.Code)
	}

	base := "/api/v1/households/" + h.ID + "/notifications"
	rr = anna.do("GET", base, nil, nil)
	settings := decodeJSON[HouseholdNotifications](t, rr)
	if settings.Events["plan.needs_attention"].Audience != "managers" || !settings.LinksAvailable || rr.Header().Get("ETag") != `"v0"` {
		t.Fatalf("defaults: %+v", settings)
	}
	change := map[string]any{"events": map[string]any{"voting.reminder": map[string]any{"push": true, "email": true, "audience": "all"}}}
	if rr := ben.do("PUT", base, change, map[string]string{"If-Match": `"v0"`}); rr.Code != 403 {
		t.Fatalf("member changing settings: %d", rr.Code)
	}
	if rr := anna.do("PUT", base, change, nil); rr.Code != 428 {
		t.Fatalf("without If-Match: %d", rr.Code)
	}
	rr = anna.do("PUT", base, change, map[string]string{"If-Match": `"v0"`})
	if rr.Code != 200 || rr.Header().Get("ETag") != `"v1"` || !decodeJSON[HouseholdNotifications](t, rr).Events["voting.reminder"].Email {
		t.Fatalf("save: %d %s", rr.Code, rr.Body)
	}

	// Invitations can be mailed; the link travels only in the mail.
	inv := decodeJSON[InvitationCreated](t, anna.do("POST", "/api/v1/households/"+h.ID+"/invitations",
		map[string]any{"role": "member", "email": "carla@example.org"}, nil))
	last := mail.sent[len(mail.sent)-1]
	if inv.EmailSent == nil || !*inv.EmailSent || !strings.Contains(last.Text, "https://meals.example.org/invite#"+inv.Token) || !strings.Contains(last.Subject, "anna") {
		t.Fatalf("invitation mail: %+v %+v", inv, last)
	}
	e.svc.ConfigureNotifications(service.NotifyConfig{Enabled: true})
	inv = decodeJSON[InvitationCreated](t, anna.do("POST", "/api/v1/households/"+h.ID+"/invitations",
		map[string]any{"role": "member", "email": "dora@example.org"}, nil))
	if inv.EmailSent == nil || *inv.EmailSent || inv.EmailError == nil || inv.Token == "" {
		t.Fatalf("without e-mail: %+v", inv)
	}
	if rr := anna.do("POST", "/api/v1/me/email-verification", nil, nil); rr.Code != 409 {
		t.Fatalf("verification without e-mail: %d", rr.Code)
	}
}

// Invitation mails are limited and never use the request's Host header.
func TestInvitationMailLimits(t *testing.T) {
	e := newEnv(t)
	mail := &captureMail{}
	e.svc.ConfigureNotifications(service.NotifyConfig{Enabled: true, Mail: mail})
	_, h := e.owner("anna@example.org")
	anna := e.signedIn("anna@example.org")
	base := "/api/v1/households/" + h.ID + "/invitations"
	inv := decodeJSON[InvitationCreated](t, anna.do("POST", base, map[string]any{"role": "member", "email": "x@example.org"}, nil))
	if *inv.EmailSent || !strings.Contains(*inv.EmailError, "PUBLIC_BASE_URL") || len(mail.sent) != 0 {
		t.Fatalf("without public URL: %+v", inv)
	}
	e.svc.ConfigureNotifications(service.NotifyConfig{Enabled: true, PublicURL: "https://meals.example.org", Mail: mail})
	sent := 0
	for i := range 12 {
		inv = decodeJSON[InvitationCreated](t, anna.do("POST", base, map[string]any{"role": "member", "email": "x@example.org"}, map[string]string{"Host": "evil.example"}))
		if *inv.EmailSent {
			sent++
		} else if i < 10 {
			t.Fatalf("mail %d refused: %v", i, *inv.EmailError)
		}
	}
	if sent != 10 || strings.Contains(mail.sent[0].Text, "evil.example") {
		t.Fatalf("sent %d: %q", sent, mail.sent[0].Text)
	}
	for range 20 {
		anna.do("POST", base, map[string]any{"role": "member"}, nil)
	}
	if rr := anna.do("POST", base, map[string]any{"role": "member"}, nil); rr.Code != 409 || problemType(t, rr) != ProblemQuota {
		t.Fatalf("open invitation cap: %d %s", rr.Code, rr.Body)
	}
}
