// SPDX-License-Identifier: MPL-2.0

package macros

import (
	"encoding/json"
	"testing"

	"github.com/RealNerDoe/GoMnom/seed"
)

// Every grouped ingredient exists in the built-in catalog, so a renamed
// ID cannot silently drop out of the food groups.
func TestGroupsAreBuiltins(t *testing.T) {
	var c struct {
		Ingredients []struct {
			ID string `json:"id"`
		} `json:"ingredients"`
	}
	if err := json.Unmarshal(seed.Catalog, &c); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, i := range c.Ingredients {
		ids[i.ID] = true
	}
	for id := range builtinGroups {
		if !ids[id] {
			t.Errorf("%s is not in the built-in catalog", id)
		}
	}
}
