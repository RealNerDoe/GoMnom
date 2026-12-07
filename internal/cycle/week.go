// SPDX-License-Identifier: MPL-2.0

// Package cycle models the weekly planning cycle: ISO weeks, the cycle's
// deadlines in the household's time zone and its state machine.
package cycle

import (
	"fmt"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
)

// Week is an ISO 8601 week, e.g. 2026-W53.
type Week struct {
	Year   int
	Number int
}

func (w Week) String() string { return fmt.Sprintf("%04d-W%02d", w.Year, w.Number) }

// ParseWeek reads "2026-W53".
func ParseWeek(s string) (Week, error) {
	var w Week
	if _, err := fmt.Sscanf(s, "%4d-W%2d", &w.Year, &w.Number); err != nil || len(s) != 8 {
		return Week{}, fmt.Errorf("invalid week %q", s)
	}
	if w.Number < 1 || w.Number > weeksIn(w.Year) {
		return Week{}, fmt.Errorf("invalid week %q", s)
	}
	return w, nil
}

// weeksIn returns 52 or 53: a year has 53 ISO weeks if 28 December is in
// week 53.
func weeksIn(year int) int {
	_, n := time.Date(year, 12, 28, 12, 0, 0, 0, time.UTC).ISOWeek()
	return n
}

// WeekOf returns the ISO week of t in loc.
func WeekOf(t time.Time, loc *time.Location) Week {
	y, n := t.In(loc).ISOWeek()
	return Week{y, n}
}

// Monday returns the date (year, month, day) of the week's Monday.
func (w Week) Monday() (int, time.Month, int) {
	// 4 January is always in week 1.
	jan4 := time.Date(w.Year, 1, 4, 12, 0, 0, 0, time.UTC)
	offset := (int(jan4.Weekday()) + 6) % 7 // days since Monday
	d := jan4.AddDate(0, 0, -offset+(w.Number-1)*7)
	return d.Year(), d.Month(), d.Day()
}

// Start is Monday 00:00 of the week in loc.
func (w Week) Start(loc *time.Location) time.Time {
	y, m, d := w.Monday()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// Add moves n weeks forward (or back).
func (w Week) Add(n int) Week {
	y, m, d := w.Monday()
	t := time.Date(y, m, d+7*n, 12, 0, 0, 0, time.UTC)
	return WeekOf(t, time.UTC)
}

// Timeline holds the instants of a cycle for one planned week.
type Timeline struct {
	Generation   time.Time // proposals are due
	VotingOpens  time.Time
	VotingCloses time.Time
	Finalization time.Time // plan is published at the latest
}

// At returns the instant of a deadline for week w in loc: DaysBefore days
// before Monday at the wall-clock Time. A time that does not exist on a
// day the clocks move forward (02:30 in spring) becomes the next valid
// instant, as time.Date normalizes it.
func At(d household.Deadline, w Week, loc *time.Location) time.Time {
	var hh, mm int
	if _, err := fmt.Sscanf(d.Time, "%2d:%2d", &hh, &mm); err != nil {
		hh, mm = 0, 0
	}
	y, m, day := w.Monday()
	return time.Date(y, m, day-d.DaysBefore, hh, mm, 0, 0, loc)
}

// TimelineFor computes the cycle instants of week w.
func TimelineFor(s household.Schedule, w Week, loc *time.Location) Timeline {
	return Timeline{
		Generation:   At(s.GenerationDeadline, w, loc),
		VotingOpens:  At(s.VotingOpens, w, loc),
		VotingCloses: At(s.VotingCloses, w, loc),
		Finalization: At(s.Finalization, w, loc),
	}
}

// PlanningWeek returns the next week to plan at now: the earliest week
// whose plan is not yet due (finalization after now).
func PlanningWeek(now time.Time, s household.Schedule, loc *time.Location) Week {
	w := WeekOf(now, loc)
	for range 4 {
		if TimelineFor(s, w, loc).Finalization.After(now) {
			return w
		}
		w = w.Add(1)
	}
	return w
}
