// SPDX-License-Identifier: MPL-2.0

package recipe

import (
	"encoding/json"
	"testing"

	"github.com/RealNerDoe/GoMnom/seed"
)

// The starter recipes must be complete: valid, every line mapped to the
// catalog in a convertible unit, and vegetarian.
func TestStarterRecipes(t *testing.T) {
	var file struct {
		License string `json:"license"`
		Recipes []struct {
			Key     string  `json:"key"`
			Content Content `json:"content"`
		} `json:"recipes"`
	}
	if err := json.Unmarshal(seed.Recipes, &file); err != nil {
		t.Fatal(err)
	}
	if file.License != "CC0-1.0" || len(file.Recipes) < 25 {
		t.Fatalf("license %q, %d recipes", file.License, len(file.Recipes))
	}
	l := lookup(t)
	titles := map[string]bool{}
	for _, r := range file.Recipes {
		c := r.Content
		if err := Validate(&c, l); err != nil {
			t.Errorf("%s: %v", r.Key, err)
			continue
		}
		if titles[c.Title] {
			t.Errorf("%s: duplicate title %q", r.Key, c.Title)
		}
		titles[c.Title] = true
		d := Derive(c, l)
		for _, i := range d.Issues {
			t.Errorf("%s: %s %s (%s)", r.Key, i.Code, i.Field, c.Ingredients[atoiField(i.Field)].Name)
		}
		if d.Diets["vegetarian"] != Yes {
			t.Errorf("%s: not vegetarian", r.Key)
		}
		if c.Source == nil || c.Source.License != "CC0-1.0" {
			t.Errorf("%s: source license missing", r.Key)
		}
	}
}

func atoiField(field string) int {
	n := 0
	for _, c := range field {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}
