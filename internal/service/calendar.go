// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/cycle"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/ical"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// CalendarTokenPrefix marks calendar feed tokens.
const CalendarTokenPrefix = "gmc_"

// Weeks a feed covers around today.
const (
	feedWeeksBack  = 4
	feedWeeksAhead = 4
)

// CreateCalendarFeed creates or rotates the caller's feed; the token is
// returned only now. Anyone with the URL can read the dish names.
func (s *Service) CreateCalendarFeed(ctx context.Context, userID, householdID string) (storage.CalendarFeed, string, error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return storage.CalendarFeed{}, "", err
	}
	token := auth.NewToken(CalendarTokenPrefix)
	now := s.now()
	f := storage.CalendarFeed{ID: storage.NewID(), HouseholdID: householdID, UserID: userID, TokenHint: token[:len(CalendarTokenPrefix)+6], CreatedAt: now}
	if err := storage.ReplaceCalendarFeed(ctx, s.db.W, f, auth.HashToken(token)); err != nil {
		return f, "", err
	}
	if err := storage.InsertAudit(ctx, s.db.W, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "calendar_feed.created",
		TargetType: "user", TargetID: userID, CreatedAt: now}); err != nil {
		return f, "", err
	}
	f, err := storage.GetCalendarFeed(ctx, s.db.R, householdID, userID)
	return f, token, err
}

// CalendarFeed returns the caller's feed (without the token); found is
// false when the member has none.
func (s *Service) CalendarFeed(ctx context.Context, userID, householdID string) (feed storage.CalendarFeed, found bool, err error) {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return feed, false, err
	}
	feed, err = storage.GetCalendarFeed(ctx, s.db.R, householdID, userID)
	if errors.Is(err, storage.ErrNotFound) {
		return feed, false, nil
	}
	return feed, err == nil, err
}

// RevokeCalendarFeed deletes the caller's feed; the URL stops working.
func (s *Service) RevokeCalendarFeed(ctx context.Context, userID, householdID string) error {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return err
	}
	if err := storage.DeleteCalendarFeed(ctx, s.db.W, householdID, userID); err != nil {
		return err
	}
	return storage.InsertAudit(ctx, s.db.W, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "calendar_feed.revoked",
		TargetType: "user", TargetID: userID, CreatedAt: s.now()})
}

// CalendarICS renders the feed for a token: the dishes of the published
// plans around today as all-day events, nothing else.
func (s *Service) CalendarICS(ctx context.Context, token string) ([]byte, error) {
	token = strings.TrimSuffix(token, ".ics")
	if !strings.HasPrefix(token, CalendarTokenPrefix) || len(token) > 128 {
		return nil, ErrNotFound
	}
	f, err := storage.CalendarFeedByToken(ctx, s.db.R, auth.HashToken(token))
	if err != nil {
		return nil, err
	}
	now := s.now()
	if f.LastUsedAt == nil || now.Sub(*f.LastUsedAt) > 10*time.Minute {
		_ = storage.TouchCalendarFeed(ctx, s.db.W, f.ID, now)
	}
	_, loc, err := s.loadHousehold(ctx, s.db.R, f.HouseholdID)
	if err != nil {
		return nil, err
	}
	this := cycle.WeekOf(now, loc)
	plans, err := storage.LatestMealPlans(ctx, s.db.R, f.HouseholdID, this.Add(-feedWeeksBack).String(), this.Add(feedWeeksAhead).String())
	if err != nil {
		return nil, err
	}
	cal := ical.Calendar{ProdID: "-//GoMnom//Meal plan//EN", Name: "GoMnom"}
	for _, p := range plans {
		var sp StoredPlan
		if err := json.Unmarshal(p.Plan, &sp); err != nil {
			return nil, err
		}
		for _, m := range sp.Meals {
			day, err := time.Parse(time.DateOnly, sp.Dates[m.Day])
			if err != nil {
				return nil, errors.New("stored plan has an invalid date")
			}
			cal.Events = append(cal.Events, ical.Event{UID: p.CycleID + "-" + sp.Dates[m.Day] + "-" + m.DishID + "@gomnom", Day: day, Summary: m.Title, Stamp: p.CreatedAt})
		}
	}
	return cal.Bytes(), nil
}
