// SPDX-License-Identifier: MPL-2.0

package mcpagent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// catalogTool runs the tools for nutrition values and prices (ADR 0018).
func (s *Server) catalogTool(ctx context.Context, name string, a args) (string, error) {
	hh, err := s.household(ctx)
	if err != nil {
		return "", err
	}
	if name != "list_ingredients" && strings.TrimSpace(a.IngredientID) == "" {
		return "", errors.New("ingredientId is required: look it up with search_ingredients or list_ingredients")
	}
	ing := hh + "/ingredients/" + url.PathEscape(a.IngredientID)
	switch name {
	case "list_ingredients":
		q := url.Values{"limit": {strconv.Itoa(a.limit())}}
		if a.Missing != "" {
			q.Set("missing", a.Missing)
		}
		if a.Cursor != "" {
			q.Set("cursor", a.Cursor)
		}
		out, _, err := s.api(ctx, http.MethodGet, hh+"/ingredient-data?"+q.Encode(), nil)
		return out, err
	case "get_ingredient_data":
		out, _, err := s.api(ctx, http.MethodGet, ing+"/data", nil)
		return out, err
	case "set_ingredient_nutrition":
		return s.setNutrition(ctx, ing, a)
	case "add_price_observation":
		if a.PriceMinor == nil {
			return "", errors.New("priceMinor is required")
		}
		body := map[string]any{"priceMinor": *a.PriceMinor, "amount": a.Amount, "unit": a.Unit}
		for k, v := range map[string]string{"store": a.Store, "observedOn": a.ObservedOn, "source": a.Source} {
			if v != "" {
				body[k] = v
			}
		}
		out, _, err := s.api(ctx, http.MethodPost, ing+"/prices", body)
		return out, err
	case "set_reference_price":
		if a.PriceMinor == nil {
			return "", errors.New("priceMinor is required")
		}
		body := map[string]any{"priceMinor": *a.PriceMinor, "amount": a.Amount, "unit": a.Unit, "basis": a.Basis, "source": a.Source}
		for k, v := range map[string]string{"sourceRef": a.SourceRef, "region": a.Region, "asOf": a.AsOf} {
			if v != "" {
				body[k] = v
			}
		}
		out, _, err := s.api(ctx, http.MethodPut, ing+"/reference-price", body)
		return out, err
	}
	return "", errUnknownTool
}

// setNutrition changes only the given nutrients: it starts from the
// household's own values, if there are any, and sets the result.
func (s *Server) setNutrition(ctx context.Context, ing string, a args) (string, error) {
	if len(a.Per100g) == 0 {
		return "", errors.New("per100g needs at least one value")
	}
	values := map[string]any{}
	cur, _, err := s.api(ctx, http.MethodGet, ing+"/data", nil)
	if err != nil {
		return "", err
	}
	var data struct {
		Nutrition *struct {
			Household bool                `json:"household"`
			Per100g   map[string]*float64 `json:"per100g"`
		} `json:"nutrition"`
	}
	if json.Unmarshal([]byte(cur), &data) == nil && data.Nutrition != nil && data.Nutrition.Household {
		for k, v := range data.Nutrition.Per100g {
			if v != nil {
				values[k] = *v
			}
		}
	}
	for k, v := range a.Per100g {
		values[k] = v
	}
	body := map[string]any{"per100g": values, "basis": a.Basis, "source": a.Source}
	if a.SourceRef != "" {
		body["sourceRef"] = a.SourceRef
	}
	if a.AsOf != "" {
		body["asOf"] = a.AsOf
	}
	out, _, err := s.api(ctx, http.MethodPut, ing+"/nutrition", body)
	return out, err
}
