// SPDX-License-Identifier: MPL-2.0

package macros

// Food groups count how often the week brings vegetables, legumes, fish
// and meat, as a sturdier stand-in for micronutrients than vitamin
// numbers (which vary a lot with variety, storage and cooking). The weekly
// goals follow the shape of the DGE recommendations.
const (
	GroupVegetables = "vegetables"
	GroupLegumes    = "legumes"
	GroupFish       = "fish"
	GroupMeat       = "meat" // meat and sausage, poultry included
)

// Groups in display order.
var Groups = []string{GroupVegetables, GroupLegumes, GroupFish, GroupMeat}

// MinGrams per serving for a dish to count for a group: a garnish of
// parsley is no vegetable portion.
var MinGrams = map[string]float64{GroupVegetables: 80, GroupLegumes: 40, GroupFish: 50, GroupMeat: 30}

// builtinGroups maps built-in ingredients to their group. Potatoes are
// not vegetables here (as in the DGE recommendations); herbs and spices
// are left out. Households' own ingredients have no group yet.
var builtinGroups = map[string]string{}

func init() {
	for group, ids := range map[string][]string{
		GroupVegetables: {"onion", "red_onion", "shallot", "spring_onion", "carrot", "bell_pepper", "zucchini", "eggplant", "tomato",
			"cherry_tomato", "cucumber", "broccoli", "cauliflower", "spinach", "leek", "celery", "celeriac", "mushroom", "pumpkin",
			"cabbage", "red_cabbage", "kale", "lettuce", "peas_frozen", "spinach_frozen", "vegetable_mix_frozen", "corn_frozen",
			"canned_tomatoes", "passata", "corn_canned"},
		GroupLegumes: {"chickpeas", "kidney_beans", "white_beans", "black_beans", "red_lentils", "brown_lentils", "edamame",
			"tofu", "smoked_tofu", "tempeh"},
		GroupFish: {"salmon", "tuna_canned", "shrimp"},
		GroupMeat: {"chicken_breast", "ground_beef", "bacon"},
	} {
		for _, id := range ids {
			builtinGroups[id] = group
		}
	}
}

// GroupOf returns the food group of a built-in ingredient, or "".
func GroupOf(ingredientID string) string { return builtinGroups[ingredientID] }

// DishGroups returns the groups a serving counts for, from grams per
// serving by group.
func DishGroups(grams map[string]float64) map[string]bool {
	out := map[string]bool{}
	for g, min := range MinGrams {
		if grams[g] >= min {
			out[g] = true
		}
	}
	return out
}

// GroupGoal bounds the days per week with a group; 0 means no bound.
type GroupGoal struct {
	MinDays int `json:"minDays"`
	MaxDays int `json:"maxDays"`
}

// DefaultGroupGoals: vegetables at every dinner, legumes and fish at least
// once a week, meat and sausage at most twice.
func DefaultGroupGoals() map[string]GroupGoal {
	return map[string]GroupGoal{
		GroupVegetables: {MinDays: 7},
		GroupLegumes:    {MinDays: 1},
		GroupFish:       {MinDays: 1},
		GroupMeat:       {MaxDays: 2},
	}
}

// GroupResult is a group's count of the week against its goal.
type GroupResult struct {
	Group   string
	Days    int // days on which a meal counts for the group
	MinDays int // effective minimum (capped at the days with a known meal)
	MaxDays int
	Within  bool
}
