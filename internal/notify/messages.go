// SPDX-License-Identifier: MPL-2.0

package notify

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Events members can be notified about.
const (
	EventVotingOpened       = "voting.opened"
	EventVotingReminder     = "voting.reminder"
	EventRunoffOpened       = "runoff.opened"
	EventPlanPublished      = "plan.published"
	EventPlanNeedsAttention = "plan.needs_attention"
	EventRatingRequested    = "rating.requested"
	EventGenerationFailed   = "generation.failed"
	EventCookingCanceled    = "plan.cooking_canceled"
	EventTest               = "test"
)

// Events lists the configurable events in display order.
var Events = []string{EventVotingOpened, EventVotingReminder, EventRunoffOpened, EventPlanPublished, EventPlanNeedsAttention,
	EventCookingCanceled, EventRatingRequested, EventGenerationFailed}

// Data fills a message. Only what is needed: week and deadline, never
// votes, preferences or tokens.
type Data struct {
	Household string
	Week      string    // ISO week, e.g. 2026-W51
	Closes    time.Time // deadline in the household's time zone
	// A cooking called off or restored: the dish, its day, how, and the
	// day it moved to (next_day).
	Dish    string
	Day     time.Time
	Mode    string // skip, next_day or restored
	NextDay time.Time
}

var (
	weekdaysDE = [...]string{"So.", "Mo.", "Di.", "Mi.", "Do.", "Fr.", "Sa."}
	monthsDE   = [...]string{"Jan.", "Feb.", "März", "Apr.", "Mai", "Juni", "Juli", "Aug.", "Sep.", "Okt.", "Nov.", "Dez."}
)

// FormatTime renders a deadline for people, e.g. "Di., 8. Dez., 18:00" or
// "Tue, 8 Dec, 18:00".
func FormatTime(t time.Time, locale string) string {
	if locale == "de" {
		return fmt.Sprintf("%s %d. %s, %s", weekdaysDE[t.Weekday()], t.Day(), monthsDE[t.Month()-1], t.Format("15:04"))
	}
	return t.Format("Mon, 2 Jan, 15:04")
}

// FormatDay renders a day, e.g. "Mi., 23. Dez." or "Wed, 23 Dec".
func FormatDay(t time.Time, locale string) string {
	if locale == "de" {
		return fmt.Sprintf("%s %d. %s", weekdaysDE[t.Weekday()], t.Day(), monthsDE[t.Month()-1])
	}
	return t.Format("Mon, 2 Jan")
}

// weekLabel renders an ISO week as "KW 51" or "week 51".
func weekLabel(week, locale string) string {
	n := week
	if i := strings.Index(week, "-W"); i >= 0 {
		if v, err := strconv.Atoi(week[i+2:]); err == nil {
			n = strconv.Itoa(v)
		}
	}
	if locale == "de" {
		return "KW " + n
	}
	return "week " + n
}

// Path is the deep link of an event inside the PWA.
func Path(event, week string) string {
	switch event {
	case EventVotingOpened, EventVotingReminder, EventRunoffOpened, EventPlanNeedsAttention:
		return "/vote/" + week
	case EventPlanPublished, EventCookingCanceled:
		return "/plan/" + week
	case EventRatingRequested:
		return "/ratings"
	case EventGenerationFailed:
		return "/household/ai"
	}
	return "/"
}

// Render builds the text of an event in de or en.
func Render(event, locale string, d Data) Message {
	de := locale == "de"
	w := weekLabel(d.Week, locale)
	pick := func(deText, enText string) string {
		if de {
			return deText
		}
		return enText
	}
	var m Message
	switch event {
	case EventVotingOpened:
		m.Title = pick("Abstimmung "+w+" ist offen", "Vote for "+w+" is open")
		m.Body = pick("Wähle bis "+FormatTime(d.Closes, locale)+" aus, was ihr essen wollt.",
			"Choose what you'd like to eat until "+FormatTime(d.Closes, locale)+".")
	case EventVotingReminder:
		m.Title = pick("Noch nicht abgestimmt: "+w, "Not voted yet: "+w)
		m.Body = pick("Die Abstimmung endet "+FormatTime(d.Closes, locale)+".", "The vote ends "+FormatTime(d.Closes, locale)+".")
	case EventRunoffOpened:
		m.Title = pick("Stichwahl für "+w, "Runoff for "+w)
		m.Body = pick("Einige Gerichte liegen gleichauf. Entscheide bis "+FormatTime(d.Closes, locale)+" mit.",
			"Some dishes are tied. Help decide until "+FormatTime(d.Closes, locale)+".")
	case EventPlanPublished:
		m.Title = pick("Wochenplan "+w+" steht", "Meal plan for "+w+" is ready")
		m.Body = pick("Plan und Einkaufsliste sind fertig.", "The plan and the shopping list are ready.")
	case EventPlanNeedsAttention:
		m.Title = pick("Wochenplan "+w+" braucht eine Entscheidung", "Meal plan for "+w+" needs a decision")
		m.Body = pick("Der Plan konnte nicht automatisch erstellt werden. Bitte in GoMnom nachsehen.",
			"The plan could not be made automatically. Please have a look in GoMnom.")
	case EventCookingCanceled:
		day := FormatDay(d.Day, locale)
		switch d.Mode {
		case "next_day":
			m.Title = pick("Kochtermin verschoben: "+day, "Cooking moved: "+day)
			m.Body = pick(d.Dish+" wird am "+FormatDay(d.NextDay, locale)+" gekocht.", d.Dish+" will be cooked on "+FormatDay(d.NextDay, locale)+".")
		case "restored":
			m.Title = pick("Kochtermin wieder geplant: "+day, "Cooking back on: "+day)
			m.Body = pick(d.Dish+" wird wie geplant gekocht.", d.Dish+" will be cooked as planned.")
		default:
			m.Title = pick("Kochtermin abgesagt: "+day, "Cooking called off: "+day)
			m.Body = pick(d.Dish+" entfällt. Die Einkaufsliste ist angepasst.", d.Dish+" is off. The shopping list is updated.")
		}
	case EventRatingRequested:
		m.Title = pick("Wie hat es geschmeckt?", "How did you like it?")
		m.Body = pick("Bewerte die Gerichte aus "+w+".", "Rate the dishes of "+w+".")
	case EventGenerationFailed:
		m.Title = pick("KI-Vorschläge für "+w+" fehlen", "AI suggestions for "+w+" are missing")
		m.Body = pick("Die Abstimmung nutzt den Rezeptbestand. Details auf der KI-Seite.",
			"The vote uses the recipe archive. Details on the AI page.")
	default:
		m.Title = pick("Testnachricht von GoMnom", "Test message from GoMnom")
		m.Body = pick("Benachrichtigungen kommen auf diesem Weg an.", "Notifications reach you this way.")
	}
	if d.Household != "" {
		m.Title = OneLine(d.Household) + ": " + m.Title
	}
	return m
}

// Footer explains why a mail arrived.
func Footer(locale string) string {
	if locale == "de" {
		return "Du bekommst diese E-Mail, weil du Mitglied eines Haushalts in GoMnom bist. Benachrichtigungen stellst du in GoMnom unter Konto ein."
	}
	return "You get this e-mail because you are a member of a household in GoMnom. Change notifications in GoMnom under Account."
}

// VerificationMail asks to confirm an address. The link only confirms
// the address; it does not sign in.
func VerificationMail(locale, link string) Mail {
	if locale == "de" {
		return Mail{Subject: "E-Mail-Adresse für GoMnom bestätigen",
			Text: "Bitte bestätige, dass GoMnom dir an diese Adresse Benachrichtigungen schicken darf:\n\n" + link +
				"\n\nDer Link gilt 24 Stunden und meldet dich nicht an. Wenn du das nicht angefordert hast, ignoriere diese E-Mail."}
	}
	return Mail{Subject: "Confirm your e-mail address for GoMnom",
		Text: "Please confirm that GoMnom may send notifications to this address:\n\n" + link +
			"\n\nThe link is valid for 24 hours and does not sign you in. If you did not ask for this, ignore this e-mail."}
}

// InvitationMail invites someone to a household.
func InvitationMail(locale, inviter, household, link string, expires time.Time) Mail {
	// Names come from users; older data may still hold line breaks.
	inviter, household = OneLine(inviter), OneLine(household)
	if locale == "de" {
		return Mail{Subject: inviter + " lädt dich zu „" + household + "“ in GoMnom ein",
			Text: inviter + " lädt dich ein, dem Haushalt „" + household + "“ in GoMnom beizutreten und gemeinsam die Woche zu planen.\n\n" + link +
				"\n\nDie Einladung gilt bis " + FormatTime(expires, locale) + " und lässt sich nur einmal nutzen."}
	}
	return Mail{Subject: inviter + " invites you to \"" + household + "\" on GoMnom",
		Text: inviter + " invites you to join the household \"" + household + "\" on GoMnom and plan the week together.\n\n" + link +
			"\n\nThe invitation is valid until " + FormatTime(expires, locale) + " and can be used once."}
}

// Changes to the sign-in that the person is told about by e-mail
// (ADR 0016), so an unexpected change does not go unnoticed.
const (
	SecurityTOTPEnabled  = "totp.enabled"
	SecurityTOTPDisabled = "totp.disabled"
	SecurityTOTPReset    = "totp.reset"
	// Further changes to the sign-in (audit finding L2).
	SecurityPasswordChanged = "password.changed"
	SecurityPasswordReset   = "password.reset"
	SecurityRecoveryLogin   = "recovery_code.used"
	SecurityRecoveryCodes   = "recovery_codes.created"
	SecurityPasskeyAdded    = "passkey.added"
	SecurityPasskeyRemoved  = "passkey.removed"
)

// SecurityMail describes a change to the sign-in. It contains no link,
// so it cannot be imitated for phishing.
func SecurityMail(locale, event string) Mail {
	type text struct{ subject, body string }
	de := map[string]text{
		SecurityTOTPEnabled: {"Zwei-Faktor-Anmeldung für GoMnom eingerichtet",
			"Für dein GoMnom-Konto ist jetzt eine Authenticator-App eingerichtet. Nach dem Passwort fragt GoMnom ab sofort nach einem Code aus der App."},
		SecurityTOTPDisabled: {"Zwei-Faktor-Anmeldung für GoMnom entfernt",
			"Die Authenticator-App wurde von deinem GoMnom-Konto entfernt. Für die Anmeldung mit Passwort reicht jetzt wieder das Passwort."},
		SecurityTOTPReset: {"Zwei-Faktor-Anmeldung für GoMnom zurückgesetzt",
			"Der Betreiber deiner GoMnom-Instanz hat die Authenticator-App deines Kontos zurückgesetzt. Richte sie unter Konto → Sicherheit neu ein."},
		SecurityPasswordChanged: {"Passwort für GoMnom geändert",
			"Das Passwort deines GoMnom-Kontos wurde geändert. Andere Sitzungen und verbundene KI-Apps wurden abgemeldet."},
		SecurityPasswordReset: {"Passwort für GoMnom zurückgesetzt",
			"Der Betreiber deiner GoMnom-Instanz hat das Passwort deines Kontos zurückgesetzt. Alle Sitzungen und verbundenen KI-Apps wurden abgemeldet."},
		SecurityRecoveryLogin: {"Anmeldung mit Wiederherstellungscode bei GoMnom",
			"Jemand hat sich mit einem deiner Wiederherstellungscodes bei GoMnom angemeldet. Der Code ist damit verbraucht."},
		SecurityRecoveryCodes: {"Neue Wiederherstellungscodes für GoMnom",
			"Für dein GoMnom-Konto wurden neue Wiederherstellungscodes erzeugt. Die alten gelten nicht mehr."},
		SecurityPasskeyAdded: {"Neuer Passkey für GoMnom",
			"Zu deinem GoMnom-Konto wurde ein Passkey hinzugefügt. Mit ihm kann man sich ohne Passwort anmelden."},
		SecurityPasskeyRemoved: {"Passkey von GoMnom entfernt",
			"Von deinem GoMnom-Konto wurde ein Passkey entfernt."},
	}
	en := map[string]text{
		SecurityTOTPEnabled: {"Two-factor sign-in set up for GoMnom",
			"An authenticator app is now set up for your GoMnom account. After the password, GoMnom now asks for a code from the app."},
		SecurityTOTPDisabled: {"Two-factor sign-in removed for GoMnom",
			"The authenticator app was removed from your GoMnom account. Signing in with a password now needs only the password again."},
		SecurityTOTPReset: {"Two-factor sign-in reset for GoMnom",
			"The operator of your GoMnom instance reset the authenticator app of your account. Set it up again under Account → Security."},
		SecurityPasswordChanged: {"Password changed for GoMnom",
			"The password of your GoMnom account was changed. Other sessions and connected AI apps were signed out."},
		SecurityPasswordReset: {"Password reset for GoMnom",
			"The operator of your GoMnom instance reset the password of your account. All sessions and connected AI apps were signed out."},
		SecurityRecoveryLogin: {"Sign-in with a recovery code on GoMnom",
			"Someone signed in to GoMnom with one of your recovery codes. That code is now used up."},
		SecurityRecoveryCodes: {"New recovery codes for GoMnom",
			"New recovery codes were created for your GoMnom account. The old ones no longer work."},
		SecurityPasskeyAdded: {"New passkey for GoMnom",
			"A passkey was added to your GoMnom account. It signs in without a password."},
		SecurityPasskeyRemoved: {"Passkey removed from GoMnom",
			"A passkey was removed from your GoMnom account."},
	}
	t, hint := en[event], "If this was not you, sign in, check Account → Security and change your password, or contact the operator of your instance."
	if locale == "de" {
		t, hint = de[event], "Wenn du das nicht warst, melde dich an, prüfe Konto → Sicherheit und ändere dein Passwort, oder wende dich an den Betreiber deiner Instanz."
	}
	return Mail{Subject: t.subject, Text: t.body + "\n\n" + hint}
}

// OneLine turns control characters (line breaks, tabs) in user-provided
// names into spaces, so a name cannot start a paragraph or a link in a
// mail.
func OneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, unicode.IsControl), " ")
}
