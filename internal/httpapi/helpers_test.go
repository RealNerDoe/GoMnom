// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RealNerDoe/GoMnom/internal/service"
	"github.com/RealNerDoe/GoMnom/internal/storage"
)

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func TestIdempotency(t *testing.T) {
	db := testDB(t, true)
	var calls atomic.Int32
	fail := atomic.Bool{}
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if fail.Load() {
			http.Error(w, "temporary", http.StatusServiceUnavailable)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", "/api/v1/things/1")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"echo":` + string(body) + `}`))
	})
	h := withRequestID(withIdempotency(storage.NewIdempotencyStore(db, nil), func(*http.Request) string { return "user:test" }, discardLogger())(inner))

	post := func(key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/things", strings.NewReader(body))
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	first := post("key-1", `1`)
	if first.Code != 201 || calls.Load() != 1 {
		t.Fatalf("first: %d calls=%d", first.Code, calls.Load())
	}
	replay := post("key-1", `1`)
	if replay.Code != 201 || calls.Load() != 1 || replay.Body.String() != first.Body.String() ||
		replay.Header().Get("Idempotent-Replayed") != "true" || replay.Header().Get("Location") != "/api/v1/things/1" {
		t.Fatalf("replay: %d calls=%d body=%s hdr=%v", replay.Code, calls.Load(), replay.Body, replay.Header())
	}

	reused := post("key-1", `2`)
	if reused.Code != http.StatusUnprocessableEntity || calls.Load() != 1 {
		t.Fatalf("reuse with other body: %d", reused.Code)
	}
	if p := decodeProblem(t, reused); p.Type != ProblemTypePrefix+ProblemIdempotencyReused {
		t.Fatalf("problem %+v", p)
	}

	if rr := post("bad key with spaces", `1`); rr.Code != http.StatusBadRequest {
		t.Fatalf("invalid key: %d", rr.Code)
	}

	// Without a key every request executes.
	post("", `1`)
	post("", `1`)
	if calls.Load() != 3 {
		t.Fatalf("calls without key = %d", calls.Load())
	}

	// Server errors are not stored, so a retry executes again.
	fail.Store(true)
	if rr := post("key-2", `5`); rr.Code != 503 {
		t.Fatalf("failing call: %d", rr.Code)
	}
	fail.Store(false)
	if rr := post("key-2", `5`); rr.Code != 201 || rr.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("retry after 5xx: %d %v", rr.Code, rr.Header())
	}

	// Oversized bodies are rejected before the handler runs.
	before := calls.Load()
	if rr := post("key-3", strings.Repeat("x", idempotencyMaxBody+1)); rr.Code != http.StatusRequestEntityTooLarge || calls.Load() != before {
		t.Fatalf("large body: %d", rr.Code)
	}
}

func TestCheckIfMatch(t *testing.T) {
	cur := ETag(7)
	cases := []struct {
		header string
		want   error
	}{
		{"", ErrPreconditionRequired},
		{`"v7"`, nil},
		{`"v6", "v7"`, nil},
		{`*`, nil},
		{`W/"v7"`, nil}, // a compressing proxy weakened the ETag
		{`W/"v6"`, ErrPreconditionFailed},
		{`"v6"`, ErrPreconditionFailed},
	}
	for _, c := range cases {
		r := httptest.NewRequest("PATCH", "/", nil)
		if c.header != "" {
			r.Header.Set("If-Match", c.header)
		}
		if err := CheckIfMatch(r, cur); !errors.Is(err, c.want) {
			t.Errorf("If-Match %q: got %v, want %v", c.header, err, c.want)
		}
	}

	// The service-level precondition reads weak tags the same way.
	for header, want := range map[string]service.Precondition{
		`"v7"`: {Version: 7}, `W/"v7"`: {Version: 7}, `*`: {Any: true}, "": {Missing: true}, `"x"`: {}, `W/"v0"`: {},
	} {
		r := httptest.NewRequest("PATCH", "/", nil)
		if header != "" {
			r.Header.Set("If-Match", header)
		}
		ctx := context.WithValue(context.Background(), ctxHTTPKey{}, httpPair{w: httptest.NewRecorder(), r: r})
		if got := precondition(ctx); got != want {
			t.Errorf("precondition(%q) = %+v, want %+v", header, got, want)
		}
	}

	rr := httptest.NewRecorder()
	WritePreconditionError(rr, httptest.NewRequest("PATCH", "/x", nil), cur, ErrPreconditionFailed)
	if rr.Code != 412 || rr.Header().Get("ETag") != cur {
		t.Fatalf("412 response: %d %v", rr.Code, rr.Header())
	}
	rr = httptest.NewRecorder()
	WritePreconditionError(rr, httptest.NewRequest("PATCH", "/x", nil), cur, ErrPreconditionRequired)
	if rr.Code != 428 {
		t.Fatalf("428 response: %d", rr.Code)
	}
}

func TestParsePage(t *testing.T) {
	p, errs := ParsePage(httptest.NewRequest("GET", "/x", nil))
	if len(errs) != 0 || p.Limit != DefaultPageLimit || p.After != "" {
		t.Fatalf("defaults: %+v %v", p, errs)
	}
	cur := EncodeCursor("2026-12-02|abc")
	p, errs = ParsePage(httptest.NewRequest("GET", "/x?limit=10&cursor="+cur, nil))
	if len(errs) != 0 || p.Limit != 10 || p.After != "2026-12-02|abc" {
		t.Fatalf("round trip: %+v %v", p, errs)
	}
	_, errs = ParsePage(httptest.NewRequest("GET", "/x?limit=500&cursor=bm90LWpzb24", nil))
	if len(errs) != 2 {
		t.Fatalf("expected limit and cursor errors, got %v", errs)
	}
}
