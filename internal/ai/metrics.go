// SPDX-License-Identifier: MPL-2.0

package ai

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Metrics counts jobs, provider requests, tokens and cost. The zero
// value is not usable; nil is (no-op).
type Metrics struct {
	jobs     *prometheus.CounterVec
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	tokens   *prometheus.CounterVec
	cost     *prometheus.CounterVec
}

// NewMetrics creates unregistered collectors.
func NewMetrics() *Metrics {
	return &Metrics{
		jobs: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gomnom_ai_jobs_total",
			Help: "AI job events by kind and outcome (queued, completed, rejected, failed, expired, late)."}, []string{"kind", "outcome"}),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gomnom_ai_provider_requests_total",
			Help: "Requests to direct AI providers by outcome."}, []string{"provider", "model", "outcome"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "gomnom_ai_provider_request_seconds",
			Help: "Duration of requests to direct AI providers.", Buckets: []float64{1, 2, 5, 10, 20, 40, 60, 90, 120, 180}}, []string{"provider"}),
		tokens: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gomnom_ai_tokens_total",
			Help: "Tokens used at direct AI providers."}, []string{"provider", "model", "direction"}),
		cost: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "gomnom_ai_cost_cents_total",
			Help: "Estimated cost of direct AI provider usage in cents, from the configured prices."}, []string{"provider", "model"}),
	}
}

// Collectors returns the collectors for registration.
func (m *Metrics) Collectors() []prometheus.Collector {
	return []prometheus.Collector{m.jobs, m.requests, m.duration, m.tokens, m.cost}
}

// Job counts a job event.
func (m *Metrics) Job(kind, outcome string) {
	if m != nil {
		m.jobs.WithLabelValues(kind, outcome).Inc()
	}
}

// Request records one provider call.
func (m *Metrics) Request(provider, model, outcome string, d time.Duration, in, out, costMicrocents int64) {
	if m == nil {
		return
	}
	m.requests.WithLabelValues(provider, model, outcome).Inc()
	m.duration.WithLabelValues(provider).Observe(d.Seconds())
	m.tokens.WithLabelValues(provider, model, "input").Add(float64(in))
	m.tokens.WithLabelValues(provider, model, "output").Add(float64(out))
	m.cost.WithLabelValues(provider, model).Add(float64(costMicrocents) / 1e6)
}
