package partbook

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// newServer serves a token endpoint and a minimal partbook API.
func newServer(t *testing.T, tokens *atomic.Int32) (*httptest.Server, *HTTPClient) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		tokens.Add(1)
		if u, p, ok := r.BasicAuth(); !ok || u != "id" || p != "secret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":300}`))
	})
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"token_endpoint":"http://` + r.Host + `/token"}`))
	})
	api := func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/companies":
			if r.URL.Query().Get("isSupplier") != "true" {
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			if r.URL.Query().Get("cursor") == "c2" {
				_, _ = w.Write([]byte(`{"items":[{"id":"2","name":"B","website":null,"isSupplier":true,"isManufacturer":false,"aliases":[],"defaultCurrency":null}],"nextCursor":null}`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"id":"1","name":"A","website":"https://a.example.org","isSupplier":true,"isManufacturer":true,"aliases":["Alpha"],"defaultCurrency":"USD"}],"nextCursor":"c2"}`))
		case "/api/v1/companies/1":
			_, _ = w.Write([]byte(`{"id":"1","name":"A","website":"https://a.example.org","isSupplier":true,"isManufacturer":true}`))
		case "/api/v1/companies/boom":
			http.Error(w, "x", http.StatusInternalServerError)
		default:
			http.Error(w, "nf", http.StatusNotFound)
		}
	}
	mux.HandleFunc("/api/v1/", api)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &HTTPClient{BaseURL: srv.URL, Tokens: &TokenSource{TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "secret"}}
}

func TestHTTPClient(t *testing.T) {
	var tokens atomic.Int32
	_, c := newServer(t, &tokens)
	ctx := context.Background()

	p, err := c.ListSuppliers(ctx, "", "")
	if err != nil || len(p.Items) != 1 || p.NextCursor != "c2" || p.Items[0].Website != "https://a.example.org" ||
		len(p.Items[0].Aliases) != 1 || p.Items[0].Aliases[0] != "Alpha" || p.Items[0].DefaultCurrency != "USD" {
		t.Fatalf("page 1: %+v %v", p, err)
	}
	p, err = c.ListSuppliers(ctx, "", p.NextCursor)
	if err != nil || len(p.Items) != 1 || p.NextCursor != "" || p.Items[0].Website != "" ||
		p.Items[0].Aliases == nil || p.Items[0].DefaultCurrency != "" {
		t.Fatalf("page 2: %+v %v", p, err)
	}
	if co, err := c.GetCompany(ctx, "1"); err != nil || co.Name != "A" {
		t.Fatalf("get: %+v %v", co, err)
	}
	if _, err := c.GetCompany(ctx, "9"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if _, err := c.GetCompany(ctx, "boom"); !errors.Is(err, ErrUpstream) {
		t.Fatalf("want ErrUpstream, got %v", err)
	}
	if n := tokens.Load(); n != 1 {
		t.Fatalf("token was fetched %d times, want 1 (cached)", n)
	}
}

func TestTokenDiscoveryAndRefresh(t *testing.T) {
	var tokens atomic.Int32
	srv, _ := newServer(t, &tokens)
	s := &TokenSource{Issuer: srv.URL, ClientID: "id", ClientSecret: "secret"}
	if tok, err := s.Token(context.Background()); err != nil || tok != "tok" {
		t.Fatalf("token: %q %v", tok, err)
	}
	// Within the refresh margin of expiry a new token is requested.
	s.expires = s.expires.Add(-290 * 1e9)
	if _, err := s.Token(context.Background()); err != nil || tokens.Load() != 2 {
		t.Fatalf("refresh: %v, fetched %d", err, tokens.Load())
	}
	bad := &TokenSource{TokenURL: srv.URL + "/token", ClientID: "id", ClientSecret: "wrong"}
	if _, err := bad.Token(context.Background()); !errors.Is(err, ErrUpstream) {
		t.Fatalf("want ErrUpstream, got %v", err)
	}
}

func TestFake(t *testing.T) {
	f := &Fake{PageSize: 1, Companies: []Company{{ID: "1", Name: "Alpha", IsSupplier: true}, {ID: "2", Name: "Beta", IsSupplier: true}, {ID: "3", Name: "Gamma"}}}
	p, _ := f.ListSuppliers(context.Background(), "", "")
	if len(p.Items) != 1 || p.NextCursor != "1" {
		t.Fatalf("%+v", p)
	}
	p, _ = f.ListSuppliers(context.Background(), "", p.NextCursor)
	if len(p.Items) != 1 || p.NextCursor != "" || p.Items[0].ID != "2" {
		t.Fatalf("%+v", p)
	}
	if _, err := f.GetCompany(context.Background(), "x"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
