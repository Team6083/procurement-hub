package lookup

import (
	"context"
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Failure reasons of procurement_hub_lookup_failures_total. The set is fixed:
// errors outside the provider contract count as ReasonUpstreamError, and no
// query, URL or provider text ever becomes a label.
const (
	ReasonUpstreamError = "upstream_error"
	ReasonTimeout       = "timeout"
	ReasonRateLimited   = "rate_limited"
)

// durationBuckets are the default buckets plus 15 s and 30 s, so lookups that
// run into LOOKUP_TIMEOUT (default 10 s) do not all land in +Inf.
var durationBuckets = append(append([]float64{}, prometheus.DefBuckets...), 15, 30)

// Metrics are the product lookup metrics.
type Metrics struct {
	duration prometheus.Histogram
	failures *prometheus.CounterVec
}

// NewMetrics registers the lookup metrics on reg.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		duration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "procurement_hub_lookup_duration_seconds",
			Help:    "Duration of completed product lookups through the provider (found, not found or failed).",
			Buckets: durationBuckets,
		}),
		failures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "procurement_hub_lookup_failures_total",
			Help: "Failed product lookups by reason (upstream_error, timeout, rate_limited); not found is not a failure.",
		}, []string{"reason"}),
	}
	// Export every reason from the start so rate() works before the first failure.
	for _, r := range []string{ReasonUpstreamError, ReasonTimeout, ReasonRateLimited} {
		m.failures.WithLabelValues(r)
	}
	reg.MustRegister(m.duration, m.failures)
	return m
}

// Instrument wraps p so every lookup is measured on m. A nil m returns p as is.
func Instrument(p ProductLookupProvider, m *Metrics) ProductLookupProvider {
	if p == nil || m == nil {
		return p
	}
	return &instrumented{p: p, m: m}
}

type instrumented struct {
	p ProductLookupProvider
	m *Metrics
}

func (i *instrumented) Lookup(ctx context.Context, query string) (*LookupResult, error) {
	start := time.Now()
	res, err := i.p.Lookup(ctx, query)
	reason := failureReason(err)
	// A lookup that failed because the caller went away (client disconnect)
	// says nothing about the provider: it is neither timed nor counted.
	if reason != "" && ctx.Err() != nil {
		return res, err
	}
	i.m.duration.Observe(time.Since(start).Seconds())
	if reason != "" {
		i.m.failures.WithLabelValues(reason).Inc()
	}
	return res, err
}

// failureReason maps a provider error to a failure reason; "" means success
// or not found.
func failureReason(err error) string {
	switch {
	case err == nil, errors.Is(err, ErrNotFound):
		return ""
	case errors.Is(err, ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return ReasonTimeout
	case errors.Is(err, ErrRateLimited):
		return ReasonRateLimited
	default:
		return ReasonUpstreamError
	}
}
