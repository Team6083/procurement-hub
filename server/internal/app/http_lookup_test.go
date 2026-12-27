package app

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPLookup(t *testing.T) {
	pf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("q") {
		case "WCP-1":
			_, _ = w.Write([]byte(`{"items":[{"status":"ok","name":"Motor","sku":"WCP-1","url":"https://www.wcp.example/y","inStock":true,"price":"12.345","fetchedAt":"2026-12-27T01:02:03Z","stale":true}]}`))
		case "UNKNOWN-STORE":
			_, _ = w.Write([]byte(`{"items":[{"status":"ok","name":"Gadget","sku":"G-1","url":"https://corner.example/g-1","inStock":null,"price":"","fetchedAt":null,"stale":false}]}`))
		case "RATE-LIMITED":
			w.WriteHeader(http.StatusTooManyRequests)
		case "BROKEN":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(pf.Close)

	w := setupWith(t, map[string]string{"LOOKUP_PROVIDER": "partfinder", "PARTFINDER_URL": pf.URL})
	buyer := w.userWithRoles(t, "buyer", false, []string{"purchaser"})
	vendor := w.do(t, call{token: buyer, method: "POST", path: "/api/v1/vendors",
		body: map[string]any{"name": "WCP", "aliases": []string{"WCP.example"}, "defaultCurrency": "USD"}}).expect(201)

	// Matched through an alias, case-insensitively; the price is rounded to the currency's minor unit.
	got := w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/lookup?q=WCP-1"}).expect(200)
	if got.String("vendorId") != vendor.String("id") || got.String("vendorName") != "WCP" || got.String("name") != "Motor" ||
		got.String("unitPrice", "amount") != "12.35" || got.String("unitPrice", "currency") != "USD" ||
		got.String("fetchedAt") != "2026-12-27T01:02:03Z" || got.JSON()["stale"] != true {
		t.Errorf("matched lookup: %s", got.Body)
	}
	// An unknown store keeps its host as the name and has no vendorId.
	got = w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/lookup?q=UNKNOWN-STORE"}).expect(200)
	if got.JSON()["vendorId"] != nil || got.String("vendorName") != "corner.example" || got.JSON()["fetchedAt"] != nil || got.JSON()["stale"] != false {
		t.Errorf("unmatched lookup: %s", got.Body)
	}
	w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/lookup?q=nothing"}).expect(404, "lookup_not_found")
	// A provider 429 is an upstream failure to the client, exactly like a 500.
	limited := w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/lookup?q=RATE-LIMITED"}).expect(503, "upstream_unavailable")
	broken := w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/lookup?q=BROKEN"}).expect(503, "upstream_unavailable")
	if !bytes.Equal(limited.Body, broken.Body) {
		t.Errorf("provider 429 body %s differs from provider 500 body %s", limited.Body, broken.Body)
	}
	w.do(t, call{token: w.mem, method: "GET", path: "/api/v1/lookup", skipRequestValidation: true}).expect(400, "invalid_request")

	off := setup(t)
	off.do(t, call{token: off.mem, method: "GET", path: "/api/v1/lookup?q=x"}).expect(503, "lookup_disabled")
}
