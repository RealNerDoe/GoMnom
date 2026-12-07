// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"errors"

	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Consent page and connected apps of the remote MCP endpoint (ADR 0013).

func oauthOff(err error) error {
	if errors.Is(err, service.ErrOAuthDisabled) {
		return service.ErrNotFound
	}
	return err
}

func (s *apiServer) GetOAuthRequest(ctx context.Context, req GetOAuthRequestRequestObject) (GetOAuthRequestResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.deps.Service.AuthorizationRequest(ctx, p.User.ID, req.RequestId)
	if err != nil {
		return nil, oauthOff(err)
	}
	out := OAuthConsentRequest{ClientId: r.ClientID, ClientName: r.ClientName, VerifiedDomain: r.Metadata, RedirectHost: r.RedirectHost,
		Scopes: toAPIScopes(r.Scopes), ExpiresAt: r.ExpiresAt, Households: make([]OAuthConsentHousehold, 0, len(r.Households))}
	if r.ClientURI != "" {
		out.ClientUri = &r.ClientURI
	}
	for _, h := range r.Households {
		out.Households = append(out.Households, OAuthConsentHousehold{Id: h.ID, Name: h.Name, Role: Role(h.Role), Scopes: toAPIScopes(h.Scopes)})
	}
	return GetOAuthRequest200JSONResponse(out), nil
}

func (s *apiServer) ApproveOAuthRequest(ctx context.Context, req ApproveOAuthRequestRequestObject) (ApproveOAuthRequestResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	url, err := s.deps.Service.ApproveAuthorization(ctx, p.User.ID, req.RequestId, req.Body.HouseholdId, fromAPIScopes(req.Body.Scopes))
	if err != nil {
		return nil, oauthOff(err)
	}
	return ApproveOAuthRequest200JSONResponse{RedirectUrl: url}, nil
}

func (s *apiServer) DenyOAuthRequest(ctx context.Context, req DenyOAuthRequestRequestObject) (DenyOAuthRequestResponseObject, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	url, err := s.deps.Service.DenyAuthorization(ctx, req.RequestId)
	if err != nil {
		return nil, oauthOff(err)
	}
	return DenyOAuthRequest200JSONResponse{RedirectUrl: url}, nil
}

func toConnectedApps(list []storage.OAuthGrant) ConnectedAppList {
	out := ConnectedAppList{Items: make([]ConnectedApp, 0, len(list))}
	for _, g := range list {
		a := ConnectedApp{Id: g.ID, ClientName: g.ClientName, HouseholdId: g.HouseholdID, UserName: g.UserName, Scopes: toAPIScopes(g.Scopes),
			CreatedAt: g.CreatedAt, LastUsedAt: g.LastUsedAt}
		if g.ClientURI != "" {
			a.ClientUri = &g.ClientURI
		}
		out.Items = append(out.Items, a)
	}
	return out
}

func (s *apiServer) ListMyConnectedApps(ctx context.Context, _ ListMyConnectedAppsRequestObject) (ListMyConnectedAppsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.deps.Service.MyOAuthGrants(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return ListMyConnectedApps200JSONResponse(toConnectedApps(list)), nil
}

func (s *apiServer) RevokeMyConnectedApp(ctx context.Context, req RevokeMyConnectedAppRequestObject) (RevokeMyConnectedAppResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RevokeOAuthGrant(ctx, p.User.ID, "", req.GrantId); err != nil {
		return nil, err
	}
	return RevokeMyConnectedApp204Response{}, nil
}

func (s *apiServer) ListConnectedApps(ctx context.Context, req ListConnectedAppsRequestObject) (ListConnectedAppsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.deps.Service.HouseholdOAuthGrants(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	return ListConnectedApps200JSONResponse(toConnectedApps(list)), nil
}

func (s *apiServer) RevokeConnectedApp(ctx context.Context, req RevokeConnectedAppRequestObject) (RevokeConnectedAppResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RevokeOAuthGrant(ctx, p.User.ID, req.HouseholdId, req.GrantId); err != nil {
		return nil, err
	}
	return RevokeConnectedApp204Response{}, nil
}
