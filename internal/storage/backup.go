// SPDX-License-Identifier: MPL-2.0

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// Backup writes a consistent copy of the database to dest using VACUUM INTO.
// It is safe while the server is running. dest must not exist yet. The file
// contains personal data and is created with mode 0600.
func (db *DB) Backup(ctx context.Context, dest string) error {
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("backup target %s already exists", dest)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	// VACUUM INTO only reads, so the reader pool would do, but query_only
	// forbids it; use the writer.
	if _, err := db.W.ExecContext(ctx, `VACUUM INTO ?`, dest); err != nil {
		return fmt.Errorf("vacuum into %s: %w", dest, err)
	}
	return os.Chmod(dest, 0o600)
}

// RestoreOptions controls Restore.
type RestoreOptions struct {
	// Force replaces an existing database. The replaced file is kept next to
	// it with a ".replaced-<timestamp>" suffix.
	Force bool
	Now   func() time.Time
}

// RestoreResult reports what Restore did.
type RestoreResult struct {
	SchemaVersion int
	ReplacedPath  string
}

// Restore replaces the database at dbPath with the backup at src. The caller
// must hold the database lock (no server running). Pending migrations are
// applied on the next start, with a backup taken first.
func Restore(ctx context.Context, src, dbPath string, opts RestoreOptions) (RestoreResult, error) {
	var res RestoreResult
	version, err := inspectBackup(ctx, src)
	if err != nil {
		return res, err
	}
	res.SchemaVersion = version
	if version > LatestVersion() {
		return res, fmt.Errorf("%w (backup: %d, binary: %d)", ErrSchemaTooNew, version, LatestVersion())
	}

	if _, err := os.Stat(dbPath); err == nil && !opts.Force {
		return res, fmt.Errorf("database %s exists; use --force to replace it", dbPath)
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return res, err
	}

	tmp := dbPath + ".restore-tmp"
	if err := copyFile(src, tmp); err != nil {
		os.Remove(tmp)
		return res, fmt.Errorf("copy backup: %w", err)
	}
	if _, err := os.Stat(dbPath); err == nil {
		now := time.Now
		if opts.Now != nil {
			now = opts.Now
		}
		res.ReplacedPath = dbPath + ".replaced-" + now().UTC().Format("20060102T150405Z")
		if err := os.Rename(dbPath, res.ReplacedPath); err != nil {
			os.Remove(tmp)
			return res, fmt.Errorf("keep replaced database: %w", err)
		}
	}
	// Stale WAL/SHM files of the old database must not be applied to the
	// restored one.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, err
		}
	}
	if err := os.Rename(tmp, dbPath); err != nil {
		return res, fmt.Errorf("activate restored database: %w", err)
	}
	return res, nil
}

func inspectBackup(ctx context.Context, src string) (int, error) {
	if _, err := os.Stat(src); err != nil {
		return 0, err
	}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "query_only(1)")
	db, err := sql.Open("sqlite", "file:"+src+"?"+q.Encode())
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var check string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&check); err != nil {
		return 0, fmt.Errorf("%s is not a readable SQLite database: %w", src, err)
	}
	if check != "ok" {
		return 0, fmt.Errorf("integrity check of %s failed: %s", src, check)
	}
	v, err := SchemaVersion(ctx, db)
	if err != nil {
		return 0, err
	}
	if v == 0 {
		return 0, fmt.Errorf("%s is not a gomnom database (no schema_migrations)", src)
	}
	return v, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
