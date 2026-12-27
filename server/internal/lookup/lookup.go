// Package lookup fetches product details for a SKU or product URL from an
// external provider. The contract other providers implement is in
// docs/product-lookup.md.
package lookup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/team6083/procurement-hub/server/internal/domain"
)

// Errors a provider returns. Anything else is treated as an upstream failure.
var (
	// ErrNotFound means the provider has no result for the query.
	ErrNotFound = errors.New("lookup: not found")
	// ErrTimeout means the provider did not answer within LOOKUP_TIMEOUT, or
	// reported that the store it asked timed out.
	ErrTimeout = errors.New("lookup: timeout")
	// ErrUpstream means the provider failed or could not be reached.
	ErrUpstream = errors.New("lookup: upstream error")
	// ErrRateLimited means the provider refused the request as over its rate
	// limit. It wraps ErrUpstream, so callers that do not care treat it as an
	// upstream failure.
	ErrRateLimited = fmt.Errorf("%w: rate limited", ErrUpstream)
)

// LookupResult is what a provider found. Vendor is the provider's store name
// as-is; matching it to the vendor list happens in the service.
type LookupResult struct {
	Name      string
	Vendor    string
	SKU       string
	UnitPrice *domain.Money
	URL       string
	InStock   *bool
	// FetchedAt is when price and stock were read from the store; nil if unknown.
	FetchedAt *time.Time
	// Stale means the store could not be reached and this is an older answer.
	Stale bool
}

// ProductLookupProvider looks up one product. It returns ErrNotFound when
// there is no result, ErrTimeout on timeout, ErrRateLimited (wrapped) when the
// provider rate-limits the request and ErrUpstream (wrapped) for other
// failures.
type ProductLookupProvider interface {
	Lookup(ctx context.Context, query string) (*LookupResult, error)
}
