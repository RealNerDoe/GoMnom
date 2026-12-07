// SPDX-License-Identifier: MPL-2.0

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RealNerDoe/GoMnom/internal/household"
	"github.com/RealNerDoe/GoMnom/internal/quantity"
)

var req = Request{System: "rules", SchemaName: "recipe_generate", Schema: json.RawMessage(`{"type":"object"}`), MaxTokens: 1000,
	Messages: []Message{{Role: "user", Text: "job"}, {Role: "assistant", Text: "{}"}, {Role: "user", Text: "fix it"}}}

func TestOpenAIAdapter(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("request %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = io.WriteString(w, `{"model":"llama3.3","choices":[{"message":{"content":"{\"ok\":true}"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":12,"completion_tokens":3}}`)
	}))
	defer srv.Close()
	res, err := NewOpenAI(srv.URL+"/v1", "k", "llama3.3", nil).Complete(context.Background(), req)
	if err != nil || res.Text != `{"ok":true}` || res.InputTokens != 12 || res.OutputTokens != 3 || res.Model != "llama3.3" {
		t.Fatalf("%v %+v", err, res)
	}
	msgs := got["messages"].([]any)
	if len(msgs) != 4 || msgs[0].(map[string]any)["role"] != "system" || msgs[2].(map[string]any)["role"] != "assistant" {
		t.Fatalf("messages: %v", msgs)
	}
	format := got["response_format"].(map[string]any)
	if format["type"] != "json_schema" || format["json_schema"].(map[string]any)["name"] != "recipe_generate" {
		t.Fatalf("format: %v", format)
	}
}

func TestOpenAIStopReasons(t *testing.T) {
	for body, want := range map[string]error{
		`{"choices":[{"message":{"content":"x"},"finish_reason":"length"}]}`:        ErrTruncated,
		`{"choices":[{"message":{"refusal":"no"},"finish_reason":"stop"}]}`:         ErrRefused,
		`{"choices":[{"message":{"content":""},"finish_reason":"content_filter"}]}`: ErrRefused,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) }))
		_, err := NewOpenAI(srv.URL, "", "m", nil).Complete(context.Background(), req)
		srv.Close()
		if !errors.Is(err, want) {
			t.Errorf("%s: %v", body, err)
		}
	}
}

func TestClientRetriesTransientErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		}
	}))
	defer srv.Close()
	c := &Client{Provider: NewOpenAI(srv.URL, "", "m", nil), Timeout: time.Second, MaxRetries: 2, Backoff: func(int) time.Duration { return 0 }}
	var usage []Usage
	if _, err := c.Complete(context.Background(), req, func(u Usage) { usage = append(usage, u) }); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || len(usage) != 3 || usage[0].Err == nil || usage[2].Err != nil {
		t.Fatalf("%d calls, usage %+v", calls.Load(), usage)
	}

	// A client error is not retried.
	calls.Store(0)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer bad.Close()
	c.Provider = NewOpenAI(bad.URL, "", "m", nil)
	var se *StatusError
	if _, err := c.Complete(context.Background(), req, func(Usage) {}); !errors.As(err, &se) || se.Status != 400 || calls.Load() != 1 {
		t.Fatalf("400: %v after %d calls", err, calls.Load())
	}
}

func TestClientTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer srv.Close()
	c := &Client{Provider: NewOpenAI(srv.URL, "", "m", nil), Timeout: 50 * time.Millisecond}
	if _, err := c.Complete(context.Background(), req, func(Usage) {}); !errors.Is(err, ErrTransient) {
		t.Fatalf("timeout: %v", err)
	}
}

func TestAnthropicAdapter(t *testing.T) {
	var got map[string]any
	var beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if key := apiKey(r); key != "sk-test" {
			t.Errorf("api key %q", key)
		}
		beta = r.Header.Get("Anthropic-Beta")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5",
			"content":[{"type":"text","text":"{\"recipes\":[]}"}],"stop_reason":"end_turn",
			"usage":{"input_tokens":120,"output_tokens":30}}`)
	}))
	defer srv.Close()
	res, err := NewAnthropic(srv.URL, "sk-test", "claude-opus-5-5", nil).Complete(context.Background(), req)
	if err != nil || res.Text != `{"recipes":[]}` || res.InputTokens != 120 || res.OutputTokens != 30 {
		t.Fatalf("%v %+v", err, res)
	}
	if got["model"] != "claude-opus-5-5" || got["fallbacks"] != "default" || !strings.Contains(beta, "server-side-fallback") {
		t.Fatalf("request: model %v fallbacks %v beta %q", got["model"], got["fallbacks"], beta)
	}
	format := got["output_config"].(map[string]any)["format"].(map[string]any)
	if format["type"] != "json_schema" || len(got["messages"].([]any)) != 3 {
		t.Fatalf("format %v", format)
	}
}

func TestAnthropicRefusalAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if apiKey(r) == "overloaded" {
			w.WriteHeader(529)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],
			"stop_reason":"refusal","usage":{"input_tokens":5,"output_tokens":0}}`)
	}))
	defer srv.Close()
	if _, err := NewAnthropic(srv.URL, "k", "claude-sonnet-4-6", nil).Complete(context.Background(), req); !errors.Is(err, ErrRefused) {
		t.Fatalf("refusal: %v", err)
	}
	if _, err := NewAnthropic(srv.URL, "overloaded", "claude-sonnet-4-6", nil).Complete(context.Background(), req); !errors.Is(err, ErrTransient) {
		t.Fatalf("529: %v", err)
	}
}

// apiKey reads the key the SDK sends (x-api-key or a bearer header).
func apiKey(r *http.Request) string {
	if k := r.Header.Get("X-Api-Key"); k != "" {
		return k
	}
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// The schemas list the same units and devices as the core.
func TestSchemasMatchTheCore(t *testing.T) {
	raw, ok := Schema("recipe.generate")
	if !ok {
		t.Fatal("missing schema")
	}
	var s struct {
		Properties struct {
			Recipes struct {
				Items struct {
					Properties struct {
						Recipe struct {
							Properties struct {
								Devices     struct{ Items struct{ Enum []string } }
								Ingredients struct {
									Items struct {
										Properties struct{ Unit struct{ Enum []string } }
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	r := s.Properties.Recipes.Items.Properties.Recipe.Properties
	if !slices.Equal(r.Devices.Items.Enum, household.Devices) {
		t.Errorf("devices %v, want %v", r.Devices.Items.Enum, household.Devices)
	}
	units := r.Ingredients.Items.Properties.Unit.Enum
	for _, u := range units {
		if !quantity.Unit(u).Valid() {
			t.Errorf("unknown unit %q", u)
		}
	}
	for _, kind := range []string{"recipe.generate", "mealplan.suggest_order", "ingredient.suggest_mapping"} {
		if raw, ok := Schema(kind); !ok || !json.Valid(raw) {
			t.Errorf("schema %s", kind)
		}
	}
}
