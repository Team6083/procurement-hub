package partbook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// pageLimit is the page size asked of partbook (its maximum).
const pageLimit = 200

// HTTPClient calls the partbook API (base path /api/v1) with a service
// account token.
type HTTPClient struct {
	BaseURL string // root URL of partbook, without /api/v1
	Tokens  *TokenSource
	Timeout time.Duration
	HTTP    *http.Client // optional
}

// companyJSON is the ONLY place that knows partbook's company shape.
type companyJSON struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Website         *string  `json:"website"`
	IsSupplier      bool     `json:"isSupplier"`
	IsManufacturer  bool     `json:"isManufacturer"`
	Aliases         []string `json:"aliases"`
	DefaultCurrency *string  `json:"defaultCurrency"`
}

func (c companyJSON) company() Company {
	out := Company{ID: c.ID, Name: c.Name, IsSupplier: c.IsSupplier, IsManufacturer: c.IsManufacturer, Aliases: c.Aliases}
	if out.Aliases == nil {
		out.Aliases = []string{}
	}
	if c.DefaultCurrency != nil {
		out.DefaultCurrency = *c.DefaultCurrency
	}
	if c.Website != nil {
		out.Website = *c.Website
	}
	return out
}

func (c *HTTPClient) ListSuppliers(ctx context.Context, q, cursor string) (*CompanyPage, error) {
	v := url.Values{"isSupplier": {"true"}, "limit": {fmt.Sprint(pageLimit)}}
	if q != "" {
		v.Set("q", q)
	}
	if cursor != "" {
		v.Set("cursor", cursor)
	}
	var out struct {
		Items      []companyJSON `json:"items"`
		NextCursor *string       `json:"nextCursor"`
	}
	if err := c.get(ctx, "/companies?"+v.Encode(), &out); err != nil {
		return nil, err
	}
	page := &CompanyPage{Items: make([]Company, 0, len(out.Items))}
	for _, it := range out.Items {
		page.Items = append(page.Items, it.company())
	}
	if out.NextCursor != nil {
		page.NextCursor = *out.NextCursor
	}
	return page, nil
}

func (c *HTTPClient) GetCompany(ctx context.Context, id string) (*Company, error) {
	var out companyJSON
	if err := c.get(ctx, "/companies/"+url.PathEscape(id), &out); err != nil {
		return nil, err
	}
	co := out.company()
	return &co, nil
}

func (c *HTTPClient) get(ctx context.Context, path string, out any) error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	token, err := c.Tokens.Token(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+"/api/v1"+path, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return ErrTimeout
		}
		return fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return ErrTimeout
		}
		return fmt.Errorf("%w: reading body: %w", ErrUpstream, err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		// The upstream body goes to the log only.
		slog.WarnContext(ctx, "partbook request failed", "status", resp.StatusCode, "body", truncate(string(body), 500))
		return fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: invalid JSON", ErrUpstream)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
