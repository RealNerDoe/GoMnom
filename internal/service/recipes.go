// SPDX-License-Identifier: MPL-2.0

package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Recipe errors and limits.
var ErrIngredientInUse = errors.New("ingredient is used by recipes")

const (
	MaxRecipesPerHousehold = 5000
	maxVersionNote         = 200
	DefaultRecipePage      = 50
	MaxRecipePage          = 200
)

// Recipe origins.
const (
	OriginManual = "manual"
	OriginSeed   = "seed"
	OriginImport = "import"
	OriginURL    = "url"
	OriginAgent  = "agent"
	OriginShared = "shared" // copy from another household (ADR 0015)
)

// RecipeView is a recipe version with metadata and derived facts.
type RecipeView struct {
	Recipe  storage.Recipe
	Version storage.RecipeVersion
	Content recipe.Content
	Derived recipe.Derived
}

// lookup loads the ingredients visible to a household (including retired
// built-ins, which old versions may use).
func lookupFor(ctx context.Context, q storage.Querier, householdID string) (recipe.Lookup, error) {
	ings, err := storage.ListIngredients(ctx, q, householdID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]catalog.Ingredient, len(ings))
	for _, i := range ings {
		m[i.ID] = i
	}
	return func(id string) (catalog.Ingredient, bool) { i, ok := m[id]; return i, ok }, nil
}

func countUnmapped(c recipe.Content) int {
	n := 0
	for _, l := range c.Ingredients {
		if l.IngredientID == "" {
			n++
		}
	}
	return n
}

func validateRecipe(c *recipe.Content, lookup recipe.Lookup) error {
	if err := recipe.Validate(c, lookup); err != nil {
		return toValidation(err)
	}
	return nil
}

func versionNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxVersionNote || strings.ContainsAny(note, "\n\r") {
		return "", invalid("/note", "must be a single line of at most 200 characters")
	}
	return note, nil
}

func (a Actor) versionAuthor(v *storage.RecipeVersion) {
	switch {
	case a.Token != nil && a.Token.OnBehalfOf != "":
		v.CreatedBy = a.Token.OnBehalfOf
	case a.Token != nil:
		v.CreatedByService = a.Token.Account.ID
	default:
		v.CreatedBy = a.UserID
	}
}

func applyContent(r *storage.Recipe, c recipe.Content) {
	r.Title, r.TotalMinutes, r.ActiveMinutes, r.Servings, r.BatchSuitable, r.Unmapped =
		c.Title, c.TotalMinutes, c.ActiveMinutes, c.Servings, c.BatchSuitable, countUnmapped(c)
}

func indexFor(c recipe.Content, lookup recipe.Lookup) storage.RecipeIndex {
	return storage.RecipeIndex{Tags: c.Tags, Devices: c.Devices, IngredientIDs: recipe.IngredientIDs(c), SearchBody: recipe.SearchText(c, lookup)}
}

// CreateRecipe stores a new recipe with its first version.
func (s *Service) CreateRecipe(ctx context.Context, a Actor, householdID string, c recipe.Content, origin, note string) (RecipeView, error) {
	var view RecipeView
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.access(ctx, tx, a, householdID, household.PermRead, ScopeRecipesWrite); err != nil {
			return err
		}
		return s.createRecipeTx(ctx, tx, a, householdID, c, origin, note, now, &view)
	})
	return view, err
}

func (s *Service) createRecipeTx(ctx context.Context, tx *sql.Tx, a Actor, householdID string, c recipe.Content, origin, note string, now time.Time, view *RecipeView) error {
	return s.createRecipeWith(ctx, tx, a, householdID, c, origin, note, now, view, nil)
}

// copyOrigin describes a shared copy (ADR 0015).
type copyOrigin struct {
	recipeID string
	version  int
	sharedBy string
}

func (s *Service) createRecipeWith(ctx context.Context, tx *sql.Tx, a Actor, householdID string, c recipe.Content, origin, note string,
	now time.Time, view *RecipeView, copied *copyOrigin) error {
	lookup, err := lookupFor(ctx, tx, householdID)
	if err != nil {
		return err
	}
	if err := validateRecipe(&c, lookup); err != nil {
		return err
	}
	if note, err = versionNote(note); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM recipes WHERE household_id = ? AND deleted_at IS NULL`, householdID).Scan(&count); err != nil {
		return err
	}
	if limit := s.recipeQuota(); count >= limit {
		return &QuotaError{Quota: "recipes", Limit: limit}
	}
	content, err := json.Marshal(c)
	if err != nil {
		return err
	}
	r := storage.Recipe{ID: storage.NewID(), HouseholdID: householdID, CurrentVersion: 1, Origin: origin, CreatedBy: a.UserID, CreatedAt: now, UpdatedAt: now}
	if c.Source != nil && (origin == OriginURL || origin == OriginShared) {
		r.SourceURL = c.Source.URL
	}
	if copied != nil {
		r.CopiedFromRecipe, r.CopiedFromVersion, r.SharedBy = copied.recipeID, copied.version, copied.sharedBy
	}
	applyContent(&r, c)
	v := storage.RecipeVersion{RecipeID: r.ID, Number: 1, Content: content, Note: note, CreatedAt: now}
	a.versionAuthor(&v)
	if err := storage.InsertRecipe(ctx, tx, r); err != nil {
		return err
	}
	if err := storage.InsertRecipeVersion(ctx, tx, v); err != nil {
		return err
	}
	if err := storage.IndexRecipe(ctx, tx, r.ID, c.Title, indexFor(c, lookup)); err != nil {
		return err
	}
	if err := s.queueMappingJob(ctx, tx, householdID, r.ID, 1, c, now); err != nil {
		return err
	}
	if err := storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "recipe.created",
		TargetType: "recipe", TargetID: r.ID, Details: map[string]any{"title": c.Title, "origin": origin}, CreatedAt: now})); err != nil {
		return err
	}
	return s.loadView(ctx, tx, a, householdID, r.ID, 0, lookup, view)
}

// UpdateRecipe stores the content as a new version. Unchanged content
// creates no version and returns the current one.
func (s *Service) UpdateRecipe(ctx context.Context, a Actor, householdID, id string, pre Precondition, c recipe.Content, note string) (RecipeView, error) {
	var view RecipeView
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.access(ctx, tx, a, householdID, household.PermRead, ScopeRecipesWrite); err != nil {
			return err
		}
		cur, err := storage.GetRecipe(ctx, tx, householdID, id, a.UserID)
		if err != nil {
			return err
		}
		if err := pre.check(int64(cur.CurrentVersion)); err != nil {
			return err
		}
		lookup, err := lookupFor(ctx, tx, householdID)
		if err != nil {
			return err
		}
		if err := validateRecipe(&c, lookup); err != nil {
			return err
		}
		if note, err = versionNote(note); err != nil {
			return err
		}
		content, err := json.Marshal(c)
		if err != nil {
			return err
		}
		prev, err := storage.GetRecipeVersion(ctx, tx, id, cur.CurrentVersion)
		if err != nil {
			return err
		}
		if bytes.Equal(prev.Content, content) {
			return s.loadView(ctx, tx, a, householdID, id, 0, lookup, &view)
		}
		next := cur
		next.CurrentVersion, next.UpdatedAt = cur.CurrentVersion+1, now
		applyContent(&next, c)
		v := storage.RecipeVersion{RecipeID: id, Number: next.CurrentVersion, Content: content, Note: note, CreatedAt: now}
		a.versionAuthor(&v)
		if err := storage.InsertRecipeVersion(ctx, tx, v); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrVersionMismatch
			}
			return err
		}
		if err := storage.AdvanceRecipe(ctx, tx, next, cur.CurrentVersion); err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return ErrVersionMismatch
			}
			return err
		}
		if err := storage.IndexRecipe(ctx, tx, id, c.Title, indexFor(c, lookup)); err != nil {
			return err
		}
		if err := s.queueMappingJob(ctx, tx, householdID, id, next.CurrentVersion, c, now); err != nil {
			return err
		}
		if err := storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "recipe.updated",
			TargetType: "recipe", TargetID: id, Details: map[string]any{"version": next.CurrentVersion}, CreatedAt: now})); err != nil {
			return err
		}
		return s.loadView(ctx, tx, a, householdID, id, 0, lookup, &view)
	})
	return view, err
}

// loadView reads a version (0 = current) and derives facts.
func (s *Service) loadView(ctx context.Context, q storage.Querier, a Actor, householdID, id string, number int, lookup recipe.Lookup, out *RecipeView) error {
	r, err := storage.GetRecipe(ctx, q, householdID, id, a.UserID)
	if err != nil {
		return err
	}
	if number == 0 {
		number = r.CurrentVersion
	}
	v, err := storage.GetRecipeVersion(ctx, q, id, number)
	if err != nil {
		return err
	}
	var c recipe.Content
	if err := json.Unmarshal(v.Content, &c); err != nil {
		return err
	}
	if lookup == nil {
		if lookup, err = lookupFor(ctx, q, householdID); err != nil {
			return err
		}
	}
	*out = RecipeView{Recipe: r, Version: v, Content: c, Derived: recipe.Derive(c, lookup)}
	return nil
}

// Recipe returns a recipe version (0 = current), optionally scaled to
// servings (0 = as written).
func (s *Service) Recipe(ctx context.Context, a Actor, householdID, id string, number, servings int) (RecipeView, error) {
	var view RecipeView
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return view, err
	}
	if err := s.loadView(ctx, s.db.R, a, householdID, id, number, nil, &view); err != nil {
		return view, err
	}
	if servings != 0 {
		scaled, err := view.Content.Scale(servings)
		if err != nil {
			return view, invalid("servings", err.Error())
		}
		view.Content = scaled
	}
	return view, nil
}

// RecipeVersions lists the versions of a recipe, newest first.
func (s *Service) RecipeVersions(ctx context.Context, a Actor, householdID, id string) ([]storage.RecipeVersion, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	if _, err := storage.GetRecipe(ctx, s.db.R, householdID, id, ""); err != nil {
		return nil, err
	}
	return storage.ListRecipeVersions(ctx, s.db.R, id)
}

// RecipeQuery filters the recipe archive.
type RecipeQuery struct {
	Text            string
	Tags            []string
	Device          string
	FavoritesOnly   bool
	BatchOnly       bool
	MaxTotalMinutes int
	HideExcluded    bool  // leave out recipes the household's rules exclude from votes
	InVotes         *bool // only recipes in (true) or kept out of (false) the votes
	Limit           int
	After           string
}

// Recipes lists one page of the archive. next is the cursor key of the
// following page, empty on the last one.
func (s *Service) Recipes(ctx context.Context, a Actor, householdID string, q RecipeQuery) (items []storage.Recipe, next string, err error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, "", err
	}
	if q.FavoritesOnly && a.UserID == "" {
		return nil, "", invalid("favorites", "favorites belong to members, not to service accounts")
	}
	if q.Device != "" && !slices.Contains(household.Devices, q.Device) {
		return nil, "", invalid("device", "unknown device")
	}
	if q.Limit <= 0 {
		q.Limit = DefaultRecipePage
	}
	q.Limit = min(q.Limit, MaxRecipePage)
	tags := make([]string, 0, len(q.Tags))
	for _, t := range q.Tags {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" && len(tags) < 5 {
			tags = append(tags, t)
		}
	}
	f := storage.RecipeFilter{HouseholdID: householdID, Viewer: a.UserID, Query: storage.FTSQuery(q.Text), Tags: tags, Device: q.Device,
		FavoritesOnly: q.FavoritesOnly, BatchOnly: q.BatchOnly, MaxTotalMinutes: q.MaxTotalMinutes, InVotes: q.InVotes, Limit: q.Limit + 1, After: q.After}
	if strings.TrimSpace(q.Text) != "" && f.Query == "" {
		return []storage.Recipe{}, "", nil // only punctuation: nothing can match
	}
	if q.HideExcluded {
		_, blocked, err := s.voteBlocked(ctx, s.db.R, householdID)
		if err != nil {
			return nil, "", err
		}
		for _, b := range blocked {
			if b.Kind == BlockedExcluded {
				f.ExcludeIDs = append(f.ExcludeIDs, b.RecipeID)
			}
		}
	}
	items, err = storage.ListRecipes(ctx, s.db.R, f)
	if err != nil {
		return nil, "", err
	}
	if len(items) > q.Limit {
		items = items[:q.Limit]
		next = storage.RecipeCursor(items[len(items)-1])
	}
	return items, next, nil
}

// RecipeTags returns the tags of the household's recipes with counts.
func (s *Service) RecipeTags(ctx context.Context, a Actor, householdID string) (map[string]int, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	return storage.RecipeTags(ctx, s.db.R, householdID)
}

// DeleteRecipe removes a recipe from the archive (owners and admins, ADR
// 0011; tokens with recipes:write). Its versions remain so past plans stay
// reproducible.
func (s *Service) DeleteRecipe(ctx context.Context, a Actor, householdID, id string) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.access(ctx, tx, a, householdID, household.PermDeleteRecipes, ScopeRecipesWrite); err != nil {
			return err
		}
		r, err := storage.GetRecipe(ctx, tx, householdID, id, "")
		if err != nil {
			return err
		}
		if err := storage.DeleteRecipe(ctx, tx, householdID, id, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, a.audit(storage.AuditEvent{HouseholdID: householdID, Action: "recipe.deleted",
			TargetType: "recipe", TargetID: id, Details: map[string]any{"title": r.Title}, CreatedAt: now}))
	})
}

// SetFavorite marks a recipe as a favorite of the member (or not).
func (s *Service) SetFavorite(ctx context.Context, userID, householdID, id string, on bool) error {
	if _, err := s.membership(ctx, s.db.R, householdID, userID, household.PermRead); err != nil {
		return err
	}
	if _, err := storage.GetRecipe(ctx, s.db.R, householdID, id, userID); err != nil {
		return err
	}
	return storage.SetFavorite(ctx, s.db.W, id, userID, on, s.now())
}

// SetRecurrence makes a recipe a recurring favorite ("every N weeks"),
// or removes the rule with everyWeeks 0.
func (s *Service) SetRecurrence(ctx context.Context, userID, householdID, id string, everyWeeks int) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermRead); err != nil {
			return err
		}
		if everyWeeks < 0 || everyWeeks > 52 {
			return invalid("/everyWeeks", "must be between 1 and 52")
		}
		r, err := storage.GetRecipe(ctx, tx, householdID, id, "")
		if err != nil {
			return err
		}
		if everyWeeks > 0 && !r.InVotes {
			return invalid("/everyWeeks", "the recipe is kept out of votes; let it in first")
		}
		if err := storage.SetRecurrence(ctx, tx, id, everyWeeks, userID, now); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "recipe.recurrence",
			TargetType: "recipe", TargetID: id, Details: map[string]any{"everyWeeks": everyWeeks}, CreatedAt: now})
	})
}

// SetInVotes keeps a recipe out of the weekly votes (on false), e.g. a
// recipe only to look up, or lets it in again. Proposals, AI suggestions
// and recurrence rules leave it out; an existing rule rests meanwhile.
// Owners and admins may still add it to a vote by hand.
func (s *Service) SetInVotes(ctx context.Context, userID, householdID, id string, on bool) error {
	now := s.now()
	return s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.membership(ctx, tx, householdID, userID, household.PermRead); err != nil {
			return err
		}
		r, err := storage.GetRecipe(ctx, tx, householdID, id, "")
		if err != nil {
			return err
		}
		if r.InVotes == on {
			return nil
		}
		if err := storage.SetInVotes(ctx, tx, id, on); err != nil {
			return err
		}
		return storage.InsertAudit(ctx, tx, storage.AuditEvent{HouseholdID: householdID, ActorUserID: userID, Action: "recipe.in_votes",
			TargetType: "recipe", TargetID: id, Details: map[string]any{"inVotes": on}, CreatedAt: now})
	})
}
