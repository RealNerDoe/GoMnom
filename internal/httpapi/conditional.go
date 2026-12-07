// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// ETag returns the strong entity tag for a resource version.
func ETag(version int64) string { return `"v` + strconv.FormatInt(version, 10) + `"` }

// ErrPreconditionRequired and ErrPreconditionFailed are returned by CheckIfMatch.
var (
	ErrPreconditionRequired = errors.New("If-Match header required")
	ErrPreconditionFailed   = errors.New("resource was modified")
)

// unweak drops the weak marker of an entity tag. Our ETags name a version
// of the resource, not a byte representation, so W/"v7" is still version 7.
// Reverse proxies that compress responses (nginx gzip and brotli, for
// example) turn strong ETags into weak ones; clients then send the weak form
// back in If-Match. Comparing strictly (RFC 9110, section 13.1.1) would make
// every update behind such a proxy fail as a conflict.
func unweak(tag string) string { return strings.TrimPrefix(tag, "W/") }

// CheckIfMatch implements optimistic concurrency for updates. A missing
// header is an error because every update of a versioned resource must state
// the version it is based on. Weak tags count as their version (see unweak).
func CheckIfMatch(r *http.Request, current string) error {
	raw := strings.TrimSpace(strings.Join(r.Header.Values("If-Match"), ","))
	if raw == "" {
		return ErrPreconditionRequired
	}
	if raw == "*" {
		return nil
	}
	for _, tag := range strings.Split(raw, ",") {
		if unweak(strings.TrimSpace(tag)) == current {
			return nil
		}
	}
	return ErrPreconditionFailed
}

// WritePreconditionError maps CheckIfMatch errors to problems.
func WritePreconditionError(w http.ResponseWriter, r *http.Request, current string, err error) {
	switch {
	case errors.Is(err, ErrPreconditionRequired):
		writeProblem(w, r, http.StatusPreconditionRequired, ProblemPreconditionRequired, "Send If-Match with the ETag of the version you want to change.")
	default:
		w.Header().Set("ETag", current)
		writeProblem(w, r, http.StatusPreconditionFailed, ProblemPreconditionFailed, "The resource was changed by someone else. Reload and try again.")
	}
}

// Pagination defaults.
const (
	DefaultPageLimit = 50
	MaxPageLimit     = 200
)

// Page is a parsed pagination request.
type Page struct {
	Limit int
	// After is the opaque sort key of the last item of the previous page;
	// empty for the first page. Its meaning is defined by each list endpoint.
	After string
}

type cursorPayload struct {
	V     int    `json:"v"`
	After string `json:"a"`
}

// EncodeCursor turns a sort key into an opaque cursor.
func EncodeCursor(after string) string {
	b, _ := json.Marshal(cursorPayload{V: 1, After: after})
	return base64.RawURLEncoding.EncodeToString(b)
}

// ParsePage reads the cursor and limit query parameters.
func ParsePage(r *http.Request) (Page, []FieldError) {
	p := Page{Limit: DefaultPageLimit}
	var errs []FieldError
	q := r.URL.Query()
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > MaxPageLimit {
			errs = append(errs, FieldError{Field: "limit", Message: fmt.Sprintf("must be an integer between 1 and %d", MaxPageLimit)})
		} else {
			p.Limit = n
		}
	}
	if raw := q.Get("cursor"); raw != "" {
		var c cursorPayload
		b, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || len(raw) > 512 || json.Unmarshal(b, &c) != nil || c.V != 1 {
			errs = append(errs, FieldError{Field: "cursor", Message: "invalid or expired cursor"})
		} else {
			p.After = c.After
		}
	}
	return p, errs
}
