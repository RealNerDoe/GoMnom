// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

func toAPINames(n catalog.Names) IngredientNames {
	var out IngredientNames
	if n.De != "" {
		out.De = &n.De
	}
	if n.En != "" {
		out.En = &n.En
	}
	return out
}

func toAPIDiet(d service.Diet) Diet {
	out := Diet{Allergens: make([]Allergen, 0, len(d.Allergens)), ExcludedIngredients: make([]ExcludedIngredient, 0, len(d.Excluded))}
	for _, a := range d.Allergens {
		out.Allergens = append(out.Allergens, Allergen(a))
	}
	for _, e := range d.Excluded {
		out.ExcludedIngredients = append(out.ExcludedIngredients, ExcludedIngredient{Id: e.ID, Name: toAPINames(e.Names)})
	}
	return out
}

func (s *apiServer) GetMyDiet(ctx context.Context, _ GetMyDietRequestObject) (GetMyDietResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.deps.Service.MyDiet(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	return GetMyDiet200JSONResponse(toAPIDiet(d)), nil
}

func (s *apiServer) SetMyDiet(ctx context.Context, req SetMyDietRequestObject) (SetMyDietResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	allergens := make([]string, 0, len(req.Body.Allergens))
	for _, a := range req.Body.Allergens {
		allergens = append(allergens, string(a))
	}
	d, err := s.deps.Service.SetMyDiet(ctx, p.User.ID, allergens, req.Body.ExcludedIngredients)
	if err != nil {
		return nil, err
	}
	return SetMyDiet200JSONResponse(toAPIDiet(d)), nil
}
