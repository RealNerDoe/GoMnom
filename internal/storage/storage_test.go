// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func openTest(t *testing.T) *DB {
	t.Helper()
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestOpenAppliesPragmas(t *testing.T) {
	db := openTest(t)
	ctx := context.Background()
	var mode string
	if err := db.W.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	var fk int
	if err := db.R.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("reader foreign_keys = %d, %v", fk, err)
	}
	if _, err := db.R.ExecContext(ctx, `CREATE TABLE x (a INTEGER)`); err == nil {
		t.Fatal("reader pool must be query-only")
	}
	info, err := os.Stat(db.Path())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("database mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestOpenRejectsMemory(t *testing.T) {
	if _, err := Open(context.Background(), ":memory:"); err == nil {
		t.Fatal("expected error")
	}
}

func TestEmbeddedMigrationsApply(t *testing.T) {
	db := openTest(t)
	ctx := context.Background()
	res, err := db.Migrate(ctx, MigrateOptions{BackupDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if res.From != 0 || res.To != LatestVersion() || res.BackupPath != "" {
		t.Fatalf("unexpected result %+v", res)
	}
	v, err := SchemaVersion(ctx, db.R)
	if err != nil || v != LatestVersion() {
		t.Fatalf("SchemaVersion = %d, %v", v, err)
	}
	// Idempotent second run.
	res, err = db.Migrate(ctx, MigrateOptions{})
	if err != nil || res.From != res.To {
		t.Fatalf("second migrate: %+v, %v", res, err)
	}
}

func testMigrations(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys["m/"+name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

func TestMigrateBacksUpBeforePendingAndDetectsTampering(t *testing.T) {
	db := openTest(t)
	ctx := context.Background()
	v1 := map[string]string{"0001_a.sql": "CREATE TABLE a (id INTEGER PRIMARY KEY) STRICT;"}
	if _, err := db.migrate(ctx, testMigrations(v1), "m", MigrateOptions{}); err != nil {
		t.Fatal(err)
	}

	v2 := map[string]string{
		"0001_a.sql": v1["0001_a.sql"],
		"0002_b.sql": "CREATE TABLE b (id INTEGER PRIMARY KEY, a_id INTEGER REFERENCES a(id)) STRICT;",
	}
	backups := t.TempDir()
	fixed := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	res, err := db.migrate(ctx, testMigrations(v2), "m", MigrateOptions{BackupDir: backups, Now: func() time.Time { return fixed }})
	if err != nil {
		t.Fatal(err)
	}
	if res.From != 1 || res.To != 2 {
		t.Fatalf("result %+v", res)
	}
	if !strings.HasSuffix(res.BackupPath, "gomnom-pre-v0002-20261202T100000Z.db") {
		t.Fatalf("backup path %q", res.BackupPath)
	}
	if _, err := os.Stat(res.BackupPath); err != nil {
		t.Fatalf("backup missing: %v", err)
	}

	tampered := map[string]string{"0001_a.sql": "CREATE TABLE a (id INTEGER PRIMARY KEY, x TEXT) STRICT;", "0002_b.sql": v2["0002_b.sql"]}
	if _, err := db.migrate(ctx, testMigrations(tampered), "m", MigrateOptions{}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("expected checksum error, got %v", err)
	}

	if _, err := db.migrate(ctx, testMigrations(v1), "m", MigrateOptions{}); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("expected ErrSchemaTooNew, got %v", err)
	}
}

func TestMigrateRejectsGapsAndBadNames(t *testing.T) {
	db := openTest(t)
	ctx := context.Background()
	if _, err := db.migrate(ctx, testMigrations(map[string]string{"0002_x.sql": "SELECT 1;"}), "m", MigrateOptions{}); err == nil {
		t.Fatal("expected gap error")
	}
	if _, err := db.migrate(ctx, testMigrations(map[string]string{"1_x.sql": "SELECT 1;"}), "m", MigrateOptions{}); err == nil {
		t.Fatal("expected naming error")
	}
}

func TestMigrationWithoutForeignKeysRebuildsTable(t *testing.T) {
	db := openTest(t)
	ctx := context.Background()
	files := map[string]string{
		"0001_a.sql": `CREATE TABLE parent (id INTEGER PRIMARY KEY) STRICT;
			CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id)) STRICT;
			INSERT INTO parent (id) VALUES (1); INSERT INTO child (id, parent_id) VALUES (1, 1);`,
		// Rebuilding parent drops it temporarily; with enforcement on this
		// would fail or cascade.
		"0002_rebuild.sql": noForeignKeysMarker + `
			CREATE TABLE parent_new (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '') STRICT;
			INSERT INTO parent_new (id) SELECT id FROM parent;
			DROP TABLE parent;
			ALTER TABLE parent_new RENAME TO parent;`,
	}
	if _, err := db.migrate(ctx, testMigrations(files), "m", MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	var fk int
	if err := db.W.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys not restored: %d, %v", fk, err)
	}
	var n int
	if err := db.R.QueryRowContext(ctx, `SELECT count(*) FROM child JOIN parent ON parent.id = child.parent_id`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("data lost: %d, %v", n, err)
	}

	broken := map[string]string{
		"0001_a.sql":       files["0001_a.sql"],
		"0002_rebuild.sql": files["0002_rebuild.sql"],
		"0003_break.sql":   noForeignKeysMarker + "\nDELETE FROM parent;",
	}
	if _, err := db.migrate(ctx, testMigrations(broken), "m", MigrateOptions{}); err == nil {
		t.Fatal("expected foreign key violation")
	}
	if err := db.R.QueryRowContext(ctx, `SELECT count(*) FROM parent`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("failed migration was not rolled back: %d, %v", n, err)
	}
}

func TestBackupAndRestore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "live.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.W.ExecContext(ctx, `INSERT INTO idempotency_keys (scope, key, method, path, request_hash, created_at, expires_at) VALUES ('s','k','POST','/x','h',1,2)`); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(dir, "backups", "b.db")
	if err := db.Backup(ctx, backup); err != nil {
		t.Fatal(err)
	}
	if err := db.Backup(ctx, backup); err == nil {
		t.Fatal("backup must not overwrite")
	}
	if info, _ := os.Stat(backup); info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode %v", info.Mode().Perm())
	}
	if _, err := db.W.ExecContext(ctx, `DELETE FROM idempotency_keys`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	if _, err := Restore(ctx, backup, dbPath, RestoreOptions{}); err == nil {
		t.Fatal("restore over existing database without force must fail")
	}
	res, err := Restore(ctx, backup, dbPath, RestoreOptions{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.SchemaVersion != LatestVersion() || res.ReplacedPath == "" {
		t.Fatalf("result %+v", res)
	}
	db2, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var n int
	if err := db2.R.QueryRowContext(ctx, `SELECT count(*) FROM idempotency_keys`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("restored rows = %d, %v", n, err)
	}

	notDB := filepath.Join(dir, "junk.db")
	if err := os.WriteFile(notDB, []byte("not sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(ctx, notDB, filepath.Join(dir, "other.db"), RestoreOptions{}); err == nil {
		t.Fatal("restoring junk must fail")
	}
}

func TestIdempotencyStore(t *testing.T) {
	db := openTest(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx, MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	s := NewIdempotencyStore(db, func() time.Time { return now })
	rec := IdempotencyRecord{Scope: "anon", Key: "k1", Method: "POST", Path: "/x", RequestHash: "h1"}

	existing, ok, err := s.Reserve(ctx, rec, time.Hour, time.Minute)
	if err != nil || !ok || existing != nil {
		t.Fatalf("first reserve: %v %v %v", existing, ok, err)
	}
	existing, ok, err = s.Reserve(ctx, rec, time.Hour, time.Minute)
	if err != nil || ok || existing == nil || !existing.InProgress() {
		t.Fatalf("second reserve should see in-progress: %+v %v %v", existing, ok, err)
	}
	if err := s.Complete(ctx, "anon", "k1", 201, map[string]string{"Content-Type": "application/json", "Location": "/x/1"}, []byte(`{"id":1}`)); err != nil {
		t.Fatal(err)
	}
	existing, _, _ = s.Reserve(ctx, rec, time.Hour, time.Minute)
	if existing == nil || existing.StatusCode != 201 || string(existing.ResponseBody) != `{"id":1}` || existing.Headers["Location"] != "/x/1" {
		t.Fatalf("completed record: %+v", existing)
	}

	// Stale in-progress reservation is taken over.
	rec2 := rec
	rec2.Key = "k2"
	if _, ok, _ := s.Reserve(ctx, rec2, time.Hour, time.Minute); !ok {
		t.Fatal("reserve k2")
	}
	now = now.Add(2 * time.Minute)
	if _, ok, err := s.Reserve(ctx, rec2, time.Hour, time.Minute); !ok || err != nil {
		t.Fatalf("stale reservation not replaced: %v %v", ok, err)
	}

	// Release allows a retry.
	if err := s.Release(ctx, "anon", "k2"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Reserve(ctx, rec2, time.Hour, time.Minute); !ok {
		t.Fatal("reserve after release")
	}

	now = now.Add(2 * time.Hour)
	n, err := s.PurgeExpired(ctx)
	if err != nil || n != 2 {
		t.Fatalf("purged %d, %v", n, err)
	}
}

func TestWithTxRollsBack(t *testing.T) {
	db := openTest(t)
	ctx := context.Background()
	if _, err := db.W.ExecContext(ctx, `CREATE TABLE t (v INTEGER)`); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err := db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (1)`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	var n int
	if err := db.R.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows = %d, %v", n, err)
	}
}

// 0027 keeps only the strictest of vegan, vegetarian and pescatarian.
func TestDietLevelMigration(t *testing.T) {
	db := openTest(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx, MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	// A slice, not a map: households and expectations must line up.
	cases := []struct{ in, want string }{
		{`["pescatarian","vegan","vegetarian"]`, `["vegan"]`},
		{`["gluten_free","pescatarian","vegetarian"]`, `["gluten_free","vegetarian"]`},
		{`["lactose_free","pescatarian"]`, `["lactose_free","pescatarian"]`},
		{`[]`, `[]`},
	}
	for n, c := range cases {
		if _, err := db.W.ExecContext(ctx, `INSERT INTO households (id, name, timezone, profile, version, created_at, updated_at)
			VALUES (?, 'H', 'Europe/Berlin', json_object('dietTags', json(?), 'devices', json('[]')), 1, 0, 0)`, fmt.Sprintf("h%d", n), c.in); err != nil {
			t.Fatal(err)
		}
	}
	ms, err := Migrations()
	if err != nil {
		t.Fatal(err)
	}
	var m Migration
	for _, x := range ms {
		if x.Version == 27 {
			m = x
		}
	}
	if m.Version != 27 {
		t.Fatal("migration 27 is missing")
	}
	if _, err := db.W.ExecContext(ctx, m.SQL); err != nil {
		t.Fatal(err)
	}
	for n, c := range cases {
		var got string
		if err := db.R.QueryRowContext(ctx, `SELECT json_extract(profile, '$.dietTags') FROM households WHERE id = ?`, fmt.Sprintf("h%d", n)).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.in, got, c.want)
		}
	}
}
