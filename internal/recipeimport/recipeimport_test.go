// SPDX-License-Identifier: MPL-2.0

package recipeimport

import (
	"errors"
	"strings"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/quantity"
)

const page = `<!doctype html><html><head>
<script type="application/ld+json">{"@context":"https://schema.org","@type":"WebSite","name":"Kochblog"}</script>
<script type="application/ld+json">
{"@context":"https://schema.org","@graph":[
 {"@type":"Organization","name":"Kochblog"},
 {"@type":["Recipe","NewsArticle"],"name":"Gemüse &amp; Linsen <b>Eintopf</b>","description":"Wärmt.",
  "recipeYield":["4","4 Portionen"],"prepTime":"PT15M","cookTime":"PT30M","inLanguage":"de-DE",
  "keywords":"eintopf, winter","recipeCategory":"Hauptgericht",
  "recipeIngredient":["200 g rote Linsen","1 ½ EL Olivenöl (extra vergine)","2 Zwiebeln, gewürfelt","1 Dose Tomaten","Salz","1 Prise Zucker","2-3 Knoblauchzehen","250ml Gemüsebrühe"],
  "recipeInstructions":[{"@type":"HowToSection","name":"Vorbereitung","itemListElement":[{"@type":"HowToStep","text":"Gemüse schneiden."}]},
   {"@type":"HowToStep","text":"Alles <i>köcheln</i> lassen."}]}
]}
</script></head><body></body></html>`

func TestParse(t *testing.T) {
	d, err := Parse([]byte(page), "https://example.org/eintopf", "Kochblog")
	if err != nil {
		t.Fatal(err)
	}
	c := d.Content
	if c.Title != "Gemüse & Linsen Eintopf" || c.Servings != 4 || c.ActiveMinutes != 15 || c.TotalMinutes != 45 || c.Language != "de" {
		t.Fatalf("meta: %+v", c)
	}
	if strings.Join(c.Tags, "|") != "eintopf|winter|Hauptgericht" {
		t.Fatalf("tags: %v", c.Tags)
	}
	if len(c.Steps) != 2 || c.Steps[0].Text != "Gemüse schneiden." || c.Steps[1].Text != "Alles köcheln lassen." {
		t.Fatalf("steps: %+v", c.Steps)
	}
	if c.Source.URL != "https://example.org/eintopf" || c.Source.Name != "Kochblog" {
		t.Fatalf("source: %+v", c.Source)
	}
	want := []struct {
		name, amount string
		unit         quantity.Unit
		note         string
	}{
		{"rote Linsen", "200", quantity.Gram, ""}, {"Olivenöl", "3/2", quantity.Tablespoon, "extra vergine"},
		{"Zwiebeln", "2", quantity.Piece, "gewürfelt"}, {"Tomaten", "1", quantity.Can, ""}, {"Salz", "", quantity.ToTaste, ""},
		{"Zucker", "1", quantity.Pinch, ""}, {"Knoblauchzehen", "3", quantity.Piece, ""}, {"Gemüsebrühe", "250", quantity.Milliliter, ""},
	}
	if len(c.Ingredients) != len(want) {
		t.Fatalf("ingredients: %+v", c.Ingredients)
	}
	for i, w := range want {
		l := c.Ingredients[i]
		if l.Name != w.name || l.Amount != w.amount || l.Unit != w.unit || l.Note != w.note {
			t.Errorf("line %d: %+v, want %+v", i, l, w)
		}
	}
	if len(d.Warnings) != 0 {
		t.Errorf("warnings: %v", d.Warnings)
	}
}

func TestParseFallbacks(t *testing.T) {
	if _, err := Parse([]byte(`<html><script type="application/ld+json">{"@type":"Article"}</script><script type="application/ld+json">{broken</script></html>`), "", ""); !errors.Is(err, ErrNoRecipe) {
		t.Fatalf("no recipe: %v", err)
	}
	d, err := Parse([]byte(`<script type='application/ld+json'>[{"@type":"Recipe","recipeInstructions":"Erst dies.<br>Dann das.\nFertig."}]</script>`), "https://x.example/", "")
	if err != nil {
		t.Fatal(err)
	}
	if d.Content.Title == "" || d.Content.Servings != DefaultServings || len(d.Content.Steps) != 3 || len(d.Warnings) < 3 {
		t.Fatalf("fallbacks: %+v %v", d.Content, d.Warnings)
	}
}

func TestMinutes(t *testing.T) {
	for in, want := range map[string]int{"PT1H30M": 90, "PT90M": 90, "P0DT0H20M": 20, "PT0.5H": 30, "PT45S": 1, "P1D": 1440, "1 Stunde": 0, "": 0, "P3D": 0} {
		if got := minutes(in); got != want {
			t.Errorf("minutes(%q) = %d, want %d", in, got, want)
		}
	}
}

func FuzzParseLine(f *testing.F) {
	for _, s := range []string{"200 g Mehl", "1 ½ EL Öl", "2-3 Zehen", "Salz", "1 Prise", "(", "1/0 g x", "999999999 kg"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		l, ok := ParseLine(s)
		if !ok {
			return
		}
		if l.Name == "" || !l.Unit.Valid() {
			t.Fatalf("bad line from %q: %+v", s, l)
		}
	})
}
