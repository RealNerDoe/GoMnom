// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"bytes"
	"context"
)

func (s *apiServer) GetCalendarFeed(ctx context.Context, req GetCalendarFeedRequestObject) (GetCalendarFeedResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	f, found, err := s.deps.Service.CalendarFeed(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	if !found {
		return GetCalendarFeed200JSONResponse(CalendarFeed{Active: false}), nil
	}
	return GetCalendarFeed200JSONResponse(CalendarFeed{Active: true, TokenHint: &f.TokenHint, CreatedAt: &f.CreatedAt, LastUsedAt: f.LastUsedAt}), nil
}

func (s *apiServer) CreateCalendarFeed(ctx context.Context, req CreateCalendarFeedRequestObject) (CreateCalendarFeedResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	f, token, err := s.deps.Service.CreateCalendarFeed(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	_, r := httpFrom(ctx)
	url := s.publicOrigin(r) + APIBasePath + "/calendar/" + token + ".ics"
	return CreateCalendarFeed201JSONResponse(CalendarFeedCreated{Url: url, TokenHint: f.TokenHint, CreatedAt: f.CreatedAt}), nil
}

func (s *apiServer) RevokeCalendarFeed(ctx context.Context, req RevokeCalendarFeedRequestObject) (RevokeCalendarFeedResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RevokeCalendarFeed(ctx, p.User.ID, req.HouseholdId); err != nil {
		return nil, err
	}
	return RevokeCalendarFeed204Response{}, nil
}

func (s *apiServer) GetCalendarICS(ctx context.Context, req GetCalendarICSRequestObject) (GetCalendarICSResponseObject, error) {
	body, err := s.deps.Service.CalendarICS(ctx, req.Token)
	if err != nil {
		return nil, err
	}
	w, _ := httpFrom(ctx)
	w.Header().Set("Cache-Control", "private, max-age=900")
	w.Header().Set("Content-Disposition", `inline; filename="gomnom.ics"`)
	return GetCalendarICS200TextcalendarResponse{Body: bytes.NewReader(body), ContentLength: int64(len(body))}, nil
}
