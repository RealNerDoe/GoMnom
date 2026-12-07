// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// noForeignKeysMarker on the first line of a migration runs it with foreign
// key enforcement disabled, which SQLite needs for table rebuilds. PRAGMA
// foreign_keys has no effect inside a transaction, so such migrations get a
// dedicated code path and a foreign_key_check before commit.
const noForeignKeysMarker = "-- gomnom:no-foreign-keys"

var migrationName = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)

// Migration is one embedded schema migration.
type Migration struct {
	Version  int
	Name     string
	SQL      string
	Checksum string
}

// ErrSchemaTooNew means the database was migrated by a newer gomnom version.
var ErrSchemaTooNew = errors.New("database schema is newer than this gomnom version")

// Migrations returns all embedded migrations in order.
func Migrations() ([]Migration, error) { return loadMigrations(migrationFS, "migrations") }

func loadMigrations(fsys fs.FS, dir string) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	var out []Migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migration file %q does not match NNNN_name.sql", e.Name())
		}
		b, err := fs.ReadFile(fsys, dir+"/"+e.Name())
		if err != nil {
			return nil, err
		}
		v, _ := strconv.Atoi(m[1])
		sum := sha256.Sum256(b)
		out = append(out, Migration{Version: v, Name: m[2], SQL: string(b), Checksum: hex.EncodeToString(sum[:])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	for i, m := range out {
		if m.Version != i+1 {
			return nil, fmt.Errorf("migrations must be numbered consecutively from 0001, found %04d at position %d", m.Version, i+1)
		}
	}
	return out, nil
}

// LatestVersion is the schema version this binary migrates to.
func LatestVersion() int {
	ms, err := Migrations()
	if err != nil || len(ms) == 0 {
		return 0
	}
	return ms[len(ms)-1].Version
}

const createMigrationsTable = `CREATE TABLE IF NOT EXISTS schema_migrations (
	version    INTEGER PRIMARY KEY,
	name       TEXT NOT NULL,
	checksum   TEXT NOT NULL,
	applied_at TEXT NOT NULL
) STRICT`

// SchemaVersion returns the highest applied migration (0 for a new database).
func SchemaVersion(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (int, error) {
	var exists int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='schema_migrations'`).Scan(&exists)
	if err != nil || exists == 0 {
		return 0, err
	}
	var v sql.NullInt64
	if err := q.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&v); err != nil {
		return 0, err
	}
	return int(v.Int64), nil
}

// MigrateOptions controls Migrate.
type MigrateOptions struct {
	// BackupDir receives a consistent copy of an existing database before
	// pending migrations are applied. Empty disables the backup.
	BackupDir string
	// Now is used for backup file names; defaults to time.Now.
	Now func() time.Time
}

// MigrateResult reports what Migrate did.
type MigrateResult struct {
	From, To   int
	BackupPath string
}

// Migrate verifies applied migrations and applies pending ones.
func (db *DB) Migrate(ctx context.Context, opts MigrateOptions) (MigrateResult, error) {
	return db.migrate(ctx, migrationFS, "migrations", opts)
}

func (db *DB) migrate(ctx context.Context, fsys fs.FS, dir string, opts MigrateOptions) (MigrateResult, error) {
	var res MigrateResult
	ms, err := loadMigrations(fsys, dir)
	if err != nil {
		return res, err
	}
	if _, err := db.W.ExecContext(ctx, createMigrationsTable); err != nil {
		return res, fmt.Errorf("create schema_migrations: %w", err)
	}

	applied := map[int]string{}
	rows, err := db.W.QueryContext(ctx, `SELECT version, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var v int
		var sum string
		if err := rows.Scan(&v, &sum); err != nil {
			rows.Close()
			return res, err
		}
		applied[v] = sum
		res.From = max(res.From, v)
	}
	if err := rows.Close(); err != nil {
		return res, err
	}

	if res.From > len(ms) {
		return res, fmt.Errorf("%w (database: %d, binary: %d)", ErrSchemaTooNew, res.From, len(ms))
	}
	var pending []Migration
	for _, m := range ms {
		sum, ok := applied[m.Version]
		switch {
		case !ok:
			pending = append(pending, m)
		case sum != m.Checksum:
			return res, fmt.Errorf("migration %04d_%s was modified after it was applied (checksum mismatch)", m.Version, m.Name)
		}
	}
	res.To = res.From
	if len(pending) == 0 {
		return res, nil
	}
	if pending[0].Version != res.From+1 {
		return res, fmt.Errorf("migration %04d is missing in the database although later ones were applied", pending[0].Version)
	}

	if res.From > 0 && opts.BackupDir != "" {
		now := time.Now
		if opts.Now != nil {
			now = opts.Now
		}
		name := fmt.Sprintf("gomnom-pre-v%04d-%s.db", pending[0].Version, now().UTC().Format("20060102T150405Z"))
		res.BackupPath = filepath.Join(opts.BackupDir, name)
		if err := db.Backup(ctx, res.BackupPath); err != nil {
			return res, fmt.Errorf("backup before migration: %w", err)
		}
	}

	for _, m := range pending {
		if err := db.apply(ctx, m); err != nil {
			return res, fmt.Errorf("apply migration %04d_%s: %w", m.Version, m.Name, err)
		}
		res.To = m.Version
	}
	return res, nil
}

func (db *DB) apply(ctx context.Context, m Migration) error {
	record := func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, name, checksum, applied_at) VALUES (?, ?, ?, ?)`,
			m.Version, m.Name, m.Checksum, time.Now().UTC().Format(time.RFC3339Nano))
		return err
	}
	if !strings.HasPrefix(m.SQL, noForeignKeysMarker) {
		return db.WithTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
				return err
			}
			return record(tx)
		})
	}

	// The writer pool has a single connection, so the PRAGMA applies to the
	// same connection the transaction runs on.
	if _, err := db.W.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer db.W.ExecContext(context.WithoutCancel(ctx), `PRAGMA foreign_keys = ON`) //nolint:errcheck // best effort restore
	return db.WithTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
		if err != nil {
			return err
		}
		violation := rows.Next()
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if violation {
			return errors.New("foreign key violations after migration")
		}
		return record(tx)
	})
}
