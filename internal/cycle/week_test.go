// SPDX-License-Identifier: MPL-2.0

package cycle

import (
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestISOWeeks(t *testing.T) {
	loc := berlin(t)
	w53 := Week{2026, 53}
	if got := w53.Start(loc); got.Format(time.DateOnly) != "2026-12-28" || got.Weekday() != time.Monday {
		t.Fatalf("2026-W53 starts %v", got)
	}
	if next := w53.Add(1); next != (Week{2027, 1}) || next.Start(loc).Format(time.DateOnly) != "2027-01-04" {
		t.Fatalf("week after 2026-W53: %v", next)
	}
	if w := WeekOf(time.Date(2027, 1, 1, 12, 0, 0, 0, loc), loc); w != w53 {
		t.Fatalf("1 January 2027 is in %v", w)
	}
	if w := (Week{2027, 1}).Add(-1); w != w53 {
		t.Fatalf("back from 2027-W01: %v", w)
	}
	for _, s := range []string{"2026-W53", "2027-W01", "2020-W53"} {
		if w, err := ParseWeek(s); err != nil || w.String() != s {
			t.Errorf("ParseWeek(%s) = %v, %v", s, w, err)
		}
	}
	for _, s := range []string{"2027-W53", "2026-W00", "2026W01", "2026-W1", "x"} {
		if _, err := ParseWeek(s); err == nil {
			t.Errorf("ParseWeek(%s) accepted", s)
		}
	}
	// Late Sunday in UTC is already Monday in Berlin.
	if w := WeekOf(time.Date(2026, 12, 27, 23, 30, 0, 0, time.UTC), loc); w != w53 {
		t.Fatalf("time zone: %v", w)
	}
}

func TestTimelineDefaults(t *testing.T) {
	loc := berlin(t)
	tl := TimelineFor(household.DefaultProfile().Schedule, Week{2026, 49}, loc) // starts Monday 30 November
	want := map[string]time.Time{
		"generation": time.Date(2026, 11, 21, 20, 0, 0, 0, loc), // Saturday
		"opens":      time.Date(2026, 11, 22, 9, 0, 0, 0, loc),  // Sunday
		"closes":     time.Date(2026, 11, 24, 18, 0, 0, 0, loc), // Tuesday
		"final":      time.Date(2026, 11, 25, 15, 0, 0, 0, loc), // Wednesday
	}
	got := map[string]time.Time{"generation": tl.Generation, "opens": tl.VotingOpens, "closes": tl.VotingCloses, "final": tl.Finalization}
	for k, w := range want {
		if !got[k].Equal(w) {
			t.Errorf("%s: %v, want %v", k, got[k], w)
		}
	}
	if (Week{2026, 49}).Start(loc).Format(time.DateOnly) != "2026-11-30" {
		t.Fatal("2026-W49 starts on 30 November")
	}
}

func TestDaylightSaving(t *testing.T) {
	loc := berlin(t)
	s := household.DefaultProfile().Schedule
	// Voting opens on Sunday 29 March 2026, the day clocks move forward:
	// 09:00 CEST is 07:00 UTC.
	tl := TimelineFor(s, Week{2026, 15}, loc)
	if got := tl.VotingOpens.UTC(); got != time.Date(2026, 3, 29, 7, 0, 0, 0, time.UTC) {
		t.Fatalf("spring: %v", got)
	}
	// Generation the evening before is still CET: 20:00 = 19:00 UTC.
	if got := tl.Generation.UTC(); got != time.Date(2026, 3, 28, 19, 0, 0, 0, time.UTC) {
		t.Fatalf("spring generation: %v", got)
	}
	// Sunday 25 October 2026, clocks move back: 09:00 CET is 08:00 UTC.
	tl = TimelineFor(s, Week{2026, 45}, loc)
	if got := tl.VotingOpens.UTC(); got != time.Date(2026, 10, 25, 8, 0, 0, 0, time.UTC) {
		t.Fatalf("autumn: %v", got)
	}
	// A deadline at a time that does not exist (02:30 on 29 March) moves to
	// the next valid instant of that day: 03:30 CEST.
	gap := At(household.Deadline{DaysBefore: 8, Time: "02:30"}, Week{2026, 15}, loc)
	if gap.Format("2006-01-02 15:04 MST") != "2026-03-29 03:30 CEST" {
		t.Fatalf("gap: %v", gap)
	}
	// Wall-clock deadlines across the change: Saturday 20:00 to Sunday 09:00
	// is one hour shorter in spring and one hour longer in autumn.
	tl = TimelineFor(s, Week{2026, 15}, loc)
	if d := tl.VotingOpens.Sub(tl.Generation); d != 12*time.Hour {
		t.Fatalf("spring night: %v", d)
	}
	tl = TimelineFor(s, Week{2026, 45}, loc)
	if d := tl.VotingOpens.Sub(tl.Generation); d != 14*time.Hour {
		t.Fatalf("autumn night: %v", d)
	}
}

func TestPlanningWeek(t *testing.T) {
	loc := berlin(t)
	s := household.DefaultProfile().Schedule
	// Thursday 3 December 2026: the plan for 7 December (W50) was due on
	// Wednesday 2 December, so the next week to plan is W51.
	if w := PlanningWeek(time.Date(2026, 12, 3, 10, 0, 0, 0, loc), s, loc); w != (Week{2026, 51}) {
		t.Fatalf("planning week: %v", w)
	}
	// Just before Wednesday 15:00 it is still W50.
	if w := PlanningWeek(time.Date(2026, 12, 2, 14, 59, 0, 0, loc), s, loc); w != (Week{2026, 50}) {
		t.Fatalf("before finalization: %v", w)
	}
	// Around the turn of the year: planning 2026-W53.
	if w := PlanningWeek(time.Date(2026, 12, 17, 12, 0, 0, 0, loc), s, loc); w != (Week{2026, 53}) {
		t.Fatalf("W53: %v", w)
	}
}
