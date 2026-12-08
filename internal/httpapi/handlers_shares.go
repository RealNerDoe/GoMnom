// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Sharing recipes by invitation (ADR 0015).

func toAPIRecipeShare(sh storage.RecipeShare, now time.Time) RecipeShare {
	out := RecipeShare{Id: sh.ID, Version: sh.RecipeVersion, IncludeSource: sh.IncludeSource, CreatedBy: sh.CreatedByName,
		CreatedAt: sh.CreatedAt, ExpiresAt: sh.ExpiresAt, Status: RecipeShareStatus(sh.Status(now))}
	for _, t := range []*time.Time{sh.AcceptedAt, sh.DeclinedAt, sh.RevokedAt} {
		if t != nil {
			out.ClosedAt = t
			break
		}
	}
	return out
}

func (s *apiServer) ListRecipeShares(ctx context.Context, req ListRecipeSharesRequestObject) (ListRecipeSharesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.deps.Service.RecipeShares(ctx, p.User.ID, req.HouseholdId, req.RecipeId)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := RecipeShareList{Items: make([]RecipeShare, 0, len(list))}
	for _, sh := range list {
		out.Items = append(out.Items, toAPIRecipeShare(sh, now))
	}
	return ListRecipeShares200JSONResponse(out), nil
}

func (s *apiServer) CreateRecipeShare(ctx context.Context, req CreateRecipeShareRequestObject) (CreateRecipeShareResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	days, include := 0, true
	if req.Body != nil {
		if req.Body.ExpiresInDays != nil {
			days = *req.Body.ExpiresInDays
		}
		if req.Body.IncludeSource != nil {
			include = *req.Body.IncludeSource
		}
	}
	sh, token, err := s.deps.Service.CreateRecipeShare(ctx, p.User.ID, req.HouseholdId, req.RecipeId, days, include)
	if err != nil {
		return nil, err
	}
	w, r := httpFrom(ctx)
	w.Header().Set("Cache-Control", "no-store")
	return CreateRecipeShare201JSONResponse(RecipeShareCreated{Share: toAPIRecipeShare(sh, time.Now()), Token: token,
		Url: s.publicOrigin(r) + "/share#" + token}), nil
}

func (s *apiServer) RevokeRecipeShare(ctx context.Context, req RevokeRecipeShareRequestObject) (RevokeRecipeShareResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.RevokeRecipeShare(ctx, p.User.ID, req.HouseholdId, req.RecipeId, req.ShareId); err != nil {
		return nil, err
	}
	return RevokeRecipeShare204Response{}, nil
}

func (s *apiServer) PreviewRecipeShare(ctx context.Context, req PreviewRecipeShareRequestObject) (PreviewRecipeShareResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	pv, err := s.deps.Service.PreviewRecipeShare(ctx, p.User.ID, req.Body.Token)
	if err != nil {
		return nil, err
	}
	content, err := convertJSON[RecipeContent](pv.Content)
	if err != nil {
		return nil, err
	}
	derived, err := convertJSON[RecipeDerived](map[string]any{
		"allergens": pv.Derived.Allergens, "diets": pv.Derived.Diets, "issues": toAPIIssues(pv.Derived.Issues),
	})
	if err != nil {
		return nil, err
	}
	out := RecipeSharePreview{SharedBy: pv.SharedBy, ExpiresAt: pv.ExpiresAt, Content: content, Derived: derived,
		Targets: make([]RecipeShareTarget, 0, len(pv.Targets))}
	for _, t := range pv.Targets {
		rt := RecipeShareTarget{HouseholdId: t.HouseholdID, Name: t.Name, Own: t.Own}
		if t.ExistingCopy != "" {
			id := t.ExistingCopy
			rt.ExistingCopyId = &id
		}
		out.Targets = append(out.Targets, rt)
	}
	return PreviewRecipeShare200JSONResponse(out), nil
}

func (s *apiServer) AcceptRecipeShare(ctx context.Context, req AcceptRecipeShareRequestObject) (AcceptRecipeShareResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.deps.Service.AcceptRecipeShare(ctx, p.User.ID, req.Body.Token, req.Body.HouseholdId)
	if err != nil {
		return nil, err
	}
	return AcceptRecipeShare201JSONResponse(RecipeShareAccepted{HouseholdId: req.Body.HouseholdId, RecipeId: id}), nil
}

func (s *apiServer) DeclineRecipeShare(ctx context.Context, req DeclineRecipeShareRequestObject) (DeclineRecipeShareResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeclineRecipeShare(ctx, p.User.ID, req.Body.Token); err != nil {
		return nil, err
	}
	return DeclineRecipeShare204Response{}, nil
}
