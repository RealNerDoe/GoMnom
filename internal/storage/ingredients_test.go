// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"errors"
	"math/big"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
)

func migratedDB(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Migrate(ctx, MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func syncCatalog(t *testing.T, db *DB, ings []catalog.Ingredient, digest string) bool {
	t.Helper()
	var changed bool
	err := db.WithTx(context.Background(), func(tx *sql.Tx) error {
		var err error
		changed, err = SyncBuiltinIngredients(context.Background(), tx, ings, digest, time.Now())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func TestSyncBuiltinIngredients(t *testing.T) {
	ctx := context.Background()
	db := migratedDB(t)
	ings, digest, err := catalog.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if !syncCatalog(t, db, ings, digest) {
		t.Fatal("first sync wrote nothing")
	}
	if syncCatalog(t, db, ings, digest) {
		t.Fatal("unchanged digest must skip the sync")
	}
	got, err := ListIngredients(ctx, db.R, "none")
	if err != nil || len(got) != len(ings) {
		t.Fatalf("listed %d of %d: %v", len(got), len(ings), err)
	}
	onion, err := GetIngredient(ctx, db.R, "none", "onion")
	if err != nil || onion.GramsPerPiece.Cmp(big.NewRat(110, 1)) != 0 || onion.Version != 1 || !onion.Builtin() {
		t.Fatalf("onion round trip: %+v %v", onion, err)
	}
	tomatoes, _ := GetIngredient(ctx, db.R, "none", "canned_tomatoes")
	if len(tomatoes.Packages) != 1 || tomatoes.Packages[0].Unit != quantity.Can || tomatoes.Packages[0].Amount.Cmp(big.NewRat(400, 1)) != 0 {
		t.Fatalf("packages round trip: %+v", tomatoes.Packages)
	}

	// A new catalog version: one entry changes, one disappears.
	changed := slices.Clone(ings[1:])
	changed[0].GramsPerPiece = big.NewRat(120, 1)
	syncCatalog(t, db, changed, "digest-2")
	first, _ := GetIngredient(ctx, db.R, "none", ings[0].ID)
	if !first.Retired || first.Version != 2 {
		t.Fatalf("removed built-in must be retired: %+v", first)
	}
	second, _ := GetIngredient(ctx, db.R, "none", changed[0].ID)
	if second.Version != 2 || second.GramsPerPiece.Cmp(big.NewRat(120, 1)) != 0 {
		t.Fatalf("changed built-in: %+v", second)
	}
	third, _ := GetIngredient(ctx, db.R, "none", changed[1].ID)
	if third.Version != 1 {
		t.Fatalf("unchanged built-in got a new version: %d", third.Version)
	}
	// Coming back un-retires it.
	syncCatalog(t, db, ings, digest)
	if first, _ = GetIngredient(ctx, db.R, "none", ings[0].ID); first.Retired {
		t.Fatal("re-added built-in still retired")
	}
}

func TestCustomIngredients(t *testing.T) {
	ctx := context.Background()
	db := migratedDB(t)
	now := time.Now()
	for _, h := range []string{"h1", "h2"} {
		if err := InsertHousehold(ctx, db.W, Household{ID: h, Name: h, Timezone: "UTC", Profile: []byte(`{}`), CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	ing := catalog.Ingredient{ID: NewID(), HouseholdID: "h1", Name: catalog.Names{De: "Seitan"}, Dimension: quantity.Mass, Category: "chilled",
		Allergens: []string{"gluten"}, Purchased: true, CreatedAt: now, UpdatedAt: now}
	if err := InsertIngredient(ctx, db.W, ing, "u1"); err != nil {
		t.Fatal(err)
	}
	if _, err := GetIngredient(ctx, db.R, "h2", ing.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other household sees the ingredient: %v", err)
	}
	ing.Name.En = "Seitan"
	if err := UpdateIngredient(ctx, db.W, ing, 1, now); err != nil {
		t.Fatal(err)
	}
	if err := UpdateIngredient(ctx, db.W, ing, 1, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale version: %v", err)
	}
	ing.HouseholdID = "h2"
	if err := UpdateIngredient(ctx, db.W, ing, 2, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("foreign update: %v", err)
	}
	if err := DeleteIngredient(ctx, db.W, "h2", ing.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign delete: %v", err)
	}
	if n, _ := CountCustomIngredients(ctx, db.R, "h1"); n != 1 {
		t.Fatalf("count %d", n)
	}
	if err := DeleteIngredient(ctx, db.W, "h1", ing.ID); err != nil {
		t.Fatal(err)
	}
}
