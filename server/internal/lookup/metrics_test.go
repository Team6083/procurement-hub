package lookup

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

type fakeProvider struct{ err error }

func (f fakeProvider) Lookup(context.Context, string) (*LookupResult, error) {
	return &LookupResult{}, f.err
}

// lookupCounts returns the duration histogram's sample count and the failures by reason.
func lookupCounts(t *testing.T, reg *prometheus.Registry, m *Metrics) (uint64, map[string]float64) {
	t.Helper()
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var n uint64
	for _, mf := range mfs {
		if mf.GetName() == "procurement_hub_lookup_duration_seconds" {
			n = mf.GetMetric()[0].GetHistogram().GetSampleCount()
		}
	}
	failures := map[string]float64{}
	for _, r := range []string{ReasonUpstreamError, ReasonTimeout, ReasonRateLimited} {
		failures[r] = testutil.ToFloat64(m.failures.WithLabelValues(r))
	}
	return n, failures
}

func TestInstrumentedLookup(t *testing.T) {
	cases := []struct {
		name     string
		provider func(t *testing.T) ProductLookupProvider
		reason   string // "" means no failure
	}{
		{"success", func(t *testing.T) ProductLookupProvider {
			return serve(t, 200, `{"items":[{"status":"ok","name":"Motor"}]}`, 0)
		}, ""},
		{"not found", func(t *testing.T) ProductLookupProvider { return serve(t, 404, `{}`, 0) }, ""},
		{"unsupported input", func(t *testing.T) ProductLookupProvider { return serve(t, 400, `{}`, 0) }, ""},
		{"store timeout", func(t *testing.T) ProductLookupProvider { return serve(t, 504, `{}`, 0) }, ReasonTimeout},
		{"provider error", func(t *testing.T) ProductLookupProvider { return serve(t, 500, `boom`, 0) }, ReasonUpstreamError},
		{"bad JSON", func(t *testing.T) ProductLookupProvider { return serve(t, 200, `<html>`, 0) }, ReasonUpstreamError},
		{"rate limited", func(t *testing.T) ProductLookupProvider { return serve(t, 429, `slow down`, 0) }, ReasonRateLimited},
		{"timeout", func(t *testing.T) ProductLookupProvider { return serve(t, 200, `{}`, time.Second) }, ReasonTimeout},
		{"unknown error", func(*testing.T) ProductLookupProvider { return fakeProvider{err: errors.New("secret query text")} }, ReasonUpstreamError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := prometheus.NewRegistry()
			m := NewMetrics(reg)
			_, _ = Instrument(tc.provider(t), m).Lookup(context.Background(), "ABC 1")

			n, failures := lookupCounts(t, reg, m)
			if n != 1 {
				t.Errorf("duration samples = %d, want 1", n)
			}
			for r, v := range failures {
				want := 0.0
				if r == tc.reason {
					want = 1
				}
				if v != want {
					t.Errorf("failures{reason=%q} = %v, want %v", r, v, want)
				}
			}
			if c := testutil.CollectAndCount(m.failures); c != 3 {
				t.Errorf("failure series = %d, want the 3 fixed reasons", c)
			}
		})
	}
}

// A lookup abandoned by the caller (client disconnect) is not a provider failure.
func TestInstrumentedLookupCallerCancelled(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)
	p := serve(t, 200, `{}`, time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if _, err := Instrument(p, m).Lookup(ctx, "ABC 1"); err == nil {
		t.Fatal("cancelled lookup succeeded")
	}
	n, failures := lookupCounts(t, reg, m)
	if n != 0 {
		t.Errorf("duration samples = %d, want 0", n)
	}
	for r, v := range failures {
		if v != 0 {
			t.Errorf("failures{reason=%q} = %v, want 0", r, v)
		}
	}
}

func TestInstrumentNil(t *testing.T) {
	if Instrument(nil, NewMetrics(prometheus.NewRegistry())) != nil {
		t.Error("nil provider must stay nil (lookup disabled)")
	}
	p := fakeProvider{}
	if Instrument(p, nil) != ProductLookupProvider(p) {
		t.Error("nil metrics must return the provider unchanged")
	}
}
