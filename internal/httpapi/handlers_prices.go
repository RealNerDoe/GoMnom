// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"sort"

	"github.com/RealNerDoe/GoMnom/internal/estimate"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func toAPIPrice(p storage.PriceEntry) (Price, error) {
	return convertJSON[Price](map[string]any{
		"id": p.ID, "ingredientId": p.IngredientID, "priceCents": p.Cents, "currency": service.Currency,
		"amount": p.Amount.RatString(), "unit": p.Unit, "store": p.Store, "observedOn": p.ObservedOn, "createdAt": p.CreatedAt,
	})
}

func toAPIPrices(entries []storage.PriceEntry) (PriceList, error) {
	out := PriceList{Items: make([]Price, 0, len(entries))}
	for _, e := range entries {
		p, err := toAPIPrice(e)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, p)
	}
	return out, nil
}

func nutrientMap(values map[string]float64) map[string]*float64 {
	out := map[string]*float64{}
	for _, k := range estimate.Nutrients {
		if v, ok := values[k]; ok {
			out[k] = &v
		} else {
			out[k] = nil
		}
	}
	return out
}

func toAPINutrition(n storage.NutritionEntry) (NutritionData, error) {
	return convertJSON[NutritionData](map[string]any{
		"ingredientId": n.IngredientID, "per100g": nutrientMap(n.Per100g), "source": n.Source, "sourceRef": n.SourceRef,
		"asOf": n.AsOf, "household": n.Household,
	})
}

func (s *apiServer) ListPrices(ctx context.Context, req ListPricesRequestObject) (ListPricesResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	current, err := s.deps.Service.CurrentPrices(ctx, a, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	entries := make([]storage.PriceEntry, 0, len(current))
	for _, e := range current {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].IngredientID < entries[j].IngredientID })
	out, err := toAPIPrices(entries)
	if err != nil {
		return nil, err
	}
	return ListPrices200JSONResponse(out), nil
}

func (s *apiServer) ListIngredientPrices(ctx context.Context, req ListIngredientPricesRequestObject) (ListIngredientPricesResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	hist, err := s.deps.Service.PriceHistory(ctx, a, req.HouseholdId, req.IngredientId)
	if err != nil {
		return nil, err
	}
	out, err := toAPIPrices(hist)
	if err != nil {
		return nil, err
	}
	return ListIngredientPrices200JSONResponse(out), nil
}

func (s *apiServer) AddPrice(ctx context.Context, req AddPriceRequestObject) (AddPriceResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := service.PriceInput{Cents: int64(b.PriceCents), Amount: b.Amount, Unit: quantity.Unit(b.Unit)}
	if b.Store != nil {
		in.Store = *b.Store
	}
	if b.ObservedOn != nil {
		in.ObservedOn = b.ObservedOn.String()
	}
	e, err := s.deps.Service.AddPrice(ctx, p.User.ID, req.HouseholdId, req.IngredientId, in)
	if err != nil {
		return nil, err
	}
	out, err := toAPIPrice(e)
	if err != nil {
		return nil, err
	}
	return AddPrice201JSONResponse(out), nil
}

func (s *apiServer) DeletePrice(ctx context.Context, req DeletePriceRequestObject) (DeletePriceResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeletePrice(ctx, p.User.ID, req.HouseholdId, req.PriceId); err != nil {
		return nil, err
	}
	return DeletePrice204Response{}, nil
}

func (s *apiServer) ListNutrition(ctx context.Context, req ListNutritionRequestObject) (ListNutritionResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	data, err := s.deps.Service.Nutrition(ctx, a, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(data))
	for id := range data {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := NutritionList{Items: make([]NutritionData, 0, len(ids))}
	for _, id := range ids {
		n, err := toAPINutrition(data[id])
		if err != nil {
			return nil, err
		}
		out.Items = append(out.Items, n)
	}
	return ListNutrition200JSONResponse(out), nil
}

func (s *apiServer) SetNutrition(ctx context.Context, req SetNutritionRequestObject) (SetNutritionResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	values, err := convertJSON[map[string]*float64](req.Body.Per100g)
	if err != nil {
		return nil, err
	}
	in := service.NutritionInput{Per100g: values, Source: req.Body.Source}
	if req.Body.SourceRef != nil {
		in.SourceRef = *req.Body.SourceRef
	}
	if req.Body.AsOf != nil {
		in.AsOf = *req.Body.AsOf
	}
	n, err := s.deps.Service.SetNutrition(ctx, p.User.ID, req.HouseholdId, req.IngredientId, in)
	if err != nil {
		return nil, err
	}
	out, err := toAPINutrition(n)
	if err != nil {
		return nil, err
	}
	return SetNutrition200JSONResponse(out), nil
}

func (s *apiServer) DeleteNutrition(ctx context.Context, req DeleteNutritionRequestObject) (DeleteNutritionResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeleteNutrition(ctx, p.User.ID, req.HouseholdId, req.IngredientId); err != nil {
		return nil, err
	}
	return DeleteNutrition204Response{}, nil
}

func missingList(in []estimate.Missing) []map[string]string {
	out := make([]map[string]string, 0, len(in))
	for _, m := range in {
		out = append(out, map[string]string{"field": m.Field, "reason": m.Reason})
	}
	return out
}

func (s *apiServer) EstimateRecipe(ctx context.Context, req EstimateRecipeRequestObject) (EstimateRecipeResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	est, err := s.deps.Service.EstimateRecipe(ctx, a, req.HouseholdId, req.RecipeId, servingsParam(req.Params.Servings))
	if err != nil {
		return nil, err
	}
	cost := map[string]any{"totalCents": est.Cost.TotalCents, "perServingCents": est.Cost.PerServingCents,
		"knownCents": est.Cost.KnownCents, "missing": missingList(est.Cost.Missing)}
	if est.Cost.OldestPrice != "" {
		cost["oldestPrice"] = est.Cost.OldestPrice
	}
	sources := est.Nutrition.Sources
	if sources == nil {
		sources = []string{}
	}
	out, err := convertJSON[RecipeEstimate](map[string]any{
		"servings": est.Servings, "currency": service.Currency, "cost": cost,
		"nutrition": map[string]any{"perServing": est.Nutrition.PerServing, "missing": missingList(est.Nutrition.Missing), "sources": sources},
	})
	if err != nil {
		return nil, err
	}
	return EstimateRecipe200JSONResponse(out), nil
}
