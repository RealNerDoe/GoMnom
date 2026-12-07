// SPDX-License-Identifier: MPL-2.0

//go:build unix

package lock

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestAcquireIsExclusive(t *testing.T) {
	db := filepath.Join(t.TempDir(), "x.db")
	l1, err := Acquire(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(db); !errors.Is(err, ErrHeld) {
		t.Fatalf("second Acquire: got %v, want ErrHeld", err)
	}
	if err := l1.Release(); err != nil {
		t.Fatal(err)
	}
	l2, err := Acquire(db)
	if err != nil {
		t.Fatalf("Acquire after Release: %v", err)
	}
	_ = l2.Release()
}
