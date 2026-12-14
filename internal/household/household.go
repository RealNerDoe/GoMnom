// SPDX-License-Identifier: MPL-2.0

// Package household holds the domain rules for households: roles and
// permissions, the household profile and its validation.
package household

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Role of a member in a household.
type Role string

// Roles, from most to least privileged.
const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return r == RoleOwner || r == RoleAdmin || r == RoleMember }

func (r Role) rank() int {
	switch r {
	case RoleOwner:
		return 3
	case RoleAdmin:
		return 2
	case RoleMember:
		return 1
	}
	return 0
}

// Permission is an action on a household.
type Permission string

// Permissions. Every member may read; the rest is role-dependent.
const (
	PermRead          Permission = "household:read"
	PermUpdateProfile Permission = "household:update"
	PermManageMembers Permission = "members:manage"
	PermReadAudit     Permission = "audit:read"
	PermManageTokens  Permission = "tokens:manage"
	PermDelete        Permission = "household:delete"
	PermTransfer      Permission = "household:transfer"
	PermDeleteRecipes Permission = "recipes:delete"   // ADR 0011: not for members
	PermExport        Permission = "household:export" // ADR 0011: separate from settings
)

var grants = map[Role][]Permission{
	RoleOwner:  {PermRead, PermUpdateProfile, PermManageMembers, PermReadAudit, PermManageTokens, PermDeleteRecipes, PermExport, PermDelete, PermTransfer},
	RoleAdmin:  {PermRead, PermUpdateProfile, PermManageMembers, PermReadAudit, PermManageTokens, PermDeleteRecipes, PermExport},
	RoleMember: {PermRead},
}

// Can reports whether the role grants p.
func (r Role) Can(p Permission) bool { return slices.Contains(grants[r], p) }

// CanManage reports whether actor may change or remove a member that
// currently has role target and give them role to (empty to = removal).
// Owners manage everyone; admins manage only plain members and cannot
// promote anyone above member.
func CanManage(actor, target, to Role) bool {
	if actor == RoleOwner {
		return true
	}
	if actor != RoleAdmin || !actor.Can(PermManageMembers) {
		return false
	}
	if target.rank() >= actor.rank() {
		return false
	}
	return to == "" || to == RoleMember
}

// Allergens are the 14 allergens with mandatory labeling in the EU. They
// are hard rules: a dish containing one is never proposed.
var Allergens = []string{
	"gluten", "crustaceans", "eggs", "fish", "peanuts", "soybeans", "milk",
	"nuts", "celery", "mustard", "sesame", "sulphites", "lupin", "molluscs",
}

// DietTags are household-wide dietary rules (hard rules).
var DietTags = []string{"vegetarian", "vegan", "pescatarian", "gluten_free", "lactose_free"}

// DietLevels are the diet tags that are levels of one diet, strictest
// first: every vegan dish is vegetarian, every vegetarian dish pescatarian.
// A profile holds at most one of them.
var DietLevels = []string{"vegan", "vegetarian", "pescatarian"}

// strictestLevel keeps only the strictest diet level of tags; the vote
// requires every tag, so the others never change anything.
func strictestLevel(tags []string) []string {
	for _, level := range DietLevels {
		if slices.Contains(tags, level) {
			return slices.DeleteFunc(tags, func(t string) bool { return t != level && slices.Contains(DietLevels, t) })
		}
	}
	return tags
}

// Devices are kitchen appliances recipes may require.
var Devices = []string{
	"stove", "oven", "microwave", "rice_cooker", "thermomix",
	"air_fryer", "pressure_cooker", "blender", "grill",
}

// SlotClass distinguishes single meals from batch cooking.
type SlotClass string

// Slot classes.
const (
	SlotSingle SlotClass = "single"
	SlotBatch  SlotClass = "batch"
)

// Weekdays in ISO order, as used in profiles.
var Weekdays = []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}

// Slot is one cooking event of the weekly template.
type Slot struct {
	Weekday      string    `json:"weekday"`
	Class        SlotClass `json:"class"`
	MealsCovered int       `json:"mealsCovered"`
}

// Deadline is a point in time relative to the start (Monday 00:00, household
// time zone) of the planned week: DaysBefore days earlier at Time (HH:MM).
type Deadline struct {
	DaysBefore int    `json:"daysBefore"`
	Time       string `json:"time"`
}

// Schedule of a planning cycle.
type Schedule struct {
	GenerationDeadline Deadline `json:"generationDeadline"`
	VotingOpens        Deadline `json:"votingOpens"`
	VotingCloses       Deadline `json:"votingCloses"`
	Finalization       Deadline `json:"finalization"`
}

// Targets are soft goals for suggested recipes; estimates, not guarantees.
type Targets struct {
	ActiveMinutesMax int `json:"activeMinutesMax"`
	TotalMinutesMax  int `json:"totalMinutesMax"`
	// Amounts in the smallest unit of the household's currency (ADR 0018).
	// The stored JSON keeps its original key names.
	CostPerServingMinMinor int `json:"costPerServingMinCents"`
	CostPerServingMaxMinor int `json:"costPerServingMaxCents"`
}

// DayRules are wishes and limits for one weekday of the plan.
type DayRules struct {
	MaxActiveMinutes   int      `json:"maxActiveMinutes,omitempty"`   // soft: prefer quicker dishes
	UnavailableDevices []string `json:"unavailableDevices,omitempty"` // hard: e.g. no oven on Mondays
}

// Profile is the configurable part of a household.
type Profile struct {
	DietTags        []string `json:"dietTags"`
	Devices         []string `json:"devices"`
	DefaultServings int      `json:"defaultServings"`
	Targets         Targets  `json:"targets"`
	SlotTemplate    []Slot   `json:"slotTemplate"`
	Schedule        Schedule `json:"schedule"`
	// Days by weekday name; missing days have no rules.
	Days map[string]DayRules `json:"days,omitempty"`
	// LeftoverCapDays caps how long leftovers are planned (0: 2 days).
	LeftoverCapDays int `json:"leftoverCapDays,omitempty"`
	// Currency of the household's prices (ISO 4217; empty: EUR). Amounts are
	// integers in its smallest unit (ADR 0018).
	Currency string `json:"currency,omitempty"`
	// PriceCurrentDays: observations up to this age are current (0: 90).
	PriceCurrentDays int `json:"priceCurrentDays,omitempty"`
	// PriceOutdatedDays: older observations up to this age are still used,
	// marked as outdated; beyond it the reference price applies (0: 365).
	PriceOutdatedDays int `json:"priceOutdatedDays,omitempty"`
}

// Price age limits (ADR 0018).
const (
	DefaultCurrency          = "EUR"
	DefaultPriceCurrentDays  = 90
	DefaultPriceOutdatedDays = 365
	MinPriceCurrentDays      = 7
	MaxPriceCurrentDays      = 365
	MaxPriceOutdatedDays     = 1825
)

// CurrencyCode returns the household's currency.
func (p Profile) CurrencyCode() string {
	if p.Currency == "" {
		return DefaultCurrency
	}
	return p.Currency
}

// PriceCurrent returns the age in days up to which observations are current.
func (p Profile) PriceCurrent() int {
	if p.PriceCurrentDays <= 0 {
		return DefaultPriceCurrentDays
	}
	return p.PriceCurrentDays
}

// PriceOutdated returns the age in days up to which observations are used.
func (p Profile) PriceOutdated() int {
	if p.PriceOutdatedDays <= 0 {
		return max(DefaultPriceOutdatedDays, p.PriceCurrent())
	}
	return p.PriceOutdatedDays
}

// DefaultLeftoverCapDays is used when the profile sets no cap.
const DefaultLeftoverCapDays = 2

// LeftoverCap returns the effective leftover cap.
func (p Profile) LeftoverCap() int {
	if p.LeftoverCapDays <= 0 {
		return DefaultLeftoverCapDays
	}
	return p.LeftoverCapDays
}

// DefaultProfile returns the defaults from ADR 0006: seven dinners as three
// single and two batch cooking events, and the standard weekly schedule.
func DefaultProfile() Profile {
	return Profile{
		DietTags:        []string{},
		Devices:         []string{"stove", "microwave"},
		DefaultServings: 2,
		Targets:         Targets{ActiveMinutesMax: 15, TotalMinutesMax: 30, CostPerServingMinMinor: 150, CostPerServingMaxMinor: 300},
		SlotTemplate: []Slot{
			{Weekday: "monday", Class: SlotBatch, MealsCovered: 2},
			{Weekday: "wednesday", Class: SlotSingle, MealsCovered: 1},
			{Weekday: "thursday", Class: SlotBatch, MealsCovered: 2},
			{Weekday: "saturday", Class: SlotSingle, MealsCovered: 1},
			{Weekday: "sunday", Class: SlotSingle, MealsCovered: 1},
		},
		Schedule: Schedule{
			GenerationDeadline: Deadline{DaysBefore: 9, Time: "20:00"}, // Saturday
			VotingOpens:        Deadline{DaysBefore: 8, Time: "09:00"}, // Sunday
			VotingCloses:       Deadline{DaysBefore: 6, Time: "18:00"}, // Tuesday
			Finalization:       Deadline{DaysBefore: 5, Time: "15:00"}, // Wednesday
		},
	}
}

// FieldError describes one invalid field (JSON pointer below the profile).
type FieldError struct {
	Field   string
	Message string
}

func (e FieldError) Error() string { return e.Field + ": " + e.Message }

// ValidationError collects field errors.
type ValidationError []FieldError

func (v ValidationError) Error() string {
	parts := make([]string, len(v))
	for i, e := range v {
		parts[i] = e.Error()
	}
	return strings.Join(parts, "; ")
}

// ValidateName checks a household name.
func ValidateName(name string) error {
	n := utf8.RuneCountInString(strings.TrimSpace(name))
	if n < 1 || n > 80 {
		return ValidationError{{Field: "/name", Message: "must be 1 to 80 characters"}}
	}
	// Names appear in e-mails: no line breaks or other control characters.
	if strings.ContainsFunc(name, unicode.IsControl) {
		return ValidationError{{Field: "/name", Message: "must not contain line breaks or control characters"}}
	}
	return nil
}

// ValidateTimezone checks an IANA time zone name.
func ValidateTimezone(tz string) error {
	if tz == "" || tz == "Local" {
		return ValidationError{{Field: "/timezone", Message: "must be an IANA time zone such as Europe/Berlin"}}
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return ValidationError{{Field: "/timezone", Message: "unknown time zone"}}
	}
	return nil
}

// Validate checks the profile and normalizes set-like lists (sorted, unique).
func (p *Profile) Validate() error {
	var errs ValidationError
	add := func(field, format string, args ...any) {
		errs = append(errs, FieldError{Field: "/profile" + field, Message: fmt.Sprintf(format, args...)})
	}

	p.DietTags = strictestLevel(normalizeSet(p.DietTags))
	for _, t := range p.DietTags {
		if !slices.Contains(DietTags, t) {
			add("/dietTags", "unknown diet tag %q", t)
		}
	}
	p.Devices = normalizeSet(p.Devices)
	for _, d := range p.Devices {
		if !slices.Contains(Devices, d) {
			add("/devices", "unknown device %q", d)
		}
	}
	if p.DefaultServings < 1 || p.DefaultServings > 20 {
		add("/defaultServings", "must be between 1 and 20")
	}

	t := p.Targets
	if t.ActiveMinutesMax < 1 || t.ActiveMinutesMax > 600 {
		add("/targets/activeMinutesMax", "must be between 1 and 600")
	}
	if t.TotalMinutesMax < t.ActiveMinutesMax || t.TotalMinutesMax > 1440 {
		add("/targets/totalMinutesMax", "must be at least activeMinutesMax and at most 1440")
	}
	if t.CostPerServingMinMinor < 0 || t.CostPerServingMaxMinor < t.CostPerServingMinMinor || t.CostPerServingMaxMinor > 10_000_000 {
		add("/targets", "cost range must satisfy 0 <= min <= max <= 10000000 in the smallest currency unit")
	}

	if p.Currency != "" {
		if !ValidCurrency(p.Currency) {
			add("/currency", "must be an ISO 4217 currency code such as EUR")
		}
	}
	if p.PriceCurrentDays != 0 && (p.PriceCurrentDays < MinPriceCurrentDays || p.PriceCurrentDays > MaxPriceCurrentDays) {
		add("/priceCurrentDays", "must be between %d and %d", MinPriceCurrentDays, MaxPriceCurrentDays)
	}
	if p.PriceOutdatedDays != 0 && (p.PriceOutdatedDays < p.PriceCurrent() || p.PriceOutdatedDays > MaxPriceOutdatedDays) {
		add("/priceOutdatedDays", "must be at least priceCurrentDays and at most %d", MaxPriceOutdatedDays)
	}

	if len(p.SlotTemplate) == 0 {
		add("/slotTemplate", "needs at least one cooking event")
	}
	covered := make([]bool, 7)
	for i, s := range p.SlotTemplate {
		day := slices.Index(Weekdays, s.Weekday)
		field := fmt.Sprintf("/slotTemplate/%d", i)
		if day < 0 {
			add(field+"/weekday", "unknown weekday %q", s.Weekday)
			continue
		}
		switch s.Class {
		case SlotSingle:
			if s.MealsCovered != 1 {
				add(field+"/mealsCovered", "a single meal covers exactly 1 meal")
			}
		case SlotBatch:
			if s.MealsCovered < 2 || s.MealsCovered > 3 {
				add(field+"/mealsCovered", "a batch covers 2 or 3 meals")
			}
		default:
			add(field+"/class", "must be single or batch")
			continue
		}
		for d := day; d < day+s.MealsCovered; d++ {
			if d >= 7 {
				add(field, "a batch must not extend beyond Sunday")
				break
			}
			if covered[d] {
				add(field, "overlaps with another cooking event on %s", Weekdays[d])
				break
			}
			covered[d] = true
		}
	}

	for day, r := range p.Days {
		field := "/days/" + day
		if !slices.Contains(Weekdays, day) {
			add(field, "unknown weekday %q", day)
			continue
		}
		if r.MaxActiveMinutes < 0 || r.MaxActiveMinutes > 600 {
			add(field+"/maxActiveMinutes", "must be between 0 and 600")
		}
		r.UnavailableDevices = normalizeSet(r.UnavailableDevices)
		for _, d := range r.UnavailableDevices {
			if !slices.Contains(Devices, d) {
				add(field+"/unavailableDevices", "unknown device %q", d)
			}
		}
		if r.MaxActiveMinutes == 0 && len(r.UnavailableDevices) == 0 {
			delete(p.Days, day)
		} else {
			p.Days[day] = r
		}
	}
	if p.LeftoverCapDays < 0 || p.LeftoverCapDays > 5 {
		add("/leftoverCapDays", "must be between 0 (default: 2) and 5")
	}

	s := p.Schedule
	steps := []struct {
		name string
		d    Deadline
	}{
		{"generationDeadline", s.GenerationDeadline},
		{"votingOpens", s.VotingOpens},
		{"votingCloses", s.VotingCloses},
		{"finalization", s.Finalization},
	}
	prev := -1 << 30
	for _, st := range steps {
		field := "/schedule/" + st.name
		m, ok := st.d.minutesBefore()
		if !ok {
			add(field, "daysBefore must be 1 to 14 and time HH:MM")
			continue
		}
		at := -m
		if at <= prev {
			add(field, "must be later than the previous step")
		}
		prev = at
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// minutesBefore returns how many minutes before the week start d lies.
func (d Deadline) minutesBefore() (int, bool) {
	if d.DaysBefore < 1 || d.DaysBefore > 14 {
		return 0, false
	}
	t, err := time.Parse("15:04", d.Time)
	if err != nil || len(d.Time) != 5 {
		return 0, false
	}
	return d.DaysBefore*24*60 - (t.Hour()*60 + t.Minute()), true
}

// ValidateAllergens normalizes and checks a member's allergen list.
func ValidateAllergens(list []string) ([]string, error) {
	list = normalizeSet(list)
	for _, a := range list {
		if !slices.Contains(Allergens, a) {
			return nil, ValidationError{{Field: "/allergens", Message: fmt.Sprintf("unknown allergen %q", a)}}
		}
	}
	return list, nil
}

func normalizeSet(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(strings.ToLower(s))
		if s != "" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
