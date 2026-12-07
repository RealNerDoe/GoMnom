// SPDX-License-Identifier: MPL-2.0

// Package ai talks to language model providers for the internal AI
// worker. It knows nothing about households or recipes: the service
// builds the prompt, the provider returns text, the service validates it.
// Provider output is untrusted data.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/config"
)

// Message is one turn of a conversation.
type Message struct {
	Role string // "user" or "assistant"
	Text string
}

// Request asks for one JSON document that matches Schema.
type Request struct {
	System     string
	Messages   []Message
	SchemaName string
	Schema     json.RawMessage
	MaxTokens  int
}

// Response is the provider's answer.
type Response struct {
	Text         string
	Model        string // as reported by the provider
	InputTokens  int64
	OutputTokens int64
}

// Provider sends a request to a model.
type Provider interface {
	Name() string
	Model() string
	Complete(ctx context.Context, req Request) (Response, error)
}

// Errors. A transient error may succeed when retried.
var (
	ErrTransient = errors.New("transient provider error")
	ErrRefused   = errors.New("the model declined the request")
	ErrTruncated = errors.New("the answer hit the output limit")
)

// StatusError is a non-2xx answer from a provider.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("provider answered %d: %s", e.Status, e.Body)
}

// Retryable reports whether the status is worth retrying.
func Retryable(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusConflict || status == http.StatusTooManyRequests || status >= 500
}

// Usage is recorded for every attempt, also failed ones, so budgets see
// what was spent.
type Usage struct {
	Model        string
	InputTokens  int64
	OutputTokens int64
	Duration     time.Duration
	Err          error
}

// Client wraps a provider with a per-request timeout and bounded retries
// with backoff.
type Client struct {
	Provider   Provider
	Timeout    time.Duration
	MaxRetries int
	MaxTokens  int
	// Backoff before retry n (1-based); nil for 1s, 2s, 4s, ...
	Backoff func(n int) time.Duration
	// Prices in cents per million tokens.
	PriceInput, PriceOutput int64
}

// NewClient builds a client from the configuration; nil when no
// provider is configured.
func NewClient(c config.AI, httpClient *http.Client) (*Client, error) {
	var p Provider
	switch c.Provider {
	case config.AIProviderOpenAI:
		if c.Model == "" {
			return nil, nil
		}
		p = NewOpenAI(c.BaseURL, c.APIKey, c.Model, httpClient)
	case config.AIProviderAnthropic:
		if c.APIKey == "" {
			return nil, nil
		}
		p = NewAnthropic(c.BaseURL, c.APIKey, c.Model, httpClient)
	default:
		return nil, fmt.Errorf("unknown AI provider %q", c.Provider)
	}
	return &Client{Provider: p, Timeout: c.Timeout, MaxRetries: c.MaxRetries, MaxTokens: c.MaxOutputTokens,
		PriceInput: int64(c.PriceInputCents), PriceOutput: int64(c.PriceOutputCents)}, nil
}

// Cost returns the cost in millionths of a cent.
func (c *Client) Cost(in, out int64) int64 { return in*c.PriceInput + out*c.PriceOutput }

// Complete sends the request, retrying transient failures. record is
// called for every attempt.
func (c *Client) Complete(ctx context.Context, req Request, record func(Usage)) (Response, error) {
	if req.MaxTokens == 0 {
		req.MaxTokens = c.MaxTokens
	}
	var err error
	for attempt := 0; attempt <= c.MaxRetries; attempt++ {
		if attempt > 0 {
			wait := time.Duration(1<<(attempt-1)) * time.Second
			if c.Backoff != nil {
				wait = c.Backoff(attempt)
			}
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return Response{}, ctx.Err()
			case <-t.C:
			}
		}
		var res Response
		start := time.Now()
		res, err = c.once(ctx, req)
		record(Usage{Model: firstNonEmpty(res.Model, c.Provider.Model()), InputTokens: res.InputTokens, OutputTokens: res.OutputTokens,
			Duration: time.Since(start), Err: err})
		if err == nil {
			return res, nil
		}
		if !errors.Is(err, ErrTransient) || ctx.Err() != nil {
			return Response{}, err
		}
	}
	return Response{}, err
}

func (c *Client) once(ctx context.Context, req Request) (Response, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	res, err := c.Provider.Complete(ctx, req)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) && !errors.Is(err, ErrTransient) {
		err = fmt.Errorf("%w: timeout after %s", ErrTransient, c.Timeout)
	}
	return res, err
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// transientStatus wraps a status error as transient when retrying makes
// sense.
func transientStatus(status int, body []byte) error {
	if len(body) > 300 {
		body = body[:300]
	}
	se := &StatusError{Status: status, Body: string(body)}
	if Retryable(status) {
		return fmt.Errorf("%w: %w", ErrTransient, se)
	}
	return se
}
