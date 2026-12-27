package lookup

import (
	"bytes"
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

	"github.com/shopspring/decimal"

	"github.com/team6083/procurement-hub/server/internal/domain"
)

// Partfinder calls part-finder's GET /api/v1/lookup.
type Partfinder struct {
	BaseURL         string
	DefaultCurrency string // used when the response has no currency
	Timeout         time.Duration
	Client          *http.Client // optional
}

// partfinderResponse and partfinderItem are the ONLY place that knows
// part-finder's response shape (its api/openapi.yaml). Unknown fields are
// ignored.
type partfinderResponse struct {
	Items []partfinderItem `json:"items"`
}

// partfinderItem is one result. "price" is a decimal string, empty when
// unknown; a JSON number is accepted too. "currency" is an optional ISO 4217
// code that part-finder does not send today.
type partfinderItem struct {
	Status    string          `json:"status"`
	Name      string          `json:"name"`
	SKU       string          `json:"sku"`
	URL       string          `json:"url"`
	InStock   *bool           `json:"inStock"`
	Price     json.RawMessage `json:"price"`
	Currency  string          `json:"currency"`
	FetchedAt *time.Time      `json:"fetchedAt"`
	Stale     bool            `json:"stale"`

	// OldInStock is the name in the bare array that part-finder answered with
	// before its response had "items".
	OldInStock *bool `json:"in_stock"`
}

// parsePartfinder returns the items of a 2xx body: {"items": [...]}, or the
// bare array of older part-finder versions.
func parsePartfinder(body []byte) ([]partfinderItem, error) {
	if bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
		var items []partfinderItem
		err := json.Unmarshal(body, &items)
		return items, err
	}
	var resp partfinderResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if resp.Items == nil { // another shape must not pass as an empty product
		return nil, errors.New(`no "items" in the response`)
	}
	return resp.Items, nil
}

// vendor is the lowercase host of the product URL; part-finder reports no store name.
func (p partfinderItem) vendor() string {
	if u, err := url.Parse(p.URL); err == nil {
		return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	}
	return ""
}

// toResult leaves the unit price empty when the price is missing or unusable:
// the rest of the product is still worth returning.
func (p partfinderItem) toResult(ctx context.Context, defaultCurrency string) *LookupResult {
	inStock := p.InStock
	if inStock == nil {
		inStock = p.OldInStock
	}
	res := &LookupResult{Name: p.Name, Vendor: p.vendor(), SKU: p.SKU, URL: p.URL, InStock: inStock, FetchedAt: p.FetchedAt, Stale: p.Stale}
	raw := strings.Trim(strings.TrimSpace(string(p.Price)), `"`)
	if raw == "" || raw == "null" {
		return res
	}
	amt, err := decimal.NewFromString(raw)
	if err != nil || amt.IsNegative() {
		slog.WarnContext(ctx, "part-finder lookup: unusable price", "price", truncate(raw, 100))
		return res
	}
	cur := strings.ToUpper(strings.TrimSpace(p.Currency))
	if cur == "" {
		cur = defaultCurrency
	}
	res.UnitPrice = &domain.Money{Amount: domain.Decimal{Decimal: amt}, Currency: cur}
	return res
}

func (p *Partfinder) Lookup(ctx context.Context, query string) (*LookupResult, error) {
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	u := strings.TrimRight(p.BaseURL, "/") + "/api/v1/lookup?q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	req.Header.Set("Accept", "application/json")
	client := p.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, ErrTimeout
		}
		return nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, ErrTimeout
		}
		return nil, fmt.Errorf("%w: reading body: %w", ErrUpstream, err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusBadRequest:
		// 400 is input that no supported store handles (or that is too long).
		return nil, ErrNotFound
	case resp.StatusCode == http.StatusGatewayTimeout:
		slog.WarnContext(ctx, "part-finder lookup failed", "status", resp.StatusCode, "body", truncate(string(body), 500))
		return nil, ErrTimeout
	case resp.StatusCode == http.StatusTooManyRequests:
		slog.WarnContext(ctx, "part-finder lookup failed", "status", resp.StatusCode, "body", truncate(string(body), 500))
		return nil, fmt.Errorf("%w: status %d", ErrRateLimited, resp.StatusCode)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		// The upstream body goes to the log only.
		slog.WarnContext(ctx, "part-finder lookup failed", "status", resp.StatusCode, "body", truncate(string(body), 500))
		return nil, fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}
	items, err := parsePartfinder(body)
	if err != nil {
		slog.WarnContext(ctx, "part-finder lookup: bad response", "error", err, "body", truncate(string(body), 500))
		return nil, fmt.Errorf("%w: unexpected response body", ErrUpstream)
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	switch items[0].Status {
	case "ok":
		return items[0].toResult(ctx, p.DefaultCurrency), nil
	case "": // always sent, so this is not an item
		slog.WarnContext(ctx, "part-finder lookup: item without a status", "body", truncate(string(body), 500))
		return nil, fmt.Errorf("%w: unexpected response body", ErrUpstream)
	default: // failures in the bare array of older versions
		return nil, ErrNotFound
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
