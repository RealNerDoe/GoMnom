// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// Migration 0019 merges each person's allergies of all households into the
// account; later reads come from the account only.
func TestDietMovesToTheAccount(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	// All migrations before 0019.
	before := fstest.MapFS{}
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() < "0019" {
			b, _ := migrationFS.ReadFile("migrations/" + e.Name())
			before["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
		}
	}
	if _, err := db.migrate(ctx, before, "migrations", MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	u := User{ID: NewID(), Email: "a@example.org", DisplayName: "A", Locale: "de", CreatedAt: now, UpdatedAt: now}
	if err := InsertUser(ctx, db.W, u); err != nil {
		t.Fatal(err)
	}
	for i, allergens := range []string{`["nuts","milk"]`, `["milk","eggs"]`} {
		hh := NewID()
		if _, err := db.W.ExecContext(ctx, `INSERT INTO households (id, name, timezone, profile, version, created_at, updated_at) VALUES (?, ?, 'Europe/Berlin', '{}', 1, 0, 0)`,
			hh, strings.Repeat("H", i+1)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.W.ExecContext(ctx, `INSERT INTO memberships (household_id, user_id, role, allergens, created_at) VALUES (?, ?, 'owner', ?, 0)`,
			hh, u.ID, allergens); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Migrate(ctx, MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	allergens, excluded, err := GetUserDiet(ctx, db.R, u.ID)
	if err != nil || !slices.Equal(allergens, []string{"eggs", "milk", "nuts"}) || len(excluded) != 0 {
		t.Fatalf("merged: %v %v %v", allergens, excluded, err)
	}
	// Every membership reads the account's rules.
	if err := SetUserDiet(ctx, db.W, u.ID, []string{"celery"}, []string{"cherry"}); err != nil {
		t.Fatal(err)
	}
	hs, err := ListUserHouseholds(ctx, db.R, u.ID)
	if err != nil || len(hs) != 2 {
		t.Fatalf("households: %v %v", hs, err)
	}
	for _, h := range hs {
		m, err := GetMembership(ctx, db.R, h.ID, u.ID)
		if err != nil || !slices.Equal(m.Allergens, []string{"celery"}) || !slices.Equal(m.ExcludedIngredients, []string{"cherry"}) {
			t.Fatalf("membership in %s: %+v %v", h.Name, m, err)
		}
	}
}
