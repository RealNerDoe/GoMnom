// SPDX-License-Identifier: MPL-2.0

// Package service implements the use cases shared by the HTTP API and the
// CLI. Every household-scoped operation starts with a membership check, so
// tenant isolation does not depend on the caller.
package service

import (
	"errors"
	"log/slog"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/ai"
	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/selection"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// Errors returned by the service. The HTTP layer maps them to problems.
var (
	ErrInvalidCredentials = errors.New("invalid e-mail or password")
	ErrUnauthenticated    = errors.New("not signed in")
	ErrForbidden          = errors.New("not allowed")
	ErrNotFound           = storage.ErrNotFound
	ErrConflict           = storage.ErrConflict
	ErrVersionMismatch    = errors.New("resource was modified")
	ErrPreconditionNeeded = errors.New("If-Match required")
	ErrLastOwner          = errors.New("a household needs at least one owner")
	ErrEmailTaken         = errors.New("e-mail address already in use")
)

// ValidationError lists invalid fields (JSON pointers).
type ValidationError struct {
	Fields []FieldError
}

// FieldError is one invalid field.
type FieldError struct {
	Field   string
	Message string
}

func (v *ValidationError) Error() string {
	if len(v.Fields) == 0 {
		return "validation failed"
	}
	return v.Fields[0].Field + ": " + v.Fields[0].Message
}

func invalid(field, msg string) error {
	return &ValidationError{Fields: []FieldError{{Field: field, Message: msg}}}
}

// Options configure the service.
type Options struct {
	SessionIdle     time.Duration // sliding expiry
	SessionAbsolute time.Duration // hard cap since sign-in
	TouchInterval   time.Duration // how often last_seen is written
}

// DefaultOptions: 30 days sliding, at most 90 days, touch every 10 minutes.
var DefaultOptions = Options{SessionIdle: 30 * 24 * time.Hour, SessionAbsolute: 90 * 24 * time.Hour, TouchInterval: 10 * time.Minute}

// Service bundles the dependencies of all use cases.
type Service struct {
	db     *storage.DB
	hasher *auth.Hasher
	opts   Options
	now    func() time.Time
	log    *slog.Logger
	oidc   *oidcClient // nil when OIDC is not configured
	// urlImport is nil when importing from web pages is disabled.
	urlImport     *urlImporter
	wake          chan struct{}          // nudges the scheduler
	random        selection.RandomSource // lotteries; crypto/rand outside tests
	events        *hub                   // live updates for household members
	aiCfg         aiRuntime              // AI mode, provider and metrics
	notifyCfg     notifyRuntime          // notification channels
	signup        bool                   // self-registration allowed
	quotas        Quotas                 // limits per account and household
	passwordLimit *auth.Limiter          // password changes per account
	oauth         oauthRuntime           // remote MCP endpoint (ADR 0013)
	twoFactor     twoFactorRuntime       // ADR 0016
	shares        *shareRuntime          // rate limits for recipe sharing (ADR 0015)
	catalogWrites *auth.Limiter          // writes of nutrition values and prices per token (ADR 0018)
}

// New creates the service. now and logger may be nil.
func New(db *storage.DB, hasher *auth.Hasher, opts Options, now func() time.Time, logger *slog.Logger) *Service {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	s := &Service{db: db, hasher: hasher, opts: opts, now: func() time.Time { return now().UTC() }, log: logger,
		wake: make(chan struct{}, 1), random: selection.CryptoRandom{}, events: newHub(),
		aiCfg: aiRuntime{mode: config.AIModeDisabled, metrics: ai.NewMetrics(), wake: make(chan struct{}, 1)}}
	s.quotas = DefaultQuotas
	s.passwordLimit = auth.NewLimiter(5, 15*time.Minute, s.now)
	s.shares = newShareRuntime(s.now)
	s.catalogWrites = newCatalogWriteLimiter(s.now)
	s.notifyCfg = notifyRuntime{wake: make(chan struct{}, 1), testLimit: auth.NewLimiter(5, 10*time.Minute, s.now),
		verifyLimit: auth.NewLimiter(3, time.Hour, s.now), inviteLimit: auth.NewLimiter(10, time.Hour, s.now)}
	return s
}

// Precondition is a parsed If-Match header for versioned updates. The
// service checks it after the tenant check, so foreign resources answer
// 404 regardless of the header.
type Precondition struct {
	Missing bool  // no If-Match header
	Any     bool  // If-Match: *
	Version int64 // the version the client based its change on; 0 if malformed
}

func (p Precondition) check(current int64) error {
	switch {
	case p.Missing:
		return ErrPreconditionNeeded
	case p.Any:
		return nil
	case p.Version != current:
		return ErrVersionMismatch
	}
	return nil
}

// SetRandomSource replaces the lottery's random source (tests).
func (s *Service) SetRandomSource(r selection.RandomSource) { s.random = r }
