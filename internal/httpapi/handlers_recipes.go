// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// convertJSON maps between the generated API types and the domain types,
// which share their JSON shape.
func convertJSON[T any](in any) (T, error) {
	var out T
	b, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(b, &out)
}

func toAPIRecipe(v service.RecipeView, scaledFrom int) (Recipe, error) {
	content, err := convertJSON[RecipeContent](v.Content)
	if err != nil {
		return Recipe{}, err
	}
	derived, err := convertJSON[RecipeDerived](map[string]any{
		"allergens": v.Derived.Allergens, "diets": v.Derived.Diets, "issues": toAPIIssues(v.Derived.Issues),
	})
	if err != nil {
		return Recipe{}, err
	}
	r := v.Recipe
	out := Recipe{
		Id: r.ID, CurrentVersion: r.CurrentVersion, Version: v.Version.Number, VersionCreatedAt: v.Version.CreatedAt,
		Origin: RecipeOrigin(r.Origin), Favorite: r.Favorite, EveryWeeks: r.EveryWeeks, InVotes: r.InVotes, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Content: content, Derived: derived,
	}
	if v.Version.Note != "" {
		out.VersionNote = &v.Version.Note
	}
	if r.SourceURL != "" {
		out.SourceUrl = &r.SourceURL
	}
	if r.SharedBy != "" {
		out.SharedBy = &r.SharedBy
	}
	if scaledFrom != 0 {
		out.ScaledFrom = &scaledFrom
	}
	return out, nil
}

func toAPIIssues(in []recipe.Issue) []map[string]string {
	out := make([]map[string]string, 0, len(in))
	for _, i := range in {
		out = append(out, map[string]string{"field": i.Field, "code": i.Code})
	}
	return out
}

func toAPIRecipeSummary(r storage.Recipe) RecipeSummary {
	return RecipeSummary{
		Id: r.ID, Title: r.Title, Tags: nonNilStrings(r.Tags), Servings: r.Servings, ActiveMinutes: r.ActiveMinutes, TotalMinutes: r.TotalMinutes,
		BatchSuitable: r.BatchSuitable, UnmappedCount: r.Unmapped, Favorite: r.Favorite, EveryWeeks: r.EveryWeeks, InVotes: r.InVotes,
		CurrentVersion: r.CurrentVersion, UpdatedAt: r.UpdatedAt,
	}
}

func fromAPIRecipeWrite(w RecipeWrite) (recipe.Content, string, error) {
	c, err := convertJSON[recipe.Content](w.Content)
	if err != nil {
		return c, "", err
	}
	note := ""
	if w.Note != nil {
		note = *w.Note
	}
	return c, note, nil
}

func originFor(a service.Actor) string {
	if a.Token != nil {
		return service.OriginAgent
	}
	return service.OriginManual
}

func (s *apiServer) ListRecipes(ctx context.Context, req ListRecipesRequestObject) (ListRecipesResponseObject, error) {
	a, err := actorFrom(ctx)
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
	p := req.Params
	q := service.RecipeQuery{Limit: page.Limit, After: page.After}
	if p.Q != nil {
		q.Text = *p.Q
	}
	if p.Tag != nil {
		q.Tags = *p.Tag
	}
	if p.Device != nil {
		q.Device = string(*p.Device)
	}
	if p.Favorites != nil {
		q.FavoritesOnly = *p.Favorites
	}
	if p.Batch != nil {
		q.BatchOnly = *p.Batch
	}
	if p.HideExcluded != nil {
		q.HideExcluded = *p.HideExcluded
	}
	q.InVotes = p.InVotes
	if p.MaxTotalMinutes != nil {
		q.MaxTotalMinutes = *p.MaxTotalMinutes
	}
	items, next, err := s.deps.Service.Recipes(ctx, a, req.HouseholdId, q)
	if err != nil {
		return nil, err
	}
	out := RecipeSummaryList{Items: make([]RecipeSummary, 0, len(items))}
	for _, it := range items {
		out.Items = append(out.Items, toAPIRecipeSummary(it))
	}
	if next != "" {
		c := EncodeCursor(next)
		out.NextCursor = &c
	}
	return ListRecipes200JSONResponse(out), nil
}

func (s *apiServer) CreateRecipe(ctx context.Context, req CreateRecipeRequestObject) (CreateRecipeResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	c, note, err := fromAPIRecipeWrite(*req.Body)
	if err != nil {
		return nil, err
	}
	v, err := s.deps.Service.CreateRecipe(ctx, a, req.HouseholdId, c, originFor(a), note)
	if err != nil {
		return nil, err
	}
	out, err := toAPIRecipe(v, 0)
	if err != nil {
		return nil, err
	}
	etag, loc := ETag(int64(v.Recipe.CurrentVersion)), APIBasePath+"/households/"+req.HouseholdId+"/recipes/"+v.Recipe.ID
	return CreateRecipe201JSONResponse{Body: out, Headers: CreateRecipe201ResponseHeaders{ETag: &etag, Location: &loc}}, nil
}

func (s *apiServer) ListRecipeTags(ctx context.Context, req ListRecipeTagsRequestObject) (ListRecipeTagsResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	tags, err := s.deps.Service.RecipeTags(ctx, a, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(tags))
	for t := range tags {
		names = append(names, t)
	}
	sort.Strings(names)
	type item = struct {
		Count int    `json:"count"`
		Tag   string `json:"tag"`
	}
	out := RecipeTagList{Items: make([]item, 0, len(names))}
	for _, t := range names {
		out.Items = append(out.Items, item{tags[t], t})
	}
	return ListRecipeTags200JSONResponse(out), nil
}

func servingsParam(p *Servings) int {
	if p == nil {
		return 0
	}
	return *p
}

func (s *apiServer) GetRecipe(ctx context.Context, req GetRecipeRequestObject) (GetRecipeResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	servings := servingsParam(req.Params.Servings)
	v, err := s.deps.Service.Recipe(ctx, a, req.HouseholdId, req.RecipeId, 0, servings)
	if err != nil {
		return nil, err
	}
	out, err := toAPIRecipe(v, scaledFrom(v, servings))
	if err != nil {
		return nil, err
	}
	etag := ETag(int64(v.Recipe.CurrentVersion))
	return GetRecipe200JSONResponse{Body: out, Headers: GetRecipe200ResponseHeaders{ETag: &etag}}, nil
}

// scaledFrom returns the written servings when the view was scaled.
func scaledFrom(v service.RecipeView, servings int) int {
	if servings == 0 {
		return 0
	}
	var orig recipe.Content
	if err := json.Unmarshal(v.Version.Content, &orig); err != nil {
		return 0
	}
	return orig.Servings
}

func (s *apiServer) UpdateRecipe(ctx context.Context, req UpdateRecipeRequestObject) (UpdateRecipeResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	c, note, err := fromAPIRecipeWrite(*req.Body)
	if err != nil {
		return nil, err
	}
	v, err := s.deps.Service.UpdateRecipe(ctx, a, req.HouseholdId, req.RecipeId, precondition(ctx), c, note)
	if err != nil {
		return nil, err
	}
	out, err := toAPIRecipe(v, 0)
	if err != nil {
		return nil, err
	}
	etag := ETag(int64(v.Recipe.CurrentVersion))
	return UpdateRecipe200JSONResponse{Body: out, Headers: UpdateRecipe200ResponseHeaders{ETag: &etag}}, nil
}

func (s *apiServer) DeleteRecipe(ctx context.Context, req DeleteRecipeRequestObject) (DeleteRecipeResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.DeleteRecipe(ctx, a, req.HouseholdId, req.RecipeId); err != nil {
		return nil, err
	}
	return DeleteRecipe204Response{}, nil
}

func (s *apiServer) ListRecipeVersions(ctx context.Context, req ListRecipeVersionsRequestObject) (ListRecipeVersionsResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	vs, err := s.deps.Service.RecipeVersions(ctx, a, req.HouseholdId, req.RecipeId)
	if err != nil {
		return nil, err
	}
	out := RecipeVersionList{Items: make([]RecipeVersionInfo, 0, len(vs))}
	for _, v := range vs {
		info := RecipeVersionInfo{Version: v.Number, Note: v.Note, CreatedAt: v.CreatedAt}
		if v.CreatedBy != "" {
			info.CreatedByUserId = &v.CreatedBy
		}
		if v.CreatedByService != "" {
			info.CreatedByServiceAccountId = &v.CreatedByService
		}
		out.Items = append(out.Items, info)
	}
	return ListRecipeVersions200JSONResponse(out), nil
}

func (s *apiServer) GetRecipeVersion(ctx context.Context, req GetRecipeVersionRequestObject) (GetRecipeVersionResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	servings := servingsParam(req.Params.Servings)
	v, err := s.deps.Service.Recipe(ctx, a, req.HouseholdId, req.RecipeId, req.Version, servings)
	if err != nil {
		return nil, err
	}
	out, err := toAPIRecipe(v, scaledFrom(v, servings))
	if err != nil {
		return nil, err
	}
	return GetRecipeVersion200JSONResponse(out), nil
}

func (s *apiServer) AddFavorite(ctx context.Context, req AddFavoriteRequestObject) (AddFavoriteResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.SetFavorite(ctx, p.User.ID, req.HouseholdId, req.RecipeId, true); err != nil {
		return nil, err
	}
	return AddFavorite204Response{}, nil
}

func (s *apiServer) RemoveFavorite(ctx context.Context, req RemoveFavoriteRequestObject) (RemoveFavoriteResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.SetFavorite(ctx, p.User.ID, req.HouseholdId, req.RecipeId, false); err != nil {
		return nil, err
	}
	return RemoveFavorite204Response{}, nil
}

func (s *apiServer) SetRecurrence(ctx context.Context, req SetRecurrenceRequestObject) (SetRecurrenceResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	every := req.Body.EveryWeeks
	if every == 0 {
		every = -1 // 0 means "remove" in the service; the API uses DELETE for that
	}
	if err := s.deps.Service.SetRecurrence(ctx, p.User.ID, req.HouseholdId, req.RecipeId, every); err != nil {
		return nil, err
	}
	return SetRecurrence204Response{}, nil
}

func (s *apiServer) DeleteRecurrence(ctx context.Context, req DeleteRecurrenceRequestObject) (DeleteRecurrenceResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.SetRecurrence(ctx, p.User.ID, req.HouseholdId, req.RecipeId, 0); err != nil {
		return nil, err
	}
	return DeleteRecurrence204Response{}, nil
}

func (s *apiServer) ExcludeFromVotes(ctx context.Context, req ExcludeFromVotesRequestObject) (ExcludeFromVotesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.SetInVotes(ctx, p.User.ID, req.HouseholdId, req.RecipeId, false); err != nil {
		return nil, err
	}
	return ExcludeFromVotes204Response{}, nil
}

func (s *apiServer) IncludeInVotes(ctx context.Context, req IncludeInVotesRequestObject) (IncludeInVotesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Service.SetInVotes(ctx, p.User.ID, req.HouseholdId, req.RecipeId, true); err != nil {
		return nil, err
	}
	return IncludeInVotes204Response{}, nil
}

func (s *apiServer) AddStarterRecipes(ctx context.Context, req AddStarterRecipesRequestObject) (AddStarterRecipesResponseObject, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.deps.Service.SeedRecipes(ctx, p.User.ID, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	return AddStarterRecipes200JSONResponse(StarterResult{Created: res.Created, Skipped: res.Skipped}), nil
}

func (s *apiServer) ImportRecipes(ctx context.Context, req ImportRecipesRequestObject) (ImportRecipesResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	contents := make([]service.PortableRecipe, 0, len(req.Body.Recipes))
	for _, r := range req.Body.Recipes {
		c, err := convertJSON[recipe.Content](r.Content)
		if err != nil {
			return nil, err
		}
		contents = append(contents, service.PortableRecipe{Content: c, InVotes: r.InVotes == nil || *r.InVotes})
	}
	formatOK := req.Body.Format.Valid() && req.Body.Version.Valid()
	res, err := s.deps.Service.ImportRecipes(ctx, a, req.HouseholdId, contents, formatOK)
	if err != nil {
		return nil, err
	}
	out := ImportResult{Items: make([]RecipeSummary, 0, len(res.Recipes)), Remapped: res.Remapped}
	for _, r := range res.Recipes {
		out.Items = append(out.Items, toAPIRecipeSummary(r))
	}
	return ImportRecipes201JSONResponse(out), nil
}

func (s *apiServer) ExportRecipes(ctx context.Context, req ExportRecipesRequestObject) (ExportRecipesResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	contents, err := s.deps.Service.ExportRecipes(ctx, a, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	out := RecipeExport{Format: GomnomRecipes, Version: N1}
	type item = struct {
		Content RecipeContent `json:"content"`
		InVotes *bool         `json:"inVotes,omitempty"`
	}
	out.Recipes = make([]item, 0, len(contents))
	for _, c := range contents {
		rc, err := convertJSON[RecipeContent](c.Content)
		if err != nil {
			return nil, err
		}
		it := item{Content: rc}
		if !c.InVotes {
			it.InVotes = &c.InVotes // only recipes kept out are marked
		}
		out.Recipes = append(out.Recipes, it)
	}
	return ExportRecipes200JSONResponse(out), nil
}

func (s *apiServer) ImportRecipeFromUrl(ctx context.Context, req ImportRecipeFromUrlRequestObject) (ImportRecipeFromUrlResponseObject, error) { //nolint:revive // name generated from the spec
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, err := s.deps.Service.ImportRecipeFromURL(ctx, a, req.HouseholdId, req.Body.Url)
	if err != nil {
		return nil, err
	}
	r, err := toAPIRecipe(res.View, 0)
	if err != nil {
		return nil, err
	}
	warnings := res.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	etag, loc := ETag(int64(res.View.Recipe.CurrentVersion)), APIBasePath+"/households/"+req.HouseholdId+"/recipes/"+res.View.Recipe.ID
	return ImportRecipeFromUrl201JSONResponse{Body: UrlImportResult{Recipe: r, Warnings: warnings, Remapped: res.Remapped},
		Headers: ImportRecipeFromUrl201ResponseHeaders{ETag: &etag, Location: &loc}}, nil
}

func (s *apiServer) ListVoteBlockers(ctx context.Context, req ListVoteBlockersRequestObject) (ListVoteBlockersResponseObject, error) {
	a, err := actorFrom(ctx)
	if err != nil {
		return nil, err
	}
	total, blocked, err := s.deps.Service.VoteBlockers(ctx, a, req.HouseholdId)
	if err != nil {
		return nil, err
	}
	type item = struct {
		Kind          VoteBlockerListItemsKind      `json:"kind"`
		Reasons       []VoteBlockerListItemsReasons `json:"reasons"`
		RecipeId      string                        `json:"recipeId"`
		Title         string                        `json:"title"`
		UnmappedCount int                           `json:"unmappedCount"`
	}
	out := VoteBlockerList{RecipeCount: total, Items: make([]item, 0, len(blocked))}
	for _, b := range blocked {
		it := item{RecipeId: b.RecipeID, Title: b.Title, Kind: VoteBlockerListItemsKind(b.Kind), UnmappedCount: b.Unmapped,
			Reasons: make([]VoteBlockerListItemsReasons, 0, len(b.Reasons))}
		for _, r := range b.Reasons {
			it.Reasons = append(it.Reasons, VoteBlockerListItemsReasons(r))
		}
		out.Items = append(out.Items, it)
	}
	return ListVoteBlockers200JSONResponse(out), nil
}
