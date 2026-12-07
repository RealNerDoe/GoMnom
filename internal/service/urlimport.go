// SPDX-License-Identifier: MPL-2.0

package service

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/auth"
	"github.com/RealNerDoe/GoMnom/internal/catalog"
	"github.com/RealNerDoe/GoMnom/internal/config"
	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/netguard"
	"github.com/RealNerDoe/GoMnom/internal/recipeimport"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

// URL import errors. ImportError carries a reason that is safe to show:
// it never names resolved addresses, so imports cannot be used to map
// the server's network.
var (
	ErrURLImportDisabled = errors.New("importing from web pages is disabled")
	ErrRecipeExists      = errors.New("this page was already imported")
)

// ImportError explains why a page could not be imported.
type ImportError struct {
	Reason string // not-allowed, unreachable, too-large, not-html, no-recipe
	err    error
}

func (e *ImportError) Error() string { return "import " + e.Reason + ": " + e.err.Error() }
func (e *ImportError) Unwrap() error { return e.err }

type urlImporter struct {
	fetcher *netguard.Fetcher
	limiter *auth.Limiter // per household
}

// Defaults of the URL import rate limit per household.
const (
	DefaultURLImportBurst    = 30
	DefaultURLImportInterval = 10 * time.Second
)

// ConfigureURLImport enables importing from web pages. fetcher may be
// nil to build one from cfg (tests pass their own).
func (s *Service) ConfigureURLImport(cfg config.URLImport, fetcher *netguard.Fetcher) {
	if !cfg.Enabled {
		s.urlImport = nil
		return
	}
	if fetcher == nil {
		fetcher = netguard.New(netguard.Options{Allowed: cfg.AllowedNetworks})
	}
	// Per household: a burst of imports (filling the archive), then one
	// every interval, so GoMnom never floods other sites.
	burst, interval := cfg.Burst, cfg.Interval
	if burst <= 0 {
		burst = DefaultURLImportBurst
	}
	if interval <= 0 {
		interval = DefaultURLImportInterval
	}
	s.urlImport = &urlImporter{fetcher: fetcher, limiter: auth.NewLimiter(burst, interval, s.now)}
}

// URLImportResult is a stored recipe plus what the importer noticed.
type URLImportResult struct {
	View     RecipeView
	Warnings []string
	Remapped int
}

// ImportRecipeFromURL fetches a page, reads its schema.org recipe and
// stores it for the household only, with the page as source.
func (s *Service) ImportRecipeFromURL(ctx context.Context, a Actor, householdID, rawURL string) (URLImportResult, error) {
	var res URLImportResult
	if err := s.access(ctx, s.db.R, a, householdID, household.PermRead, ScopeRecipesWrite); err != nil {
		return res, err
	}
	if s.urlImport == nil {
		return res, ErrURLImportDisabled
	}
	rawURL = strings.TrimSpace(rawURL)
	if len(rawURL) > 2000 || rawURL == "" {
		return res, invalid("/url", "must be a URL of at most 2000 characters")
	}
	if ok, wait := s.urlImport.limiter.Allow(householdID); !ok {
		return res, &RateLimitedError{Wait: wait}
	}
	var dup int
	if err := s.db.R.QueryRowContext(ctx, `SELECT count(*) FROM recipes WHERE household_id = ? AND source_url = ? AND deleted_at IS NULL`,
		householdID, rawURL).Scan(&dup); err != nil {
		return res, err
	}
	if dup > 0 {
		return res, ErrRecipeExists
	}

	page, err := s.urlImport.fetcher.Get(ctx, rawURL, "text/html", "application/xhtml+xml", "application/ld+json")
	if err != nil {
		return res, classifyFetch(err)
	}
	draft, err := recipeimport.Parse(page.Body, page.FinalURL.String(), siteName(page.FinalURL))
	if err != nil {
		return res, &ImportError{Reason: "no-recipe", err: err}
	}
	// Keep the URL the user entered: it identifies the import.
	draft.Content.Source.URL = rawURL
	res.Warnings = draft.Warnings

	now := s.now()
	err = s.db.WithTx(ctx, func(tx *sql.Tx) error {
		ings, err := storage.ListIngredients(ctx, tx, householdID)
		if err != nil {
			return err
		}
		m := catalog.NewMatcher(ings)
		for i := range draft.Content.Ingredients {
			l := &draft.Content.Ingredients[i]
			if r := m.Match(l.Name, l.Unit); r.Confident {
				l.IngredientID = r.Candidates[0].Ingredient.ID
				res.Remapped++
			}
		}
		return s.createRecipeTx(ctx, tx, a, householdID, draft.Content, OriginURL, "", now, &res.View)
	})
	return res, err
}

func siteName(u *url.URL) string {
	return strings.TrimPrefix(u.Hostname(), "www.")
}

func classifyFetch(err error) error {
	switch {
	case errors.Is(err, netguard.ErrBlocked), errors.Is(err, netguard.ErrScheme), errors.Is(err, netguard.ErrPort):
		return &ImportError{Reason: "not-allowed", err: err}
	case errors.Is(err, netguard.ErrTooLarge):
		return &ImportError{Reason: "too-large", err: err}
	case errors.Is(err, netguard.ErrContentType):
		return &ImportError{Reason: "not-html", err: err}
	default:
		return &ImportError{Reason: "unreachable", err: err}
	}
}

// RateLimitedError asks the caller to wait.
type RateLimitedError struct{ Wait time.Duration }

func (e *RateLimitedError) Error() string { return "rate limited" }
