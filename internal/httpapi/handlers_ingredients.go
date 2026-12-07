// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"strconv"
	"strings"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
	"github.com/RealNerDoe/GoMnom/internal/service"
)

// actorFrom returns the caller of a household-scoped operation that
// accepts both members and service accounts.
func actorFrom(ctx context.Context) (service.Actor, error) {
	if t, ok := ServiceFrom(ctx); ok {
		return service.TokenActor(t), nil
	}
	p, err := requireUser(ctx)
	if err != nil {
		return service.Actor{}, err
	}
	return service.UserActor(p.User.ID), nil
}

// precondition parses If-Match into a service precondition. A malformed
// or weak tag never matches.
func precondition(ctx context.Context) service.Precondition {
	_, r := httpFrom(ctx)
	raw := unweak(strings.TrimSpace(r.Header.Get("If-Match")))
	switch raw {
	case "":
		return service.Precondition{Missing: true}
	case "*":
		return service.Precondition{Any: true}
	}
	v, err := strconv.ParseInt(strings.TrimPrefix(strings.Trim(raw, `"`), "v"), 10, 64)
	if err != nil || v <= 0 || ETag(v) != raw {
		return service.Precondition{}
	}
	return service.Precondition{Version: v}
}

func ratString(v interface{ RatString() string }) *string {
	s := v.RatString()
	return &s
}

func toAPIIngredient(i catalog.Ingredient) Ingredient {
	out := Ingredient{
		Id: i.ID, Builtin: i.Builtin(), Synonyms: nonNilStrings(i.Synonyms),
		Dimension: IngredientDimension(i.Dimension), Category: IngredientCategory(i.Category),
		Packages: make([]IngredientPackage, 0, len(i.Packages)), Allergens: make([]Allergen, 0, len(i.Allergens)),
		ExcludesDiets: make([]DietTag, 0, len(i.ExcludesDiets)), Purchased: i.Purchased, Retired: i.Retired,
		Version: int(i.Version), CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt,
	}
	if i.Name.De != "" {
		out.Name.De = &i.Name.De
	}
	if i.Name.En != "" {
		out.Name.En = &i.Name.En
	}
	if i.GramsPerPiece != nil {
		out.GramsPerPiece = ratString(i.GramsPerPiece)
	}
	if i.DensityGPerML != nil {
		out.DensityGPerMl = ratString(i.DensityGPerML)
	}
	for _, p := range i.Packages {
		out.Packages = append(out.Packages, IngredientPackage{Unit: IngredientPackageUnit(p.Unit), Amount: p.Amount.RatString(),
			ContentUnit: IngredientPackageContentUnit(p.ContentUnit)})
	}
	for _, a := range i.Allergens {
		out.Allergens = append(out.Allergens, Allergen(a))
	}
	for _, d := range i.ExcludesDiets {
		out.ExcludesDiets = append(out.ExcludesDiets, DietTag(d))
	}
	return out
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func fromAPINames(n IngredientNames) catalog.Names {
	var out catalog.Names
	if n.De != nil {
		out.De = *n.De
	}
	if n.En != nil {
		out.En = *n.En
	}
	return out
}

// fromAPIPackages converts packages; bad amounts become a validation error.
func fromAPIPackages(in []IngredientPackage) ([]catalog.Package, error) {
	out := make([]catalog.Package, 0, len(in))
	for n, p := range in {
		a, err := quantity.ParseAmount(p.Amount)
		if err != nil {
			return nil, &service.ValidationError{Fields: []service.FieldError{{Field: "/packages/" + strconv.Itoa(n) + "/amount", Message: "must be a number such as 400 or 1/2"}}}
		}
		out = append(out, catalog.Package{Unit: quantity.Unit(p.Unit), Amount: a, ContentUnit: quantity.Unit(p.ContentUnit)})
	}
	return out, nil
}

func strs[T ~string](in []T) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = string(v)
	}
	return out
}

func (s *apiServer) ListIngredients(ctx context.Context, req ListIngredientsRequestObject) (ListIngredientsResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	ings, err := s.deps.Service.Ingredients(ctx, a, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	out := IngredientList{Items: make([]Ingredient, 0, len(ings))}
	for _, i := range ings {
		out.Items = append(out.Items, toAPIIngredient(i))
	}
	return ListIngredients200JSONResponse(out), nil
}

func (s *apiServer) CreateIngredient(ctx context.Context, req CreateIngredientRequestObject) (CreateIngredientResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := catalog.Ingredient{Name: fromAPINames(b.Name), Dimension: quantity.Dimension(b.Dimension), Category: string(b.Category), Purchased: true}
	if b.Synonyms != nil {
		in.Synonyms = *b.Synonyms
	}
	if b.Allergens != nil {
		in.Allergens = strs(*b.Allergens)
	}
	if b.ExcludesDiets != nil {
		in.ExcludesDiets = strs(*b.ExcludesDiets)
	}
	if b.Purchased != nil {
		in.Purchased = *b.Purchased
	}
	if in.GramsPerPiece, err = catalog.ParseRat(b.GramsPerPiece); err != nil {
		return nil, &service.ValidationError{Fields: []service.FieldError{{Field: "/gramsPerPiece", Message: "must be a number such as 110 or 1/3"}}}
	}
	if in.DensityGPerML, err = catalog.ParseRat(b.DensityGPerMl); err != nil {
		return nil, &service.ValidationError{Fields: []service.FieldError{{Field: "/densityGPerMl", Message: "must be a number such as 0.92 or 23/25"}}}
	}
	if b.Packages != nil {
		if in.Packages, err = fromAPIPackages(*b.Packages); err != nil {
			return nil, err
		}
	}
	ing, err := s.deps.Service.CreateIngredient(ctx, a, req.HouseholdId, in)
	if err != nil {
		return nil, err
	}
	etag, loc := ETag(ing.Version), APIBasePath+"/households/"+req.HouseholdId+"/ingredients/"+ing.ID
	return CreateIngredient201JSONResponse{Body: toAPIIngredient(ing), Headers: CreateIngredient201ResponseHeaders{ETag: &etag, Location: &loc}}, nil
}

func (s *apiServer) GetIngredient(ctx context.Context, req GetIngredientRequestObject) (GetIngredientResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	ing, err := s.deps.Service.Ingredient(ctx, a, req.HouseholdId, req.IngredientId)
	if err != nil {
		return nil, err
	}
	etag := ETag(ing.Version)
	return GetIngredient200JSONResponse{Body: toAPIIngredient(ing), Headers: GetIngredient200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) UpdateIngredient(ctx context.Context, req UpdateIngredientRequestObject) (UpdateIngredientResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	p := service.IngredientPatch{Synonyms: b.Synonyms, Category: (*string)(b.Category), Purchased: b.Purchased,
		GramsPerPiece: b.GramsPerPiece, DensityGPerML: b.DensityGPerMl}
	if b.Name != nil {
		n := fromAPINames(*b.Name)
		p.Name = &n
	}
	if b.Dimension != nil {
		d := quantity.Dimension(*b.Dimension)
		p.Dimension = &d
	}
	if b.Allergens != nil {
		v := strs(*b.Allergens)
		p.Allergens = &v
	}
	if b.ExcludesDiets != nil {
		v := strs(*b.ExcludesDiets)
		p.ExcludesDiets = &v
	}
	if b.Packages != nil {
		pk, err := fromAPIPackages(*b.Packages)
		if err != nil {
			return nil, err
		}
		p.Packages = &pk
	}
	ing, err := s.deps.Service.UpdateIngredient(ctx, a, req.HouseholdId, req.IngredientId, precondition(ctx), p)
	if err != nil {
		return nil, err
	}
	etag := ETag(ing.Version)
	return UpdateIngredient200JSONResponse{Body: toAPIIngredient(ing), Headers: UpdateIngredient200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) DeleteIngredient(ctx context.Context, req DeleteIngredientRequestObject) (DeleteIngredientResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeleteIngredient(ctx, a, req.HouseholdId, req.IngredientId); err != nil {
		return nil, err
	}
	return DeleteIngredient204Response{}, nil
}

func (s *apiServer) MatchIngredients(ctx context.Context, req MatchIngredientsRequestObject) (MatchIngredientsResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]service.MatchItem, len(req.Body.Items))
	for n, it := range req.Body.Items {
		items[n] = service.MatchItem{Text: it.Text}
		if it.Unit != nil {
			items[n].Unit = quantity.Unit(*it.Unit)
		}
	}
	results, err := s.deps.Service.MatchIngredients(ctx, a, req.HouseholdId, items)
	if err != nil {
		return nil, err
	}
	out := IngredientMatchResponse{Results: make([]IngredientMatch, 0, len(results))}
	for _, r := range results {
		type candidate = struct {
			Ingredient Ingredient `json:"ingredient"`
			Score      int        `json:"score"`
		}
		m := IngredientMatch{Confident: r.Confident, Candidates: make([]candidate, 0, len(r.Candidates))}
		for _, c := range r.Candidates {
			m.Candidates = append(m.Candidates, candidate{toAPIIngredient(c.Ingredient), c.Score})
		}
		out.Results = append(out.Results, m)
	}
	return MatchIngredients200JSONResponse(out), nil
}
