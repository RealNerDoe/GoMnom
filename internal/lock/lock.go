// SPDX-License-Identifier: MPL-2.0

// Package lock provides an exclusive, advisory process lock on a file next to
// the database. It ensures that only one server process, migration or restore
// works on a database at a time. The lock is released automatically by the
// operating system when the process exits.
package lock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrHeld is returned when another process holds the lock.
var ErrHeld = errors.New("database is locked by another gomnom process")

// Lock is a held file lock.
type Lock struct {
	f *os.File
}

// Acquire takes the lock for the database at dbPath without blocking.
func Acquire(dbPath string) (*Lock, error) {
	path := dbPath + ".lock"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create lock directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := tryLock(f); err != nil {
		f.Close()
		return nil, err
	}
	return &Lock{f: f}, nil
}

// Release frees the lock.
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := unlock(l.f)
	cerr := l.f.Close()
	l.f = nil
	return errors.Join(err, cerr)
}
