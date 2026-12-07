// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/selection"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

type sentPush struct {
	endpoint string
	msg      notify.Message
}

// stubPush records messages; endpoints listed in fail answer with the
// given error.
type stubPush struct {
	mu   sync.Mutex
	sent []sentPush
	fail map[string]error
}

func (p *stubPush) Send(_ context.Context, s notify.Subscription, m notify.Message, _ string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.fail[s.Endpoint]; err != nil {
		return err
	}
	p.sent = append(p.sent, sentPush{s.Endpoint, m})
	return nil
}

type sentMail struct {
	to   string
	mail notify.Mail
}

type stubMail struct {
	mu   sync.Mutex
	sent []sentMail
	err  error
}

func (m *stubMail) Send(_ context.Context, to string, mail notify.Mail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, sentMail{to, mail})
	return nil
}

func (m *stubMail) count() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.sent) }

func (p *stubPush) count() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.sent) }

func (e *cycleEnv) enableNotify(linkBase string, ui bool) (*stubPush, *stubMail) {
	push, mail := &stubPush{fail: map[string]error{}}, &stubMail{}
	e.svc.ConfigureNotifications(NotifyConfig{Enabled: true, UI: ui, LinkBase: linkBase, PublicURL: "https://meals.example.org", Push: push, VAPIDPublic: "test", Mail: mail})
	return push, mail
}

// device registers a push subscription with valid keys for a member.
func (e *cycleEnv) device(user, endpoint string) storage.PushSubscription {
	e.t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		e.t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	d, err := e.svc.AddPushDevice(e.ctx, user, notify.Subscription{Endpoint: endpoint, P256dh: base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()),
		Auth: base64.RawURLEncoding.EncodeToString(auth)}, "Browser")
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *cycleEnv) verify(user string) {
	e.t.Helper()
	if _, err := e.db.W.ExecContext(e.ctx, `UPDATE users SET email_verified_at = 1 WHERE id = ?`, user); err != nil {
		e.t.Fatal(err)
	}
}

func (e *cycleEnv) notifyOnce() int {
	e.t.Helper()
	n, err := e.svc.NotifyOnce(e.ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *cycleEnv) deliveries(event string) []storage.Notification {
	e.t.Helper()
	rows, err := e.db.R.QueryContext(e.ctx, `SELECT `+`id, COALESCE(outbox_id, 0), COALESCE(household_id, ''), user_id, channel, target, event,
		dedupe_key, title, body, path, status, attempts, next_attempt_at, deferred, last_error, created_at, sent_at FROM notifications WHERE event = ? ORDER BY id`, event)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []storage.Notification
	for rows.Next() {
		var n storage.Notification
		var next, c int64
		var deferred int
		var sent *int64
		if err := rows.Scan(&n.ID, &n.OutboxID, &n.HouseholdID, &n.UserID, &n.Channel, &n.Target, &n.Event, &n.DedupeKey, &n.Title, &n.Body,
			&n.Path, &n.Status, &n.Attempts, &next, &deferred, &n.LastError, &c, &sent); err != nil {
			e.t.Fatal(err)
		}
		n.Deferred = deferred == 1
		out = append(out, n)
	}
	return out
}

func TestNotificationsAfterTheVote(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	push, mail := e.enableNotify("https://meals.example.org", true)
	owner, member := e.members[0], e.members[1]
	e.device(owner, "https://push.example.org/owner")
	e.device(member, "https://push.example.org/member-phone")
	e.device(member, "https://push.example.org/member-laptop")
	e.verify(owner) // the member's address is not confirmed: no mail

	e.tick(at(2026, 12, 6, 9, 0))
	if n := e.notifyOnce(); n != 4 { // three devices plus the owner's mail
		t.Fatalf("voting opened: %d sent", n)
	}
	if push.count() != 3 || mail.count() != 1 || mail.sent[0].to != "owner@example.org" {
		t.Fatalf("push %d, mail %+v", push.count(), mail.sent)
	}
	m := mail.sent[0].mail
	if !strings.Contains(m.Subject, "Abstimmung KW 51 ist offen") || !strings.Contains(m.Text, "https://meals.example.org/vote/2026-W51") {
		t.Fatalf("mail: %+v", m)
	}
	if !strings.Contains(m.Text, "Di. 8. Dez., 18:00") {
		t.Fatalf("deadline in the household's time: %q", m.Text)
	}
	// Retries never duplicate: the outbox event is fanned out again.
	if _, err := e.db.W.ExecContext(e.ctx, `UPDATE outbox SET delivered_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if n := e.notifyOnce(); n != 0 || push.count() != 3 {
		t.Fatalf("second fan-out sent %d (push %d)", n, push.count())
	}

	// The reminder goes only to members who are not done, once.
	if _, err := e.svc.SetSubmitted(e.ctx, owner, e.hh, week, true); err != nil {
		t.Fatal(err)
	}
	e.tick(at(2026, 12, 8, 6, 0))
	e.tick(at(2026, 12, 8, 7, 0))
	e.notifyOnce()
	reminders := e.deliveries(notify.EventVotingReminder)
	if len(reminders) != 2 || reminders[0].UserID != member || reminders[1].UserID != member {
		t.Fatalf("reminders: %+v", reminders)
	}

	// Nothing personal in any message: no recipes, no votes, no tokens.
	e.voteAll(week, selection.Like)
	e.tick(at(2026, 12, 8, 18, 0))
	e.notifyOnce()
	for _, p := range push.sent {
		if strings.Contains(p.msg.Body+p.msg.Title, "Linsen") || strings.Contains(p.msg.Body, "gmn_") {
			t.Fatalf("message leaks content: %+v", p.msg)
		}
	}
	if len(e.deliveries(notify.EventPlanPublished)) != 4 {
		t.Fatalf("plan published: %+v", e.deliveries(notify.EventPlanPublished))
	}
}

func TestDeliveryFailuresAndExpiredDevices(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	push, mail := e.enableNotify("", true)
	mail.err = errors.New("smtp down")
	owner, member := e.members[0], e.members[1]
	e.verify(owner)
	gone := e.device(owner, "https://push.example.org/old")
	e.device(owner, "https://push.example.org/new")
	flaky := e.device(member, "https://push.example.org/flaky")
	push.fail["https://push.example.org/old"] = notify.ErrGone
	push.fail["https://push.example.org/flaky"] = errors.New("503")

	// Channels failing do not keep the cycle from moving on.
	e.tick(at(2026, 12, 6, 9, 0))
	if c := e.cycle(week); c.Status != storage.CycleVoting {
		t.Fatalf("status %s", c.Status)
	}
	if n := e.notifyOnce(); n != 1 {
		t.Fatalf("sent %d, want only the healthy device", n)
	}
	if push.sent[0].msg.URL != "/vote/2026-W51" {
		t.Fatalf("app-relative link without public URL: %q", push.sent[0].msg.URL)
	}
	if _, err := storage.GetPushSubscription(e.ctx, e.db.R, gone.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("expired device kept: %v", err)
	}
	var retry storage.Notification
	for _, n := range e.deliveries(notify.EventVotingOpened) {
		if n.Target == flaky.ID {
			retry = n
		}
	}
	if retry.Status != storage.NotifyPending || retry.Attempts != 1 {
		t.Fatalf("flaky device: %+v", retry)
	}
	// After the backoff the device works again: delivered exactly once.
	delete(push.fail, "https://push.example.org/flaky")
	e.clock.Set(at(2026, 12, 6, 9, 2))
	if n := e.notifyOnce(); n != 1 || push.count() != 2 {
		t.Fatalf("retry sent %d (push %d)", n, push.count())
	}
	// SMTP stays down: after five attempts the mail is given up.
	for i := range 6 {
		e.clock.Set(at(2026, 12, 6, 10+i*3, 0))
		e.notifyOnce()
	}
	for _, n := range e.deliveries(notify.EventVotingOpened) {
		if n.Channel == "email" && (n.Status != storage.NotifyFailed || n.Attempts != maxDeliveryAttempts) {
			t.Fatalf("mail: %+v", n)
		}
	}
}

func TestQuietHoursPostpone(t *testing.T) {
	e := newCycleEnv(t, 2, true)
	push, _ := e.enableNotify("", false)
	member := e.members[1]
	e.device(member, "https://push.example.org/m")
	if _, err := e.svc.SetNotificationPrefs(e.ctx, member, storage.NotificationPrefs{EmailEnabled: true, QuietStart: "22:00", QuietEnd: "07:00"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetNotificationPrefs(e.ctx, member, storage.NotificationPrefs{QuietStart: "25:00", QuietEnd: "07:00"}); err == nil {
		t.Fatal("invalid quiet hours accepted")
	}
	// The vote opens at 23:30 local time: inside the quiet hours.
	if _, err := storage.InsertOutboxOnce(e.ctx, e.db.W, e.hh, "cycle.voting_opened", "x", map[string]any{"week": week,
		"closes": at(2026, 12, 8, 18, 0)}, e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	e.clock.Set(at(2026, 12, 6, 23, 30))
	if n := e.notifyOnce(); n != 0 {
		t.Fatalf("sent during quiet hours: %d", n)
	}
	d := e.deliveries(notify.EventVotingOpened)
	if len(d) != 1 || !d[0].Deferred {
		t.Fatalf("not postponed: %+v", d)
	}
	e.clock.Set(at(2026, 12, 7, 6, 59))
	if e.notifyOnce() != 0 {
		t.Fatal("sent before the end")
	}
	e.clock.Set(at(2026, 12, 7, 7, 0))
	if e.notifyOnce() != 1 || push.sent[0].msg.URL != "" {
		t.Fatalf("after quiet hours: %+v (headless: no link)", push.sent)
	}
}

func TestEmailVerificationAndTest(t *testing.T) {
	e := newCycleEnv(t, 1, false)
	push, mail := e.enableNotify("", true)
	owner := e.members[0]
	if err := e.svc.RequestEmailVerification(e.ctx, owner); err != nil {
		t.Fatal(err)
	}
	text := mail.sent[0].mail.Text
	i := strings.Index(text, "/verify-email#")
	if i < 0 {
		t.Fatalf("no link: %q", text)
	}
	token := strings.Fields(text[i+len("/verify-email#"):])[0]
	if err := e.svc.ConfirmEmail(e.ctx, token); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ConfirmEmail(e.ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("token reused: %v", err)
	}
	st, err := e.svc.MyNotifications(e.ctx, owner)
	if err != nil || st.EmailVerified == nil {
		t.Fatalf("not verified: %v %+v", err, st)
	}

	e.device(owner, "https://push.example.org/o")
	// A test reaches every channel at once, also during quiet hours.
	if _, err := e.svc.SetNotificationPrefs(e.ctx, owner, storage.NotificationPrefs{EmailEnabled: true, QuietStart: "00:00", QuietEnd: "23:59"}); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.SendTestNotification(e.ctx, owner)
	if err != nil || n != 2 {
		t.Fatalf("test: %d %v", n, err)
	}
	e.notifyOnce()
	if push.count() != 1 || mail.count() != 2 || !strings.Contains(mail.sent[1].mail.Subject, "Testnachricht") {
		t.Fatalf("test delivered: push %d mail %+v", push.count(), mail.sent)
	}
	for range 4 {
		_, _ = e.svc.SendTestNotification(e.ctx, owner)
	}
	var limited *RateLimitedError
	if _, err := e.svc.SendTestNotification(e.ctx, owner); !errors.As(err, &limited) {
		t.Fatalf("test rate limit: %v", err)
	}
	if _, err := e.svc.AddPushDevice(e.ctx, owner, notify.Subscription{Endpoint: "http://10.0.0.1/x", P256dh: "a", Auth: "b"}, ""); err == nil {
		t.Fatal("plain http endpoint accepted")
	}
}

func TestDisabledNotificationsAndGenerationFailed(t *testing.T) {
	e := newCycleEnv(t, 1, true)
	push := &stubPush{fail: map[string]error{}}
	e.svc.ConfigureNotifications(NotifyConfig{Enabled: false, Push: push})
	e.device(e.members[0], "https://push.example.org/o")
	e.tick(at(2026, 12, 6, 9, 0))
	if e.notifyOnce() != 0 || len(e.deliveries(notify.EventVotingOpened)) != 0 {
		t.Fatal("sent while notifications are off")
	}

	// A failed recipe job tells owners and admins.
	e.svc.ConfigureNotifications(NotifyConfig{Enabled: true, UI: true, Push: push})
	e.svc.ConfigureAI(config.AIModeExternalAgent, nil, nil)
	j := storage.AIJob{ID: storage.NewID(), HouseholdID: e.hh, Kind: JobRecipeGenerate, Subject: "c", SchemaVersion: 1,
		Input: []byte(`{"week":"2026-W52"}`), MaxAttempts: 1, DeadlineAt: e.clock.Now().Add(time.Minute), CreatedAt: e.clock.Now()}
	if err := storage.InsertAIJob(e.ctx, e.db.W, j); err != nil {
		t.Fatal(err)
	}
	e.clock.Set(e.clock.Now().Add(2 * time.Minute))
	if err := e.svc.sweepAIJobs(e.ctx, e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	e.notifyOnce()
	if d := e.deliveries(notify.EventGenerationFailed); len(d) != 1 || d[0].Path != "/household/ai" {
		t.Fatalf("generation failed: %+v", d)
	}
}
