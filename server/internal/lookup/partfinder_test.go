package lookup

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func serve(t *testing.T, status int, body string, delay time.Duration) *Partfinder {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/lookup" || r.URL.Query().Get("q") != "ABC 1" {
			t.Errorf("unexpected request %s", r.URL)
		}
		time.Sleep(delay)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &Partfinder{BaseURL: srv.URL, DefaultCurrency: "USD", Timeout: 200 * time.Millisecond}
}

func TestPartfinder(t *testing.T) {
	ctx := context.Background()

	r, err := serve(t, 200, `{"items":[{"query":"ABC 1","status":"ok","name":"Motor","sku":"M-1","price":"12.50","inStock":true,"stockStatus":"in_stock","source":"shopify_storefront","url":"https://WWW.Store.example/products/m-1","fetchedAt":"2026-12-27T01:02:03Z","stale":true,"error":null},{"status":"ok","name":"Other variant"}]}`, 0).Lookup(ctx, "ABC 1")
	if err != nil || r.Name != "Motor" || r.Vendor != "store.example" || r.SKU != "M-1" || r.URL != "https://WWW.Store.example/products/m-1" || r.InStock == nil || !*r.InStock {
		t.Fatalf("found: %+v %v", r, err)
	}
	if r.UnitPrice.Amount.String() != "12.5" || r.UnitPrice.Currency != "USD" {
		t.Errorf("price + default currency: %+v", r.UnitPrice)
	}
	if !r.Stale || r.FetchedAt == nil || !r.FetchedAt.Equal(time.Date(2026, 12, 27, 1, 2, 3, 0, time.UTC)) {
		t.Errorf("stale answer: stale %v, fetched at %v", r.Stale, r.FetchedAt)
	}

	r, err = serve(t, 200, `{"items":[{"status":"ok","name":"M","price":"","inStock":null,"fetchedAt":null,"stale":false}]}`, 0).Lookup(ctx, "ABC 1")
	if err != nil || r.UnitPrice != nil || r.InStock != nil || r.FetchedAt != nil || r.Stale {
		t.Errorf("unknown values: %+v %v", r, err)
	}
	if _, err := serve(t, 200, `{"items":[]}`, 0).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no items: %v", err)
	}
	if _, err := serve(t, 200, `{"results":[]}`, 0).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrUpstream) {
		t.Errorf("unknown shape: %v", err)
	}
	if _, err := serve(t, 200, `{"items":[{"title":"Motor"}]}`, 0).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrUpstream) {
		t.Errorf("item without a status: %v", err)
	}
	for _, price := range []string{"None", "1,299.00", "-1"} {
		r, err = serve(t, 200, `{"items":[{"status":"ok","name":"M","sku":"M-1","price":"`+price+`"}]}`, 0).Lookup(ctx, "ABC 1")
		if err != nil || r.Name != "M" || r.SKU != "M-1" || r.UnitPrice != nil {
			t.Errorf("unusable price %q: %+v %v", price, r, err)
		}
	}

	// The bare array of older part-finder versions.
	r, err = serve(t, 200, `[{"status":"ok","name":"Encoder","sku":"E-1","price":"47.00","in_stock":true,"url":"https://www.store.example/products/e-1","error":""}]`, 0).Lookup(ctx, "ABC 1")
	if err != nil || r.Name != "Encoder" || r.Vendor != "store.example" || r.InStock == nil || !*r.InStock || r.UnitPrice.Amount.String() != "47" {
		t.Errorf("array response: %+v %v", r, err)
	}
	if _, err := serve(t, 200, `[{"status":"error","error":"not found"}]`, 0).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("status not ok: %v", err)
	}

	if _, err := serve(t, 400, `{"error":{"code":"invalid_request"}}`, 0).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("400: %v", err)
	}
	if _, err := serve(t, 504, `{"error":{"code":"upstream_timeout"}}`, 0).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrTimeout) {
		t.Errorf("504: %v", err)
	}
	if _, err := serve(t, 404, `{}`, 0).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("404: %v", err)
	}
	if _, err := serve(t, 500, `boom`, 0).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrUpstream) {
		t.Errorf("500: %v", err)
	}
	if _, err := serve(t, 429, `slow down`, 0).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrRateLimited) || !errors.Is(err, ErrUpstream) {
		t.Errorf("429 is rate limited and still an upstream error: %v", err)
	}
	if _, err := serve(t, 200, `{}`, time.Second).Lookup(ctx, "ABC 1"); !errors.Is(err, ErrTimeout) {
		t.Errorf("timeout: %v", err)
	}
}
