// Package ops holds the operational side of the HTTP servers:
// request ids, common response headers, access logs, Prometheus metrics, the
// /healthz, /readyz and /metrics endpoints, and the serve/shutdown lifecycle.
// API handlers live in package httpapi.
package ops
