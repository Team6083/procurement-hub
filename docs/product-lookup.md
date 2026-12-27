# Product lookup

Product lookup fills an item's name, vendor, SKU, price and URL from a SKU or a product URL. The browser never calls the provider; it calls this service, which calls the provider from the server.

## Endpoint

`GET /api/v1/lookup?q=<SKU or product URL>` (bearer token required, 30 requests per minute per user).

| Result | Response |
|---|---|
| Found | `200` with `name`, `vendorId`, `vendorName`, `sku`, `unitPrice` (`{amount, currency}` or `null`), `url`, `inStock` (`true`, `false` or `null`), `fetchedAt` (when price and stock were read from the store, or `null`), `stale` |
| No result | `404 lookup_not_found` |
| `LOOKUP_PROVIDER=none` | `503 lookup_disabled` |
| Provider failed or unreachable | `503 upstream_unavailable` |
| No answer within `LOOKUP_TIMEOUT`, or the provider reports that the store timed out | `504 upstream_timeout` |
| Over the limit | `429 rate_limited` |
| `q` missing | `400 invalid_request` |

`stale: true` means the store could not be reached and price and stock are an older answer; clients should then show `fetchedAt`.

Provider error bodies are written to the server log only, never returned.

The provider's store name is matched, case-insensitively, against the names and aliases of the active vendors. On a match, `vendorId` is that vendor and `vendorName` its name. Otherwise `vendorId` is `null` and `vendorName` is the store name as reported (the "other" vendor); a purchaser can later add it as an alias. `unitPrice.amount` is rounded to the currency's minor unit.

## Metrics

The operations server's `/metrics` (`METRICS_LISTEN_ADDR`) exports, next to the HTTP and background job metrics:

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `procurement_hub_lookup_duration_seconds` | histogram (Prometheus default buckets, 5 ms to 10 s, plus 15 s and 30 s so timeouts at the default `LOOKUP_TIMEOUT` stay below `+Inf`) | none | Time of each completed provider lookup: found, not found and failed alike. Its `_count` is the number of lookups. |
| `procurement_hub_lookup_failures_total` | counter | `reason`: `upstream_error`, `timeout`, `rate_limited` | Failed lookups. "No result" is not a failure. Any error outside the provider contract counts as `upstream_error`. |

Only lookups that reach the provider are measured: requests refused by this service's own per-user limit (`429 rate_limited`) or with `LOOKUP_PROVIDER=none` are not. A lookup that fails because the caller cancelled it (for example the browser disconnected) is neither timed nor counted, since it says nothing about the provider; `timeout` means `LOOKUP_TIMEOUT` ran out or the provider reported a store timeout. The query, URLs and provider responses are never used as labels. There is no lookup cache.

## Configuration

See [configuration.md](configuration.md): `LOOKUP_PROVIDER` (`none` or `partfinder`), `PARTFINDER_URL`, `PARTFINDER_PRICE_CURRENCY`, `LOOKUP_TIMEOUT`.

## Provider contract

A provider implements `lookup.ProductLookupProvider` (`server/internal/lookup`):

```go
type ProductLookupProvider interface {
    Lookup(ctx context.Context, query string) (*LookupResult, error)
}
```

`LookupResult` has `Name`, `Vendor` (the store name), `SKU`, `UnitPrice *Money`, `URL`, `InStock *bool`, `FetchedAt *time.Time` and `Stale bool`; unknown values are left empty or nil. Errors: `lookup.ErrNotFound` for no result, `lookup.ErrTimeout` for a timeout, an error wrapping `lookup.ErrRateLimited` when the provider refuses the request as over its rate limit, and an error wrapping `lookup.ErrUpstream` for anything else (`ErrRateLimited` wraps `ErrUpstream`, so the API answers both the same way). The service never forwards the error text.

### part-finder

The part-finder provider calls `GET {PARTFINDER_URL}/api/v1/lookup?q=...` without an API key, so part-finder's `API_KEY` must be unset and part-finder reachable only inside the cluster. The response is defined by part-finder's `api/openapi.yaml`; all parsing is in `server/internal/lookup/partfinder.go`. Mapping:

- `404` is "no result", and so is `400` (input that no supported store handles). `504` (the store timed out) or exceeding `LOOKUP_TIMEOUT` is a timeout. `429` is rate limited. Any other non-2xx status, a connection failure or an unexpected body is an upstream error.
- The body is `{"items": [...]}`. A product URL returns one item per variant; the first one is used. Unknown fields are ignored.
- `name`, `sku`, `url`, `inStock`, `fetchedAt` and `stale` are taken as they are. part-finder reports no store name, so the vendor is the lowercase host of `url` without `www.` (for example `store.example.com`): add that host as an alias of the vendor to have it matched.
- `price` is a decimal string; an empty or unusable one gives no unit price (an unusable one is logged). part-finder sends no currency, so the price is in `PARTFINDER_PRICE_CURRENCY` (a `currency` field would take precedence).
- The bare array that part-finder answered with before `items` is still accepted, so upgrade this service first, then part-finder: a version of this service from before `items` reads the new response as a product with empty fields. The bare array has no `fetchedAt` or `stale`.

**Timeouts.** part-finder waits up to 10 seconds for each request to a store, may try more than one request, and falls back to an older answer (`stale: true`) only after they have failed. With the default `LOOKUP_TIMEOUT` of `10s`, a store that hangs therefore usually ends in `504 upstream_timeout` here instead of a stale answer; a store that fails fast (for example with a `429`) still gives one. A larger `LOOKUP_TIMEOUT` (about `35s` covers the chained requests) returns more stale answers but makes users wait longer. A barcode (UPC/EAN) lookup asks several stores: part-finder stops starting new requests after its `UPC_BUDGET` (default `30s`), which is also longer than the default.

SSRF protection for user-supplied product URLs is part-finder's responsibility; this service only connects to `PARTFINDER_URL`.
