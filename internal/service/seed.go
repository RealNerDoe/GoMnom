// SPDX-License-Identifier: MPL-2.0

package service

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/recipe"
	"github.com/RealNerDoe/GoMnom/internal/storage"
	"github.com/RealNerDoe/GoMnom/seed"
)

// MaxImportRecipes limits one import request.
const MaxImportRecipes = 200

// ExportFormat identifies GoMnom recipe exports.
const ExportFormat = "gomnom.recipes"

// StarterRecipe is one of the built-in starter recipes.
type StarterRecipe struct {
	Key     string         `json:"key"`
	Content recipe.Content `json:"content"`
}

// StarterRecipes parses the embedded starter recipes.
func StarterRecipes() ([]StarterRecipe, error) {
	dec := json.NewDecoder(bytes.NewReader(seed.Recipes))
	dec.DisallowUnknownFields()
	var file struct {
		License string          `json:"license"`
		Note    string          `json:"note"`
		Version int             `json:"version"`
		Recipes []StarterRecipe `json:"recipes"`
	}
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("starter recipes: %w", err)
	}
	if file.License != "CC0-1.0" {
		return nil, fmt.Errorf("starter recipes: unexpected license %q", file.License)
	}
	return file.Recipes, nil
}

// SeedResult counts what a seed run did.
type SeedResult struct {
	Created int
	Skipped int // already present (same title, origin seed)
}

// SeedRecipes adds the starter recipes to a household. Owners and admins
// may do so; recipes already seeded are skipped, so it can run again.
func (s *Service) SeedRecipes(ctx context.Context, userID, householdID string) (SeedResult, error) {
	return s.seed(ctx, UserActor(userID), householdID)
}

// SeedRecipesAsOperator is SeedRecipes for the command line, where the
// operator has direct database access anyway.
func (s *Service) SeedRecipesAsOperator(ctx context.Context, householdID string) (SeedResult, error) {
	return s.seed(ctx, Actor{operator: true}, householdID)
}

func (s *Service) seed(ctx context.Context, a Actor, householdID string) (SeedResult, error) {
	var res SeedResult
	starters, err := StarterRecipes()
	if err != nil {
		return res, err
	}
	now := s.now()
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.access(ctx, tx, a, householdID, household.PermUpdateProfile, ""); err != nil {
			return err
		}
		existing := map[string]bool{}
		rows, err := tx.QueryContext(ctx, `SELECT title FROM recipes WHERE household_id = ? AND origin = 'seed' AND deleted_at IS NULL`, householdID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var t string
			if err := rows.Scan(&t); err != nil {
				rows.Close()
				return err
			}
			existing[t] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, st := range starters {
			if existing[st.Content.Title] {
				res.Skipped++
				continue
			}
			var view RecipeView
			if err := s.createRecipeTx(ctx, tx, a, householdID, st.Content, OriginSeed, "", now, &view); err != nil {
				return fmt.Errorf("starter recipe %s: %w", st.Key, err)
			}
			res.Created++
		}
		return nil
	})
	return res, err
}

// ImportResult describes an import.
type ImportResult struct {
	Recipes  []storage.Recipe
	Remapped int // lines whose ingredient was matched by name
}

// PortableRecipe is a recipe as exported and imported: its content and
// whether the household lets it into the weekly votes.
type PortableRecipe struct {
	Content recipe.Content
	InVotes bool
}

// ImportRecipes adds recipes from an export or another source in one
// transaction: either all are stored or none. Ingredient IDs unknown here
// (e.g. another household's own ingredients) are dropped, and unmapped
// lines are matched by name where the match is unambiguous.
// formatOK reports whether the caller recognized the export format; it is
// checked after the tenant check.
func (s *Service) ImportRecipes(ctx context.Context, a Actor, householdID string, recipes []PortableRecipe, formatOK bool) (ImportResult, error) {
	var res ImportResult
	now := s.now()
	err := s.db.WithTx(ctx, func(tx *sql.Tx) error {
		if err := s.access(ctx, tx, a, householdID, household.PermRead, ScopeRecipesWrite); err != nil {
			return err
		}
		if !formatOK {
			return invalid("/format", `must be "gomnom.recipes" with version 1`)
		}
		if len(recipes) == 0 || len(recipes) > MaxImportRecipes {
			return invalid("/recipes", fmt.Sprintf("send 1 to %d recipes", MaxImportRecipes))
		}
		ings, err := storage.ListIngredients(ctx, tx, householdID)
		if err != nil {
			return err
		}
		known := map[string]bool{}
		for _, i := range ings {
			known[i.ID] = true
		}
		matcher := catalog.NewMatcher(ings)
		for n := range recipes {
			c := &recipes[n].Content
			for k := range c.Ingredients {
				l := &c.Ingredients[k]
				if l.IngredientID != "" && !known[l.IngredientID] {
					l.IngredientID = ""
				}
				if l.IngredientID == "" {
					if m := matcher.Match(l.Name, l.Unit); m.Confident {
						l.IngredientID = m.Candidates[0].Ingredient.ID
						res.Remapped++
					}
				}
			}
			var view RecipeView
			if err := s.createRecipeTx(ctx, tx, a, householdID, *c, OriginImport, "", now, &view); err != nil {
				return prefixFields(err, fmt.Sprintf("/recipes/%d/content", n))
			}
			if !recipes[n].InVotes {
				if err := storage.SetInVotes(ctx, tx, view.Recipe.ID, false); err != nil {
					return err
				}
				view.Recipe.InVotes = false
			}
			res.Recipes = append(res.Recipes, view.Recipe)
		}
		return nil
	})
	return res, err
}

func prefixFields(err error, prefix string) error {
	var v *ValidationError
	if !errors.As(err, &v) {
		return err
	}
	out := &ValidationError{}
	for _, f := range v.Fields {
		out.Fields = append(out.Fields, FieldError{Field: prefix + f.Field, Message: f.Message})
	}
	return out
}

// ExportRecipes returns the current version of every recipe in the
// archive, in title order.
func (s *Service) ExportRecipes(ctx context.Context, a Actor, householdID string) ([]PortableRecipe, error) {
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesRead); err != nil {
		return nil, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT v.content, r.in_votes FROM recipes r
		JOIN recipe_versions v ON v.recipe_id = r.id AND v.number = r.current_version
		WHERE r.household_id = ? AND r.deleted_at IS NULL ORDER BY r.sort_key, r.id`, householdID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PortableRecipe{}
	for rows.Next() {
		var raw string
		var inVotes int
		if err := rows.Scan(&raw, &inVotes); err != nil {
			return nil, err
		}
		var c recipe.Content
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, err
		}
		out = append(out, PortableRecipe{Content: c, InVotes: inVotes == 1})
	}
	return out, rows.Err()
}
