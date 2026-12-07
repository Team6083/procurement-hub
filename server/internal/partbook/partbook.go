// Package partbook is a client for the partbook API, which holds the master
// data of companies. procurement-hub reads supplier companies from it with a
// service account; see docs/configuration.md for the settings.
package partbook

import (
	"context"
	"errors"
	"strings"
	"sync"
)

// Errors a Client returns. Anything else is treated as an upstream failure.
var (
	// ErrNotFound means partbook has no such company.
	ErrNotFound = errors.New("partbook: not found")
	// ErrTimeout means partbook did not answer within the configured timeout.
	ErrTimeout = errors.New("partbook: timeout")
	// ErrUpstream means partbook failed, refused the request or could not be
	// reached (a failed token request counts too).
	ErrUpstream = errors.New("partbook: upstream error")
)

// Company is the part of a partbook company that procurement-hub uses.
type Company struct {
	ID              string
	Name            string
	Website         string // empty when partbook has none
	IsSupplier      bool
	IsManufacturer  bool
	Aliases         []string // never nil from the HTTP client
	DefaultCurrency string   // empty when partbook has none
}

// CompanyPage is one page of companies. NextCursor is empty on the last page.
type CompanyPage struct {
	Items      []Company
	NextCursor string
}

// Client reads companies from partbook. It returns ErrNotFound when a company
// does not exist, ErrTimeout on timeout and ErrUpstream (wrapped) otherwise.
type Client interface {
	// ListSuppliers lists companies with isSupplier = true whose name contains
	// q (all of them when q is empty), one page per call. Pass the previous
	// page's NextCursor as cursor, or "" for the first page.
	ListSuppliers(ctx context.Context, q, cursor string) (*CompanyPage, error)
	// GetCompany returns one company, whether or not it is a supplier.
	GetCompany(ctx context.Context, id string) (*Company, error)
}

// Fake is an in-memory Client for tests. Set Err to make every call fail with
// it. PageSize (default 50) is the page length; its cursor is the offset.
type Fake struct {
	mu        sync.Mutex
	Companies []Company
	Err       error
	PageSize  int
}

func (f *Fake) ListSuppliers(_ context.Context, q, cursor string) (*CompanyPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	size := f.PageSize
	if size <= 0 {
		size = 50
	}
	var match []Company
	for _, c := range f.Companies {
		if c.IsSupplier && strings.Contains(strings.ToLower(c.Name), strings.ToLower(q)) {
			match = append(match, c)
		}
	}
	start := 0
	if cursor != "" {
		n := 0
		for _, r := range cursor {
			if r < '0' || r > '9' {
				return nil, ErrUpstream
			}
			n = n*10 + int(r-'0')
		}
		start = n
	}
	if start > len(match) {
		start = len(match)
	}
	end := start + size
	page := &CompanyPage{}
	if end < len(match) {
		page.NextCursor = itoa(end)
	} else {
		end = len(match)
	}
	page.Items = match[start:end]
	return page, nil
}

func (f *Fake) GetCompany(_ context.Context, id string) (*Company, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	for _, c := range f.Companies {
		if c.ID == id {
			c := c
			return &c, nil
		}
	}
	return nil, ErrNotFound
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
