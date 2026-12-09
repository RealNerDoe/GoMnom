// SPDX-License-Identifier: MPL-2.0

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/storage"
)

const (
	idempotencyTTL        = 24 * time.Hour
	idempotencyStaleAfter = 5 * time.Minute
	idempotencyMaxBody    = maxImportBody // request and stored response
)

// replayedHeaders are stored with a response and sent again on replay.
var replayedHeaders = []string{"Content-Type", "Location", "ETag", "Last-Modified"}

// ScopeFunc returns the namespace of idempotency keys for a request, e.g. the
// authenticated principal, so different users can use the same key.
type ScopeFunc func(*http.Request) string

// withIdempotency implements the Idempotency-Key header for unsafe methods.
// A retry with the same key and request returns the stored response; reusing
// a key for a different request is rejected with 422; a concurrent retry
// while the first request runs gets 409. Responses with status >= 500 are not
// stored so the client can retry.
func withIdempotency(store *storage.IdempotencyStore, scope ScopeFunc, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get("Idempotency-Key")
			// Only authenticated requests get a stored record: anonymous ones
			// (sign-in, registration) would let anyone fill the table and
			// keep responses such as a session's CSRF token for a day.
			if key == "" || !isUnsafe(r.Method) || scope(r) == anonymousScope {
				next.ServeHTTP(w, r)
				return
			}
			if !validIdempotencyKey(key) {
				WriteProblem(w, r, NewProblem(http.StatusBadRequest, ProblemValidation,
					"Idempotency-Key must be 1 to 255 printable ASCII characters.",
					FieldError{Field: "Idempotency-Key", Message: "invalid format"}))
				return
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, idempotencyMaxBody))
			if err != nil {
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					writeProblem(w, r, http.StatusRequestEntityTooLarge, ProblemPayloadTooLarge, "")
					return
				}
				writeProblem(w, r, http.StatusBadRequest, ProblemBadRequest, "could not read request body")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))

			sum := sha256.New()
			for _, part := range [][]byte{[]byte(r.Method), []byte(r.URL.Path), []byte(r.URL.RawQuery), body} {
				sum.Write([]byte(strconv.Itoa(len(part))))
				sum.Write([]byte{':'})
				sum.Write(part)
			}
			rec := storage.IdempotencyRecord{
				Scope: scope(r), Key: key, Method: r.Method, Path: r.URL.Path,
				RequestHash: hex.EncodeToString(sum.Sum(nil)),
			}
			ctx := context.WithoutCancel(r.Context())
			existing, reserved, err := store.Reserve(ctx, rec, idempotencyTTL, idempotencyStaleAfter)
			if err != nil {
				logger.ErrorContext(ctx, "idempotency reserve failed", slog.Any("error", err), slog.String("request_id", RequestID(ctx)))
				writeProblem(w, r, http.StatusInternalServerError, ProblemInternal, "")
				return
			}
			if !reserved {
				switch {
				case existing.RequestHash != rec.RequestHash:
					writeProblem(w, r, http.StatusUnprocessableEntity, ProblemIdempotencyReused,
						"This Idempotency-Key was already used for a different request.")
				case existing.InProgress():
					w.Header().Set("Retry-After", "1")
					writeProblem(w, r, http.StatusConflict, ProblemIdempotencyInFlight, "")
				default:
					for k, v := range existing.Headers {
						w.Header().Set(k, v)
					}
					w.Header().Set("Idempotent-Replayed", "true")
					w.WriteHeader(existing.StatusCode)
					_, _ = w.Write(existing.ResponseBody)
				}
				return
			}

			cw := &captureWriter{ResponseWriter: w}
			completed := false
			defer func() {
				if completed {
					return
				}
				// Panic or failure: free the key so the client can retry.
				if err := store.Release(ctx, rec.Scope, rec.Key); err != nil {
					logger.ErrorContext(ctx, "idempotency release failed", slog.Any("error", err))
				}
			}()
			next.ServeHTTP(cw, r)

			status := cw.status
			if status == 0 {
				status = http.StatusOK
			}
			if status >= 500 || cw.overflow {
				return // deferred release
			}
			headers := map[string]string{}
			for _, h := range replayedHeaders {
				if v := w.Header().Get(h); v != "" {
					headers[h] = v
				}
			}
			if err := store.Complete(ctx, rec.Scope, rec.Key, status, headers, cw.buf.Bytes()); err != nil {
				logger.ErrorContext(ctx, "idempotency complete failed", slog.Any("error", err))
				return
			}
			completed = true
		})
	}
}

func isUnsafe(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func validIdempotencyKey(k string) bool {
	if len(k) == 0 || len(k) > 255 {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < 0x21 || k[i] > 0x7e {
			return false
		}
	}
	return true
}

// captureWriter passes the response through and keeps a copy for storage.
type captureWriter struct {
	http.ResponseWriter
	status   int
	buf      bytes.Buffer
	overflow bool
}

func (c *captureWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if !c.overflow {
		if c.buf.Len()+len(b) > idempotencyMaxBody {
			c.overflow = true
			c.buf.Reset()
		} else {
			c.buf.Write(b)
		}
	}
	return c.ResponseWriter.Write(b)
}

func (c *captureWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }
