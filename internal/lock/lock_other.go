// SPDX-License-Identifier: MPL-2.0

//go:build !unix

package lock

import "os"

// Non-Unix platforms are not a deployment target; the lock is a no-op there.
func tryLock(*os.File) error { return nil }

func unlock(*os.File) error { return nil }
