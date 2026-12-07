// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"

	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func toAPIScopes(in []string) []Scope {
	out := make([]Scope, 0, len(in))
	for _, s := range in {
		out = append(out, Scope(s))
	}
	return out
}

func fromAPIScopes(in []Scope) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		out = append(out, string(s))
	}
	return out
}

func toAPIServiceAccount(a storage.ServiceAccount) ServiceAccount {
	out := ServiceAccount{Id: a.ID, Name: a.Name, Scopes: toAPIScopes(a.Scopes), CreatedAt: a.CreatedAt,
		ExpiresAt: a.ExpiresAt, LastUsedAt: a.LastUsedAt}
	if a.TokenHint != "" {
		out.TokenHint = &a.TokenHint
	}
	return out
}

func (s *apiServer) ListServiceAccounts(ctx context.Context, req ListServiceAccountsRequestObject) (ListServiceAccountsResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.deps.Service.ServiceAccounts(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	out := ServiceAccountList{Items: make([]ServiceAccount, 0, len(list))}
	for _, a := range list {
		out.Items = append(out.Items, toAPIServiceAccount(a))
	}
	return ListServiceAccounts200JSONResponse(out), nil
}

func (s *apiServer) CreateServiceAccount(ctx context.Context, req CreateServiceAccountRequestObject) (CreateServiceAccountResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	days := 0
	if req.Body.ExpiresInDays != nil {
		days = *req.Body.ExpiresInDays
	}
	acc, token, err := s.deps.Service.CreateServiceAccount(ctx, p.Session, req.HouseholdId, req.Body.Name, fromAPIScopes(req.Body.Scopes), days)
	if err != nil {
		return nil, err
	}
	return CreateServiceAccount201JSONResponse{ServiceAccount: toAPIServiceAccount(acc), Token: token}, nil
}

func (s *apiServer) UpdateServiceAccount(ctx context.Context, req UpdateServiceAccountRequestObject) (UpdateServiceAccountResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	var scopes *[]string
	if req.Body.Scopes != nil {
		sc := fromAPIScopes(*req.Body.Scopes)
		scopes = &sc
	}
	acc, err := s.deps.Service.UpdateServiceAccount(ctx, p.Session, req.HouseholdId, req.ServiceAccountId, req.Body.Name, scopes)
	if err != nil {
		return nil, err
	}
	return UpdateServiceAccount200JSONResponse(toAPIServiceAccount(acc)), nil
}

func (s *apiServer) RotateServiceToken(ctx context.Context, req RotateServiceTokenRequestObject) (RotateServiceTokenResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	days := 0
	if req.Body != nil && req.Body.ExpiresInDays != nil {
		days = *req.Body.ExpiresInDays
	}
	acc, token, err := s.deps.Service.RotateServiceToken(ctx, p.Session, req.HouseholdId, req.ServiceAccountId, days)
	if err != nil {
		return nil, err
	}
	return RotateServiceToken200JSONResponse{ServiceAccount: toAPIServiceAccount(acc), Token: token}, nil
}

func (s *apiServer) DeleteServiceAccount(ctx context.Context, req DeleteServiceAccountRequestObject) (DeleteServiceAccountResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeleteServiceAccount(ctx, p.User.ID, req.HouseholdId, req.ServiceAccountId); err != nil {
		return nil, err
	}
	return DeleteServiceAccount204Response{}, nil
}

func (s *apiServer) GetServiceAccountSelf(ctx context.Context, _ GetServiceAccountSelfRequestObject) (GetServiceAccountSelfResponseObject, error) {
	t, ok := ServiceFrom(ctx)
	if !ok {
		if _, isUser := PrincipalFrom(ctx); isUser {
			return nil, service.ErrForbidden
		}
		return nil, service.ErrUnauthenticated
	}
	return GetServiceAccountSelf200JSONResponse{Id: t.Account.ID, Name: t.Account.Name, HouseholdId: t.Account.HouseholdID,
		Scopes: toAPIScopes(t.Account.Scopes), ExpiresAt: t.ExpiresAt}, nil
}
