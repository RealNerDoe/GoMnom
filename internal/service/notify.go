// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/notify"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// PushSender delivers Web Push messages (notify.PushSender or a stub).
type PushSender interface {
	Send(ctx context.Context, s notify.Subscription, m notify.Message, tag string) error
}

// MailSender delivers e-mail (notify.SMTPSender or a stub).
type MailSender interface {
	Send(ctx context.Context, to string, m notify.Mail) error
}

// NotifyConfig is the instance's notification setup.
type NotifyConfig struct {
	Enabled  bool   // GOMNOM_NOTIFICATIONS_ENABLED
	UI       bool   // the PWA is served here: push links may be app-relative
	LinkBase string // absolute base for links; empty when unknown (headless without frontend URL)
	// PublicURL is GOMNOM_PUBLIC_BASE_URL: links in invitation and
	// confirmation mails only use it, never the request's Host header.
	PublicURL   string
	Push        PushSender
	VAPIDPublic string
	Mail        MailSender
}

type notifyRuntime struct {
	NotifyConfig
	wake        chan struct{}
	testLimit   *auth.Limiter
	verifyLimit *auth.Limiter
	inviteLimit *auth.Limiter // invitation mails per household and per member
}

// Delivery limits.
const (
	maxDeliveryAttempts = 5
	deliveryLease       = 10 * time.Minute // a crashed attempt is retried after this
	notifierIdle        = 5 * time.Second
	maxPushDevices      = 20
	verificationTTL     = 24 * time.Hour
	reminderBefore      = 12 * time.Hour
)

var deliveryBackoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

// Notification errors.
var (
	ErrChannelUnavailable = errors.New("this channel is not configured on the instance")
	ErrEmailNotVerified   = errors.New("the e-mail address is not confirmed")
	ErrNoPublicURL        = errors.New("mails with links need GOMNOM_PUBLIC_BASE_URL")
)

// ConfigureNotifications sets the senders. Without a call nothing is sent.
func (s *Service) ConfigureNotifications(c NotifyConfig) {
	s.notifyCfg.NotifyConfig = c
}

func (s *Service) wakeNotifier() {
	select {
	case s.notifyCfg.wake <- struct{}{}:
	default:
	}
}

// ---- household settings ------------------------------------------------

// Audiences of an event.
const (
	AudienceAll      = "all"
	AudienceManagers = "managers"
)

// EventSetting says how an event reaches whom.
type EventSetting struct {
	Push     bool   `json:"push"`
	Email    bool   `json:"email"`
	Audience string `json:"audience"`
}

// NotificationSettings maps events to their setting.
type NotificationSettings map[string]EventSetting

// DefaultNotificationSettings: everyone hears about votes and plans,
// owners and admins about problems; reminders and AI only by push.
func DefaultNotificationSettings() NotificationSettings {
	return NotificationSettings{
		notify.EventVotingOpened:       {Push: true, Email: true, Audience: AudienceAll},
		notify.EventVotingReminder:     {Push: true, Email: false, Audience: AudienceAll},
		notify.EventRunoffOpened:       {Push: true, Email: true, Audience: AudienceAll},
		notify.EventPlanPublished:      {Push: true, Email: true, Audience: AudienceAll},
		notify.EventPlanNeedsAttention: {Push: true, Email: true, Audience: AudienceManagers},
		notify.EventCookingCanceled:    {Push: true, Email: false, Audience: AudienceAll},
		notify.EventRatingRequested:    {Push: true, Email: false, Audience: AudienceAll},
		notify.EventGenerationFailed:   {Push: true, Email: false, Audience: AudienceManagers},
	}
}

func loadNotificationSettings(ctx context.Context, q storage.Querier, hh string) (NotificationSettings, int64, error) {
	raw, version, err := storage.GetNotificationSettings(ctx, q, hh)
	settings := DefaultNotificationSettings()
	if err != nil || raw == nil {
		return settings, version, err
	}
	var saved NotificationSettings
	if err := json.Unmarshal(raw, &saved); err != nil {
		return settings, version, err
	}
	for k, v := range saved {
		if _, known := settings[k]; known {
			settings[k] = v
		}
	}
	return settings, version, nil
}

// HouseholdNotifications returns the household's settings (members).
func (s *Service) HouseholdNotifications(ctx context.Context, userID, hh string) (NotificationSettings, int64, error) {
	if _, err := s.membership(ctx, s.db.R, hh, userID, household.PermRead); err != nil {
		return nil, 0, err
	}
	return loadNotificationSettings(ctx, s.db.R, hh)
}

// SetHouseholdNotifications stores the settings (owners and admins).
func (s *Service) SetHouseholdNotifications(ctx context.Context, userID, hh string, pre Precondition, in NotificationSettings) (NotificationSettings, int64, error) {
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, hh, userID, household.PermUpdateProfile); err != nil {
			return err
		}
		var e ValidationError
		for event, v := range in {
			if !slices.Contains(notify.Events, event) {
				e.Fields = append(e.Fields, FieldError{"/events/" + event, "unknown event"})
			} else if v.Audience != AudienceAll && v.Audience != AudienceManagers {
				e.Fields = append(e.Fields, FieldError{"/events/" + event + "/audience", "must be all or managers"})
			}
		}
		if len(e.Fields) > 0 {
			return &e
		}
		cur, version, err := loadNotificationSettings(ctx, tx, hh)
		if err != nil {
			return err
		}
		if err := pre.check(version); err != nil {
			return err
		}
		for k, v := range in {
			cur[k] = v
		}
		raw, err := json.Marshal(cur)
		if err != nil {
			return err
		}
		if err := storage.SaveNotificationSettings(ctx, tx, hh, raw, version, userID, now); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrVersionMismatch
			}
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: hh, ActorUserID: userID, Action: "notifications.settings_changed",
			TargetType: "household", TargetID: hh, CreatedAt: now})
	})
	if err != nil {
		return nil, 0, err
	}
	return loadNotificationSettings(ctx, s.db.R, hh)
}

// ---- member settings ------------------------------------------------------

// NotificationStatus is a member's view of their notifications.
type NotificationStatus struct {
	Prefs         storage.NotificationPrefs
	Email         string
	EmailVerified *time.Time
	MailAvailable bool
	PushAvailable bool
	VAPIDPublic   string
	Devices       []storage.PushSubscription
	Recent        []storage.Notification
}

// MyNotifications returns a member's settings, devices and recent
// deliveries.
func (s *Service) MyNotifications(ctx context.Context, userID string) (NotificationStatus, error) {
	var st NotificationStatus
	u, err := storage.GetUser(ctx, s.db.R, userID)
	if err != nil {
		return st, err
	}
	st.Email = u.Email
	if st.EmailVerified, err = storage.EmailVerifiedAt(ctx, s.db.R, userID); err != nil {
		return st, err
	}
	if st.Prefs, err = storage.GetNotificationPrefs(ctx, s.db.R, userID); err != nil {
		return st, err
	}
	c := s.notifyCfg
	st.MailAvailable, st.PushAvailable, st.VAPIDPublic = c.Mail != nil, c.Push != nil, c.VAPIDPublic
	if st.Devices, err = storage.UserPushSubscriptions(ctx, s.db.R, userID); err != nil {
		return st, err
	}
	st.Recent, err = storage.UserNotifications(ctx, s.db.R, userID, 20)
	return st, err
}

func parseClock(v string) (int, bool) {
	h, m, ok := strings.Cut(v, ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

// SetNotificationPrefs stores a member's e-mail switch and quiet hours.
func (s *Service) SetNotificationPrefs(ctx context.Context, userID string, p storage.NotificationPrefs) (NotificationStatus, error) {
	p.QuietStart, p.QuietEnd = strings.TrimSpace(p.QuietStart), strings.TrimSpace(p.QuietEnd)
	var e ValidationError
	if (p.QuietStart == "") != (p.QuietEnd == "") {
		e.Fields = append(e.Fields, FieldError{"/quietHours", "set start and end, or neither"})
	}
	for field, v := range map[string]string{"/quietHours/start": p.QuietStart, "/quietHours/end": p.QuietEnd} {
		if _, ok := parseClock(v); v != "" && !ok {
			e.Fields = append(e.Fields, FieldError{field, "must be a time such as 22:00"})
		}
	}
	if len(e.Fields) > 0 {
		return NotificationStatus{}, &e
	}
	if err := storage.SaveNotificationPrefs(ctx, s.db.W, userID, p, s.now()); err != nil {
		return NotificationStatus{}, err
	}
	return s.MyNotifications(ctx, userID)
}

// quietUntil returns when quiet hours end if t lies inside them.
func quietUntil(t time.Time, p storage.NotificationPrefs, loc *time.Location) (time.Time, bool) {
	start, ok1 := parseClock(p.QuietStart)
	end, ok2 := parseClock(p.QuietEnd)
	if !ok1 || !ok2 || start == end {
		return t, false
	}
	local := t.In(loc)
	m := local.Hour()*60 + local.Minute()
	inside := m >= start && m < end
	if start > end { // over midnight, e.g. 22:00-07:00
		inside = m >= start || m < end
	}
	if !inside {
		return t, false
	}
	until := time.Date(local.Year(), local.Month(), local.Day(), end/60, end%60, 0, 0, loc)
	if !until.After(local) {
		until = time.Date(local.Year(), local.Month(), local.Day()+1, end/60, end%60, 0, 0, loc)
	}
	return until.UTC(), true
}

// AddPushDevice stores the browser's push subscription for a member.
func (s *Service) AddPushDevice(ctx context.Context, userID string, sub notify.Subscription, label string) (storage.PushSubscription, error) {
	if s.notifyCfg.Push == nil {
		return storage.PushSubscription{}, ErrChannelUnavailable
	}
	if err := notify.ValidateSubscription(sub); err != nil {
		return storage.PushSubscription{}, invalid("/endpoint", err.Error())
	}
	label = truncate(strings.Join(strings.Fields(label), " "), 80)
	var saved storage.PushSubscription
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		devices, err := storage.UserPushSubscriptions(ctx, tx, userID)
		if err != nil {
			return err
		}
		known := slices.ContainsFunc(devices, func(d storage.PushSubscription) bool { return d.Endpoint == sub.Endpoint })
		if !known && len(devices) >= maxPushDevices {
			return invalid("", fmt.Sprintf("at most %d devices; remove an old one first", maxPushDevices))
		}
		saved, err = storage.SavePushSubscription(ctx, tx, storage.PushSubscription{ID: storage.NewID(), UserID: userID, Endpoint: sub.Endpoint,
			P256dh: sub.P256dh, Auth: sub.Auth, Label: label, CreatedAt: s.now()})
		return err
	})
	return saved, err
}

// RemovePushDevice removes one of the member's devices.
func (s *Service) RemovePushDevice(ctx context.Context, userID, id string) error {
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		d, err := storage.GetPushSubscription(ctx, tx, id)
		if err != nil || d.UserID != userID {
			return ErrNotFound
		}
		return storage.DeletePushSubscription(ctx, tx, id, "device removed")
	})
}

// SendTestNotification sends a test to all of the member's channels at
// once, ignoring quiet hours. It returns the number of deliveries.
func (s *Service) SendTestNotification(ctx context.Context, userID string) (int, error) {
	if ok, wait := s.notifyCfg.testLimit.Allow(userID); !ok {
		return 0, &RateLimitedError{Wait: wait}
	}
	u, err := storage.GetUser(ctx, s.db.R, userID)
	if err != nil {
		return 0, err
	}
	st, err := s.MyNotifications(ctx, userID)
	if err != nil {
		return 0, err
	}
	now := s.now()
	msg := notify.Render(notify.EventTest, u.Locale, notify.Data{})
	n := 0
	add := func(channel, target string) error {
		ok, err := storage.InsertNotification(ctx, s.db.W, storage.Notification{ID: storage.NewID(), UserID: userID, Channel: channel,
			Target: target, Event: notify.EventTest, DedupeKey: fmt.Sprintf("test:%s:%s:%s:%d", userID, channel, target, now.UnixNano()),
			Title: msg.Title, Body: msg.Body, Path: "/account", NextAttemptAt: now, CreatedAt: now})
		if ok {
			n++
		}
		return err
	}
	if s.notifyCfg.Push != nil {
		for _, d := range st.Devices {
			if err := add("push", d.ID); err != nil {
				return n, err
			}
		}
	}
	if s.notifyCfg.Mail != nil && st.EmailVerified != nil && st.Prefs.EmailEnabled {
		if err := add("email", u.Email); err != nil {
			return n, err
		}
	}
	s.wakeNotifier()
	return n, nil
}

// RequestEmailVerification mails a confirmation link for the member's
// current address.
func (s *Service) RequestEmailVerification(ctx context.Context, userID string) error {
	if s.notifyCfg.Mail == nil {
		return ErrChannelUnavailable
	}
	if s.notifyCfg.PublicURL == "" {
		return ErrNoPublicURL
	}
	if ok, wait := s.notifyCfg.verifyLimit.Allow(userID); !ok {
		return &RateLimitedError{Wait: wait}
	}
	u, err := storage.GetUser(ctx, s.db.R, userID)
	if err != nil {
		return err
	}
	token := auth.NewToken("")
	now := s.now()
	if err := storage.InsertEmailVerification(ctx, s.db.W, auth.HashToken(token), userID, u.Email, now.Add(verificationTTL), now); err != nil {
		return err
	}
	return s.notifyCfg.Mail.Send(ctx, u.Email, notify.VerificationMail(u.Locale, s.notifyCfg.PublicURL+"/verify-email#"+token))
}

// ConfirmEmail uses a verification token. It needs no session: the link
// only confirms the address.
func (s *Service) ConfirmEmail(ctx context.Context, token string) error {
	if token == "" || len(token) > 200 {
		return ErrNotFound
	}
	var userID string
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		var err error
		userID, err = storage.ConfirmEmail(ctx, tx, auth.HashToken(token), s.now())
		return err
	})
	if err != nil {
		return err
	}
	return storage.InsertAudit(ctx, s.db.W, storage.AuditEvent{ActorUserID: userID, Action: "account.email_verified", TargetType: "user",
		TargetID: userID, CreatedAt: s.now()})
}

// SendInvitationMail mails an invitation link (owners and admins, right
// after creating the invitation). The token only travels in the mail.
// Limited per household and per member, so an instance cannot be used to
// send mass mail.
func (s *Service) SendInvitationMail(ctx context.Context, actorID, hh, to, token string, expires time.Time) error {
	if s.notifyCfg.Mail == nil {
		return ErrChannelUnavailable
	}
	if s.notifyCfg.PublicURL == "" {
		return ErrNoPublicURL
	}
	if _, err := s.membership(ctx, s.db.R, hh, actorID, household.PermManageMembers); err != nil {
		return err
	}
	for _, key := range []string{"hh:" + hh, "user:" + actorID} {
		if ok, wait := s.notifyCfg.inviteLimit.Allow(key); !ok {
			return &RateLimitedError{Wait: wait}
		}
	}
	link := s.notifyCfg.PublicURL + "/invite#" + token
	actor, err := storage.GetUser(ctx, s.db.R, actorID)
	if err != nil {
		return err
	}
	h, loc, err := s.loadHousehold(ctx, s.db.R, hh)
	if err != nil {
		return err
	}
	return s.notifyCfg.Mail.Send(ctx, to, notify.InvitationMail(actor.Locale, actor.DisplayName, h.Name, link, expires.In(loc)))
}

// ---- dispatcher ---------------------------------------------------------

// outboxEvents maps internal outbox kinds to notification events.
var outboxEvents = map[string]string{
	"cycle.voting_opened":   notify.EventVotingOpened,
	"cycle.voting_resumed":  notify.EventVotingOpened,
	"voting.reminder":       notify.EventVotingReminder,
	"cycle.runoff_opened":   notify.EventRunoffOpened,
	"cycle.published":       notify.EventPlanPublished,
	"cycle.override":        notify.EventPlanPublished,
	"cycle.needs_attention": notify.EventPlanNeedsAttention,
	"plan.cooking_canceled": notify.EventCookingCanceled,
	"generation.failed":     notify.EventGenerationFailed,
	"rating.requested":      notify.EventRatingRequested,
}

// RunNotifier fans out outbox events and delivers notifications until
// ctx ends. Senders run outside every transaction: a slow or failing
// channel never blocks the cycle.
func (s *Service) RunNotifier(ctx context.Context) {
	for {
		if _, err := s.NotifyOnce(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "notifier", "error", err.Error())
		}
		t := time.NewTimer(notifierIdle)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-s.notifyCfg.wake:
			t.Stop()
		}
	}
}

// NotifyOnce fans out pending events and sends what is due; it returns
// the number of sent messages.
func (s *Service) NotifyOnce(ctx context.Context) (int, error) {
	if err := s.fanOut(ctx); err != nil {
		return 0, err
	}
	return s.deliver(ctx)
}

type outboxPayload struct {
	Week      string    `json:"week"`
	Closes    time.Time `json:"closes"`
	CycleID   string    `json:"cycleId"`
	NotBefore time.Time `json:"notBefore"` // deliver no earlier (e.g. rating requests at 20:00)
	UserIDs   []string  `json:"userIds"`   // only these members (e.g. who ate)
	// A cooking called off or restored.
	Date     string `json:"date"`
	Dish     string `json:"dish"`
	Mode     string `json:"mode"`
	NextDate string `json:"nextDate"`
}

func (s *Service) fanOut(ctx context.Context) error {
	for {
		events, err := storage.PendingOutbox(ctx, s.db.R, 50)
		if err != nil || len(events) == 0 {
			return err
		}
		for _, e := range events {
			if err := s.db.WithTx(ctx, func(tx *sql.Tx) error { return s.fanOutEvent(ctx, tx, e) }); err != nil {
				return fmt.Errorf("outbox %d: %w", e.ID, err)
			}
		}
	}
}

func (s *Service) fanOutEvent(ctx context.Context, tx *sql.Tx, e storage.OutboxEvent) error {
	now := s.now()
	if ok, err := storage.MarkOutboxDelivered(ctx, tx, e.ID, now); err != nil || !ok {
		return err
	}
	event, mapped := outboxEvents[e.Kind]
	if !mapped || !s.notifyCfg.Enabled {
		return nil
	}
	settings, _, err := loadNotificationSettings(ctx, tx, e.HouseholdID)
	if err != nil {
		return err
	}
	es := settings[event]
	if !es.Push && !es.Email {
		return nil
	}
	var p outboxPayload
	_ = json.Unmarshal(e.Payload, &p)
	h, loc, err := s.loadHousehold(ctx, tx, e.HouseholdID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	recipients, err := storage.NotificationRecipients(ctx, tx, e.HouseholdID)
	if err != nil {
		return err
	}
	done := map[string]bool{}
	if event == notify.EventVotingReminder && p.CycleID != "" {
		ballots, err := storage.ListBallots(ctx, tx, p.CycleID, 1)
		if err != nil {
			return err
		}
		for _, b := range ballots {
			done[b.UserID] = b.SubmittedAt != nil
		}
	}
	data := notify.Data{Household: h.Name, Week: p.Week, Closes: p.Closes.In(loc), Dish: p.Dish, Mode: p.Mode}
	if t, err := time.ParseInLocation(time.DateOnly, p.Date, loc); err == nil {
		data.Day = t
	}
	if t, err := time.ParseInLocation(time.DateOnly, p.NextDate, loc); err == nil {
		data.NextDay = t
	}
	path := notify.Path(event, p.Week)
	for _, r := range recipients {
		if es.Audience == AudienceManagers && r.Role != string(household.RoleOwner) && r.Role != string(household.RoleAdmin) || done[r.UserID] ||
			len(p.UserIDs) > 0 && !slices.Contains(p.UserIDs, r.UserID) {
			continue
		}
		msg := notify.Render(event, r.Locale, data)
		start := now
		if p.NotBefore.After(start) {
			start = p.NotBefore
		}
		when, deferred := quietUntil(start, r.Prefs, loc)
		add := func(channel, target string) error {
			_, err := storage.InsertNotification(ctx, tx, storage.Notification{ID: storage.NewID(), OutboxID: e.ID, HouseholdID: e.HouseholdID,
				UserID: r.UserID, Channel: channel, Target: target, Event: event, DedupeKey: fmt.Sprintf("o%d:%s:%s:%s", e.ID, r.UserID, channel, target),
				Title: msg.Title, Body: msg.Body, Path: path, NextAttemptAt: when, Deferred: deferred, CreatedAt: now})
			return err
		}
		if es.Push && s.notifyCfg.Push != nil {
			devices, err := storage.UserPushSubscriptions(ctx, tx, r.UserID)
			if err != nil {
				return err
			}
			for _, d := range devices {
				if err := add("push", d.ID); err != nil {
					return err
				}
			}
		}
		if es.Email && s.notifyCfg.Mail != nil && r.EmailVerified && r.Prefs.EmailEnabled {
			if err := add("email", r.Email); err != nil {
				return err
			}
		}
	}
	return nil
}

// link makes a deep link absolute, or app-relative for push when the PWA
// is served here. Without either, messages carry no link (headless mode
// without frontend URL): never a dead one.
func (s *Service) link(path string, push bool) string {
	switch {
	case path == "":
		return ""
	case s.notifyCfg.LinkBase != "":
		return s.notifyCfg.LinkBase + path
	case push && s.notifyCfg.UI:
		return path
	}
	return ""
}

func (s *Service) deliver(ctx context.Context) (int, error) {
	sent := 0
	for {
		now := s.now()
		due, err := storage.DueNotifications(ctx, s.db.R, now, 20)
		if err != nil || len(due) == 0 {
			return sent, err
		}
		progress := false
		for _, n := range due {
			ok, err := storage.ClaimNotification(ctx, s.db.W, n, now.Add(deliveryLease), now)
			if err != nil {
				return sent, err
			}
			if !ok {
				continue
			}
			progress = true
			n.Attempts++
			if s.deliverOne(ctx, n) {
				sent++
			}
		}
		if !progress {
			return sent, nil
		}
	}
}

// deliverOne sends one claimed delivery and records the outcome.
func (s *Service) deliverOne(ctx context.Context, n storage.Notification) bool {
	now := s.now()
	// Postponed messages may wait for hours: who left the household in
	// the meantime gets nothing more from it.
	if n.HouseholdID != "" {
		if _, err := storage.GetMembership(ctx, s.db.R, n.HouseholdID, n.UserID); errors.Is(err, storage.ErrNotFound) {
			_ = storage.FinishNotification(ctx, s.db.W, n.ID, storage.NotifyCanceled, "no longer a member", now, now)
			return false
		}
	}
	err := s.send(ctx, n)
	now = s.now()
	status, next, lastError := storage.NotifySent, now, ""
	switch {
	case err == nil:
	case errors.Is(err, notify.ErrGone):
		// The browser dropped the subscription: forget the device, keep going.
		status, lastError = storage.NotifyFailed, "subscription expired"
		if derr := storage.DeletePushSubscription(ctx, s.db.W, n.Target, "subscription expired"); derr != nil {
			s.log.ErrorContext(ctx, "remove push subscription", "error", derr.Error())
		}
	case notify.Retryable(err) && n.Attempts < maxDeliveryAttempts:
		status, lastError = storage.NotifyPending, truncate(err.Error(), 300)
		next = now.Add(deliveryBackoff[min(n.Attempts-1, len(deliveryBackoff)-1)])
	default:
		status, lastError = storage.NotifyFailed, truncate(err.Error(), 300)
	}
	if ferr := storage.FinishNotification(ctx, s.db.W, n.ID, status, lastError, next, now); ferr != nil {
		s.log.ErrorContext(ctx, "record delivery", "error", ferr.Error())
	}
	if n.Channel == "push" && !errors.Is(err, notify.ErrGone) {
		_ = storage.MarkPushResult(ctx, s.db.W, n.Target, lastError, now)
	}
	if err != nil {
		s.log.WarnContext(ctx, "notification not delivered", "channel", n.Channel, "event", n.Event, "attempt", n.Attempts, "error", lastError)
	}
	return err == nil
}

func (s *Service) send(ctx context.Context, n storage.Notification) error {
	switch n.Channel {
	case "push":
		if s.notifyCfg.Push == nil {
			return notify.ErrNotConfigured
		}
		d, err := storage.GetPushSubscription(ctx, s.db.R, n.Target)
		if errors.Is(err, storage.ErrNotFound) {
			return notify.ErrGone
		}
		if err != nil {
			return err
		}
		msg := notify.Message{Title: n.Title, Body: n.Body, URL: s.link(n.Path, true)}
		return s.notifyCfg.Push.Send(ctx, notify.Subscription{Endpoint: d.Endpoint, P256dh: d.P256dh, Auth: d.Auth}, msg, n.Event)
	case "email":
		if s.notifyCfg.Mail == nil {
			return notify.ErrNotConfigured
		}
		u, err := storage.GetUser(ctx, s.db.R, n.UserID)
		if err != nil {
			return err
		}
		msg := notify.Message{Title: n.Title, Body: n.Body, URL: s.link(n.Path, false)}
		return s.notifyCfg.Mail.Send(ctx, n.Target, notify.MailFromMessage(msg, notify.Footer(u.Locale)))
	}
	return notify.ErrNotConfigured
}

// ---- events the scheduler adds -------------------------------------------

// remindAt is when members who are not done are reminded; zero if the
// vote is too short for a reminder.
func remindAt(c storage.Cycle) time.Time {
	t := c.VotingClosesAt.Add(-reminderBefore)
	if !c.VotingOpensAt.Before(t) {
		return time.Time{}
	}
	return t
}

// queueReminder adds the voting reminder once per cycle when it is due.
func (s *Service) queueReminder(ctx context.Context, c storage.Cycle, now time.Time) error {
	at := remindAt(c)
	if at.IsZero() || now.Before(at) || !now.Before(c.VotingClosesAt) {
		return nil
	}
	_, err := storage.InsertOutboxOnce(ctx, s.db.W, c.HouseholdID, "voting.reminder", "reminder:"+c.ID,
		map[string]any{"week": c.Week, "closes": c.VotingClosesAt, "cycleId": c.ID}, now)
	return err
}

// generationFailed tells owners and admins that a recipe job ended
// without a result (the vote used the archive).
func generationFailed(ctx context.Context, tx *sql.Tx, j storage.AIJob, now time.Time) error {
	if j.Kind != JobRecipeGenerate || (j.Status != storage.JobFailed && j.Status != storage.JobExpired) {
		return nil
	}
	var in struct {
		Week string `json:"week"`
	}
	_ = json.Unmarshal(j.Input, &in)
	_, err := storage.InsertOutboxOnce(ctx, tx, j.HouseholdID, "generation.failed", "genfail:"+j.ID, map[string]any{"week": in.Week}, now)
	return err
}

// VAPIDKeys returns the instance's Web Push key pair: the configured
// private key, or the one generated on first start and kept in the
// database.
func (s *Service) VAPIDKeys(ctx context.Context, configured string) (private, public string, err error) {
	if configured != "" {
		public, err = notify.VAPIDPublicKey(configured)
		return configured, public, err
	}
	private, err = storage.InstanceSecret(ctx, s.db.R, "vapid_private")
	if errors.Is(err, storage.ErrNotFound) {
		var generated string
		if generated, _, err = notify.GenerateVAPIDKeys(); err != nil {
			return "", "", err
		}
		private, err = storage.PutInstanceSecret(ctx, s.db.W, "vapid_private", generated, s.now())
	}
	if err != nil {
		return "", "", err
	}
	public, err = notify.VAPIDPublicKey(private)
	return private, public, err
}

// LinksAvailable reports whether messages can link into the app.
func (s *Service) LinksAvailable() bool { return s.notifyCfg.LinkBase != "" || s.notifyCfg.UI }
