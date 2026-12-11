// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"strconv"
	"strings"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

func toAPIProfile(p household.Profile) HouseholdProfile {
	out := HouseholdProfile{
		DefaultServings: p.DefaultServings,
		Devices:         make([]HouseholdProfileDevices, 0, len(p.Devices)),
		DietTags:        make([]HouseholdProfileDietTags, 0, len(p.DietTags)),
		SlotTemplate:    make([]Slot, 0, len(p.SlotTemplate)),
		Targets: Targets{
			ActiveMinutesMax: p.Targets.ActiveMinutesMax, TotalMinutesMax: p.Targets.TotalMinutesMax,
			CostPerServingMinMinor: p.Targets.CostPerServingMinMinor, CostPerServingMaxMinor: p.Targets.CostPerServingMaxMinor,
		},
		Schedule: Schedule{
			GenerationDeadline: Deadline(p.Schedule.GenerationDeadline),
			VotingOpens:        Deadline(p.Schedule.VotingOpens),
			VotingCloses:       Deadline(p.Schedule.VotingCloses),
			Finalization:       Deadline(p.Schedule.Finalization),
		},
	}
	for _, d := range p.Devices {
		out.Devices = append(out.Devices, HouseholdProfileDevices(d))
	}
	for _, d := range p.DietTags {
		out.DietTags = append(out.DietTags, HouseholdProfileDietTags(d))
	}
	for _, s := range p.SlotTemplate {
		out.SlotTemplate = append(out.SlotTemplate, Slot{Weekday: Weekday(s.Weekday), Class: SlotClass(s.Class), MealsCovered: s.MealsCovered})
	}
	if len(p.Days) > 0 {
		days, err := convertJSON[map[string]DayRules](p.Days)
		if err == nil {
			out.Days = &days
		}
	}
	if p.LeftoverCapDays > 0 {
		out.LeftoverCapDays = &p.LeftoverCapDays
	}
	cur := p.CurrencyCode()
	current, outdated := p.PriceCurrent(), p.PriceOutdated()
	out.Currency, out.PriceCurrentDays, out.PriceOutdatedDays = &cur, &current, &outdated
	return out
}

func fromAPIProfile(p HouseholdProfile) household.Profile {
	out := household.Profile{
		DefaultServings: p.DefaultServings,
		Targets: household.Targets{
			ActiveMinutesMax: p.Targets.ActiveMinutesMax, TotalMinutesMax: p.Targets.TotalMinutesMax,
			CostPerServingMinMinor: p.Targets.CostPerServingMinMinor, CostPerServingMaxMinor: p.Targets.CostPerServingMaxMinor,
		},
		Schedule: household.Schedule{
			GenerationDeadline: household.Deadline(p.Schedule.GenerationDeadline),
			VotingOpens:        household.Deadline(p.Schedule.VotingOpens),
			VotingCloses:       household.Deadline(p.Schedule.VotingCloses),
			Finalization:       household.Deadline(p.Schedule.Finalization),
		},
	}
	for _, d := range p.Devices {
		out.Devices = append(out.Devices, string(d))
	}
	for _, d := range p.DietTags {
		out.DietTags = append(out.DietTags, string(d))
	}
	for _, s := range p.SlotTemplate {
		out.SlotTemplate = append(out.SlotTemplate, household.Slot{Weekday: string(s.Weekday), Class: household.SlotClass(s.Class), MealsCovered: s.MealsCovered})
	}
	if p.Days != nil {
		if days, err := convertJSON[map[string]household.DayRules](*p.Days); err == nil {
			out.Days = days
		}
	}
	if p.LeftoverCapDays != nil {
		out.LeftoverCapDays = *p.LeftoverCapDays
	}
	if p.Currency != nil {
		out.Currency = *p.Currency
	}
	if p.PriceCurrentDays != nil {
		out.PriceCurrentDays = *p.PriceCurrentDays
	}
	if p.PriceOutdatedDays != nil {
		out.PriceOutdatedDays = *p.PriceOutdatedDays
	}
	return out
}

func toAPIHousehold(h service.Household, role string) Household {
	out := Household{
		Id: h.ID, Name: h.Name, Timezone: h.Timezone, Profile: toAPIProfile(h.Profile),
		Version: int(h.Version), CreatedAt: h.CreatedAt, UpdatedAt: h.UpdatedAt,
	}
	if role != "" {
		r := Role(role)
		out.MyRole = &r
	}
	return out
}

func toAPIMember(m service.Member) Member {
	out := Member{UserId: m.UserID, DisplayName: m.DisplayName, Role: Role(m.Role), JoinedAt: m.JoinedAt}
	if m.Email != "" {
		out.Email = &m.Email
	}
	if m.Allergens != nil {
		list := make([]Allergen, 0, len(m.Allergens))
		for _, a := range m.Allergens {
			list = append(list, Allergen(a))
		}
		out.Allergens = &list
	}
	return out
}

func (s *apiServer) ListHouseholds(ctx context.Context, _ ListHouseholdsRequestObject) (ListHouseholdsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	_, hs, err := s.deps.Service.Me(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return ListHouseholds200JSONResponse{Items: toSummaries(hs)}, nil
}

func (s *apiServer) CreateHousehold(ctx context.Context, req CreateHouseholdRequestObject) (CreateHouseholdResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	tz := s.deps.Config.DefaultTimezone.String()
	if req.Body.Timezone != nil {
		tz = *req.Body.Timezone
	}
	h, err := s.deps.Service.CreateHousehold(ctx, p.User.ID, req.Body.Name, tz)
	if err != nil {
		return nil, err
	}
	etag, loc := ETag(h.Version), APIBasePath+"/households/"+h.ID
	return CreateHousehold201JSONResponse{Body: toAPIHousehold(h, "owner"),
		Headers: CreateHousehold201ResponseHeaders{ETag: &etag, Location: &loc}}, nil
}

func (s *apiServer) GetHousehold(ctx context.Context, req GetHouseholdRequestObject) (GetHouseholdResponseObject, error) {
	if t, ok := ServiceFrom(ctx); ok {
		h, err := s.deps.Service.HouseholdForService(ctx, t, req.HouseholdId, service.ScopeHouseholdRead)
		if err != nil {
			return nil, err
		}
		etag := ETag(h.Version)
		return GetHousehold200JSONResponse{Body: toAPIHousehold(h, ""), Headers: GetHousehold200ResponseHeaders{ETag: &etag}}, nil
	}
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	h, m, err := s.deps.Service.GetHousehold(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	etag := ETag(h.Version)
	return GetHousehold200JSONResponse{Body: toAPIHousehold(h, m.Role), Headers: GetHousehold200ResponseHeaders{ETag: &etag}}, nil
}

// expectedVersion parses If-Match for versioned updates. "*" means "any
// version"; the current one is then looked up.
func (s *apiServer) expectedVersion(ctx context.Context, userID, householdID string) (int64, error) {
	_, r := httpFrom(ctx)
	raw := unweak(strings.TrimSpace(r.Header.Get("If-Match"))) // weak tags: see unweak
	if raw == "" {
		return 0, preconditionError{ErrPreconditionRequired}
	}
	if raw == "*" {
		h, _, err := s.deps.Service.GetHousehold(ctx, userID, householdID)
		return h.Version, err
	}
	tag := strings.TrimPrefix(strings.Trim(raw, `"`), "v")
	v, err := strconv.ParseInt(tag, 10, 64)
	if err != nil || ETag(v) != raw {
		return 0, preconditionError{ErrPreconditionFailed}
	}
	return v, nil
}

func (s *apiServer) UpdateHousehold(ctx context.Context, req UpdateHouseholdRequestObject) (UpdateHouseholdResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	// Membership first, so foreign households answer 404 before any
	// precondition handling.
	if _, _, err := s.deps.Service.GetHousehold(ctx, p.User.ID, req.HouseholdId); err != nil {
		return nil, err
	}
	version, err := s.expectedVersion(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	patch := service.HouseholdPatch{Name: req.Body.Name, Timezone: req.Body.Timezone}
	if req.Body.Profile != nil {
		prof := fromAPIProfile(*req.Body.Profile)
		patch.Profile = &prof
	}
	h, err := s.deps.Service.UpdateHousehold(ctx, p.User.ID, req.HouseholdId, version, patch)
	if err != nil {
		return nil, err
	}
	_, m, err := s.deps.Service.GetHousehold(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	etag := ETag(h.Version)
	return UpdateHousehold200JSONResponse{Body: toAPIHousehold(h, m.Role), Headers: UpdateHousehold200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) ListMembers(ctx context.Context, req ListMembersRequestObject) (ListMembersResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	members, err := s.deps.Service.Members(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	out := MemberList{Items: make([]Member, 0, len(members))}
	for _, m := range members {
		out.Items = append(out.Items, toAPIMember(m))
	}
	return ListMembers200JSONResponse(out), nil
}

func (s *apiServer) UpdateMember(ctx context.Context, req UpdateMemberRequestObject) (UpdateMemberResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	patch := service.MemberPatch{}
	if req.Body.Role != nil {
		r := household.Role(*req.Body.Role)
		patch.Role = &r
	}
	if req.Body.Allergens != nil {
		list := make([]string, 0, len(*req.Body.Allergens))
		for _, a := range *req.Body.Allergens {
			list = append(list, string(a))
		}
		patch.Allergens = &list
	}
	m, err := s.deps.Service.UpdateMember(ctx, p.User.ID, req.HouseholdId, req.UserId, patch)
	if err != nil {
		return nil, err
	}
	return UpdateMember200JSONResponse(toAPIMember(m)), nil
}

func (s *apiServer) RemoveMember(ctx context.Context, req RemoveMemberRequestObject) (RemoveMemberResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RemoveMember(ctx, p.User.ID, req.HouseholdId, req.UserId); err != nil {
		return nil, err
	}
	return RemoveMember204Response{}, nil
}

func (s *apiServer) ListAuditEvents(ctx context.Context, req ListAuditEventsRequestObject) (ListAuditEventsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	_, r := httpFrom(ctx)
	page, fieldErrs := ParsePage(r)
	if len(fieldErrs) > 0 {
		v := &service.ValidationError{}
		for _, f := range fieldErrs {
			v.Fields = append(v.Fields, service.FieldError{Field: f.Field, Message: f.Message})
		}
		return nil, v
	}
	events, err := s.deps.Service.AuditPage(ctx, p.User.ID, req.HouseholdId, page.After, page.Limit+1)
	if err != nil {
		return nil, err
	}
	out := AuditEventList{Items: make([]AuditEvent, 0, len(events))}
	if len(events) > page.Limit {
		events = events[:page.Limit]
		next := EncodeCursor(events[len(events)-1].ID)
		out.NextCursor = &next
	}
	for _, e := range events {
		ev := AuditEvent{Id: e.ID, Action: e.Action, Result: AuditEventResult(e.Result), CreatedAt: e.CreatedAt}
		if e.ActorUserID != "" {
			ev.ActorUserId = &e.ActorUserID
		}
		if e.TargetType != "" {
			ev.TargetType, ev.TargetId = &e.TargetType, &e.TargetID
		}
		if len(e.Details) > 0 {
			d := e.Details
			ev.Details = &d
		}
		out.Items = append(out.Items, ev)
	}
	return ListAuditEvents200JSONResponse(out), nil
}
