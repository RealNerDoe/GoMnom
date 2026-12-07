// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// publicOrigin is the base for links shown to users: the configured public
// URL, otherwise the origin of the request.
func (s *apiServer) publicOrigin(r *http.Request) string {
	if u := s.deps.Config.PublicBaseURL; u != nil {
		return u.String()
	}
	scheme := "http"
	if IsSecure(r.Context()) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func toAPIInvitation(inv storage.Invitation) Invitation {
	return Invitation{Id: inv.ID, Role: Role(inv.Role), Label: inv.Label, CreatedBy: inv.CreatedByName,
		CreatedAt: inv.CreatedAt, ExpiresAt: inv.ExpiresAt}
}

func (s *apiServer) CreateInvitation(ctx context.Context, req CreateInvitationRequestObject) (CreateInvitationResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	label, days := "", 0
	if req.Body.Label != nil {
		label = *req.Body.Label
	}
	if req.Body.ExpiresInDays != nil {
		days = *req.Body.ExpiresInDays
	}
	inv, token, err := s.deps.Service.CreateInvitation(ctx, p.User.ID, req.HouseholdId, household.Role(req.Body.Role), label, days)
	if err != nil {
		return nil, err
	}
	inv.CreatedByName = p.User.DisplayName
	_, r := httpFrom(ctx)
	out := CreateInvitation201JSONResponse{Invitation: toAPIInvitation(inv), Token: token, Url: s.publicOrigin(r) + "/invite#" + token}
	if req.Body.Email != nil {
		sent := true
		if err := s.deps.Service.SendInvitationMail(ctx, p.User.ID, req.HouseholdId, string(*req.Body.Email), token, inv.ExpiresAt); err != nil {
			// The invitation stands; the link can still be shared by hand.
			s.deps.Logger.WarnContext(ctx, "invitation mail not sent", "error", err.Error())
			sent = false
			msg := "The e-mail could not be sent; share the link instead."
			var limited *service.RateLimitedError
			switch {
			case errors.Is(err, service.ErrChannelUnavailable):
				msg = "E-mail is not configured on this instance; share the link instead."
			case errors.Is(err, service.ErrNoPublicURL):
				msg = "Mails with links need GOMNOM_PUBLIC_BASE_URL; share the link instead."
			case errors.As(err, &limited):
				msg = "Too many invitation mails for now; share the link instead."
			}
			out.EmailError = &msg
		}
		out.EmailSent = &sent
	}
	return out, nil
}

func (s *apiServer) ListInvitations(ctx context.Context, req ListInvitationsRequestObject) (ListInvitationsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.deps.Service.Invitations(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	out := InvitationList{Items: make([]Invitation, 0, len(list))}
	for _, inv := range list {
		out.Items = append(out.Items, toAPIInvitation(inv))
	}
	return ListInvitations200JSONResponse(out), nil
}

func (s *apiServer) RevokeInvitation(ctx context.Context, req RevokeInvitationRequestObject) (RevokeInvitationResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RevokeInvitation(ctx, p.User.ID, req.HouseholdId, req.InvitationId); err != nil {
		return nil, err
	}
	return RevokeInvitation204Response{}, nil
}

// invitationAttempt rate limits token guessing per client address.
func (s *apiServer) invitationAttempt(ctx context.Context, err error) error {
	if errors.Is(err, service.ErrInvitationInvalid) {
		s.deps.LoginIPLimiter.Allow(ClientIPFrom(ctx).String())
	}
	return err
}

func (s *apiServer) checkInvitationLimit(ctx context.Context) error {
	if ok, wait := s.deps.LoginIPLimiter.Peek(ClientIPFrom(ctx).String()); !ok {
		return rateLimitedError{wait}
	}
	return nil
}

func (s *apiServer) PreviewInvitation(ctx context.Context, req PreviewInvitationRequestObject) (PreviewInvitationResponseObject, error) {
	if err := s.checkInvitationLimit(ctx); err != nil {
		return nil, err
	}
	prev, err := s.deps.Service.PreviewInvitation(ctx, req.Body.Token)
	if err != nil {
		return nil, s.invitationAttempt(ctx, err)
	}
	return PreviewInvitation200JSONResponse{HouseholdName: prev.HouseholdName, Role: Role(prev.Role),
		InvitedBy: prev.InvitedBy, ExpiresAt: prev.ExpiresAt}, nil
}

func (s *apiServer) AcceptInvitation(ctx context.Context, req AcceptInvitationRequestObject) (AcceptInvitationResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkInvitationLimit(ctx); err != nil {
		return nil, err
	}
	if _, err := s.deps.Service.AcceptInvitation(ctx, p.User.ID, req.Body.Token); err != nil {
		return nil, s.invitationAttempt(ctx, err)
	}
	me, err := s.me(ctx, p.User.ID, p.Session.CSRFToken)
	if err != nil {
		return nil, err
	}
	return AcceptInvitation200JSONResponse(me), nil
}

func (s *apiServer) RegisterWithInvitation(ctx context.Context, req RegisterWithInvitationRequestObject) (RegisterWithInvitationResponseObject, error) {
	if err := s.checkInvitationLimit(ctx); err != nil {
		return nil, err
	}
	w, r := httpFrom(ctx)
	locale := "en"
	if req.Body.Locale != nil {
		locale = string(*req.Body.Locale)
	}
	ns, err := s.deps.Service.RegisterWithInvitation(ctx, service.RegisterInput{
		Token: req.Body.Token, Email: req.Body.Email, DisplayName: req.Body.DisplayName,
		Password: req.Body.Password, Locale: locale, UserAgent: r.UserAgent(),
	})
	if err != nil {
		return nil, s.invitationAttempt(ctx, err)
	}
	setSessionCookie(w, r, ns.Token, ns.Session.AbsoluteExpiresAt)
	me, err := s.me(ctx, ns.User.ID, ns.Session.CSRFToken)
	if err != nil {
		return nil, err
	}
	return RegisterWithInvitation200JSONResponse(me), nil
}

func (s *apiServer) TransferOwnership(ctx context.Context, req TransferOwnershipRequestObject) (TransferOwnershipResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.TransferOwnership(ctx, p.Session, req.HouseholdId, req.Body.UserId); err != nil {
		return nil, err
	}
	return TransferOwnership204Response{}, nil
}

func (s *apiServer) DeleteHousehold(ctx context.Context, req DeleteHouseholdRequestObject) (DeleteHouseholdResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeleteHousehold(ctx, p.Session, req.HouseholdId); err != nil {
		return nil, err
	}
	return DeleteHousehold204Response{}, nil
}
