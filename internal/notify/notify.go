// SPDX-License-Identifier: MPL-2.0

// Package notify sends notifications over Web Push and e-mail and renders
// their texts. It knows nothing about households: the service decides who
// gets what and when.
package notify

import (
	"errors"
	"fmt"
)

// Message is what a member sees: no preferences, no tokens.
type Message struct {
	Title string
	Body  string
	URL   string // absolute or app-relative; empty for none
}

// Errors of senders.
var (
	// ErrGone: the push subscription no longer exists (404/410).
	ErrGone = errors.New("push subscription expired")
	// ErrNotConfigured: the channel is not set up on this instance.
	ErrNotConfigured = errors.New("channel not configured")
)

// PermanentError will not succeed when retried.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

func permanent(format string, args ...any) error {
	return &PermanentError{Err: fmt.Errorf(format, args...)}
}

// Retryable reports whether a send may succeed later.
func Retryable(err error) bool {
	var p *PermanentError
	return err != nil && !errors.Is(err, ErrGone) && !errors.Is(err, ErrNotConfigured) && !errors.As(err, &p)
}
