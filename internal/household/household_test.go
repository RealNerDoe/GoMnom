// SPDX-License-Identifier: MPL-2.0

package household

import (
	"errors"
	"strings"
	"testing"
)

func TestPermissions(t *testing.T) {
	if !RoleMember.Can(PermRead) || RoleMember.Can(PermUpdateProfile) || RoleMember.Can(PermDeleteRecipes) || RoleMember.Can(PermExport) {
		t.Error("member permissions wrong")
	}
	if !RoleAdmin.Can(PermManageMembers) || !RoleAdmin.Can(PermDeleteRecipes) || !RoleAdmin.Can(PermExport) || RoleAdmin.Can(PermDelete) || RoleAdmin.Can(PermTransfer) {
		t.Error("admin permissions wrong")
	}
	for _, p := range []Permission{PermRead, PermUpdateProfile, PermManageMembers, PermReadAudit, PermManageTokens, PermDeleteRecipes, PermExport, PermDelete, PermTransfer} {
		if !RoleOwner.Can(p) {
			t.Errorf("owner lacks %s", p)
		}
	}
}

func TestCanManage(t *testing.T) {
	cases := []struct {
		actor, target, to Role
		want              bool
	}{
		{RoleOwner, RoleOwner, RoleMember, true},
		{RoleOwner, RoleMember, RoleOwner, true},
		{RoleAdmin, RoleMember, "", true},
		{RoleAdmin, RoleMember, RoleMember, true},
		{RoleAdmin, RoleMember, RoleAdmin, false},
		{RoleAdmin, RoleAdmin, RoleMember, false},
		{RoleAdmin, RoleOwner, "", false},
		{RoleMember, RoleMember, "", false},
	}
	for _, c := range cases {
		if got := CanManage(c.actor, c.target, c.to); got != c.want {
			t.Errorf("CanManage(%s, %s, %q) = %v", c.actor, c.target, c.to, got)
		}
	}
}

func TestDefaultProfileIsValid(t *testing.T) {
	p := DefaultProfile()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	meals := 0
	for _, s := range p.SlotTemplate {
		meals += s.MealsCovered
	}
	if meals != 7 {
		t.Fatalf("default covers %d meals, want 7", meals)
	}
}

func fieldsOf(err error) string {
	var v ValidationError
	if !errors.As(err, &v) {
		return ""
	}
	var f []string
	for _, e := range v {
		f = append(f, e.Field)
	}
	return strings.Join(f, ",")
}

func TestProfileValidation(t *testing.T) {
	mod := func(f func(*Profile)) Profile { p := DefaultProfile(); f(&p); return p }
	cases := map[string]struct {
		p     Profile
		field string
	}{
		"unknown device":       {mod(func(p *Profile) { p.Devices = []string{"teleporter"} }), "/profile/devices"},
		"unknown diet":         {mod(func(p *Profile) { p.DietTags = []string{"carnivore"} }), "/profile/dietTags"},
		"servings":             {mod(func(p *Profile) { p.DefaultServings = 0 }), "/profile/defaultServings"},
		"total below active":   {mod(func(p *Profile) { p.Targets.TotalMinutesMax = 5 }), "/profile/targets/totalMinutesMax"},
		"cost range":           {mod(func(p *Profile) { p.Targets.CostPerServingMinMinor = 500 }), "/profile/targets"},
		"overlap":              {mod(func(p *Profile) { p.SlotTemplate[1].Weekday = "tuesday" }), "/profile/slotTemplate/1"},
		"batch beyond sunday":  {mod(func(p *Profile) { p.SlotTemplate = []Slot{{Weekday: "sunday", Class: SlotBatch, MealsCovered: 2}} }), "/profile/slotTemplate/0"},
		"single covers two":    {mod(func(p *Profile) { p.SlotTemplate[1].MealsCovered = 2 }), "/profile/slotTemplate/1/mealsCovered"},
		"empty template":       {mod(func(p *Profile) { p.SlotTemplate = nil }), "/profile/slotTemplate"},
		"schedule order":       {mod(func(p *Profile) { p.Schedule.VotingCloses = Deadline{DaysBefore: 8, Time: "08:00"} }), "/profile/schedule/votingCloses"},
		"schedule bad time":    {mod(func(p *Profile) { p.Schedule.Finalization.Time = "25:00" }), "/profile/schedule/finalization"},
		"schedule out of week": {mod(func(p *Profile) { p.Schedule.GenerationDeadline.DaysBefore = 15 }), "/profile/schedule/generationDeadline"},
	}
	for name, c := range cases {
		err := c.p.Validate()
		if !strings.Contains(fieldsOf(err), c.field) {
			t.Errorf("%s: error fields %q, want %q (%v)", name, fieldsOf(err), c.field, err)
		}
	}
}

func TestProfileNormalizesSets(t *testing.T) {
	p := DefaultProfile()
	p.Devices = []string{" Oven", "stove", "oven"}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(p.Devices, ",") != "oven,stove" {
		t.Fatalf("devices = %v", p.Devices)
	}
}

func TestProfileKeepsStrictestDietLevel(t *testing.T) {
	for in, want := range map[string]string{
		"vegetarian,pescatarian,vegan":       "vegan",
		"pescatarian,vegetarian,gluten_free": "gluten_free,vegetarian",
		"pescatarian,lactose_free":           "lactose_free,pescatarian",
	} {
		p := DefaultProfile()
		p.DietTags = strings.Split(in, ",")
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(p.DietTags, ","); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestFullyConfigurableTemplate(t *testing.T) {
	p := DefaultProfile()
	p.SlotTemplate = []Slot{
		{Weekday: "monday", Class: SlotSingle, MealsCovered: 1},
		{Weekday: "tuesday", Class: SlotBatch, MealsCovered: 3},
		{Weekday: "friday", Class: SlotSingle, MealsCovered: 1},
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("partial week with a 3-day batch must be valid: %v", err)
	}
}

func TestValidateAllergensAndBasics(t *testing.T) {
	got, err := ValidateAllergens([]string{"Milk", "gluten", "milk"})
	if err != nil || strings.Join(got, ",") != "gluten,milk" {
		t.Fatalf("got %v %v", got, err)
	}
	if _, err := ValidateAllergens([]string{"chocolate"}); err == nil {
		t.Fatal("unknown allergen accepted")
	}
	if ValidateName("  ") == nil || ValidateName(strings.Repeat("x", 81)) == nil || ValidateName("Home") != nil {
		t.Fatal("name validation wrong")
	}
	if ValidateTimezone("Europe/Berlin") != nil || ValidateTimezone("Mars/Base") == nil || ValidateTimezone("Local") == nil {
		t.Fatal("timezone validation wrong")
	}
}

func TestDayRules(t *testing.T) {
	p := DefaultProfile()
	p.Days = map[string]DayRules{
		"monday":  {MaxActiveMinutes: 20, UnavailableDevices: []string{"oven", "oven"}},
		"tuesday": {},
	}
	p.LeftoverCapDays = 3
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(p.Days) != 1 || len(p.Days["monday"].UnavailableDevices) != 1 || p.LeftoverCap() != 3 {
		t.Fatalf("normalized: %+v", p.Days)
	}
	p.Days = map[string]DayRules{"funday": {MaxActiveMinutes: 5}, "monday": {UnavailableDevices: []string{"spaceship"}, MaxActiveMinutes: -1}}
	p.LeftoverCapDays = 9
	var v ValidationError
	if err := p.Validate(); !errors.As(err, &v) || len(v) != 4 {
		t.Fatalf("errors: %v", err)
	}
	if (Profile{}).LeftoverCap() != DefaultLeftoverCapDays {
		t.Fatal("default cap")
	}
}
