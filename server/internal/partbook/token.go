package partbook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// refreshMargin is how long before expiry a cached token is replaced.
const refreshMargin = 60 * time.Second

// TokenSource fetches an access token for the service account with the OIDC
// client-credentials grant and caches it until shortly before it expires.
// TokenURL may be empty; the token endpoint is then read from the issuer's
// discovery document on first use.
type TokenSource struct {
	TokenURL     string
	Issuer       string // used for discovery when TokenURL is empty
	ClientID     string
	ClientSecret string
	Timeout      time.Duration
	HTTP         *http.Client // optional

	mu      sync.Mutex
	token   string
	expires time.Time
	now     func() time.Time // for tests
}

// Token returns a valid access token, requesting a new one when needed.
func (s *TokenSource) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	if s.token != "" && now().Add(refreshMargin).Before(s.expires) {
		return s.token, nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	if s.TokenURL == "" {
		u, err := s.discover(ctx)
		if err != nil {
			return "", err
		}
		s.TokenURL = u
	}
	form := url.Values{"grant_type": {"client_credentials"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("%w: token request: %w", ErrUpstream, err)
	}
	req.SetBasicAuth(url.QueryEscape(s.ClientID), url.QueryEscape(s.ClientSecret))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := s.doJSON(req, &out); err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", fmt.Errorf("%w: token response has no access_token", ErrUpstream)
	}
	// A response without expires_in is not cached for long.
	ttl := time.Duration(out.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = refreshMargin
	}
	s.token, s.expires = out.AccessToken, now().Add(ttl)
	return s.token, nil
}

func (s *TokenSource) discover(ctx context.Context) (string, error) {
	if s.Issuer == "" {
		return "", fmt.Errorf("%w: no token URL and no issuer", ErrUpstream)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(s.Issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return "", fmt.Errorf("%w: discovery: %w", ErrUpstream, err)
	}
	var doc struct {
		TokenEndpoint string `json:"token_endpoint"`
	}
	if err := s.doJSON(req, &doc); err != nil {
		return "", err
	}
	if doc.TokenEndpoint == "" {
		return "", fmt.Errorf("%w: discovery document has no token_endpoint", ErrUpstream)
	}
	return doc.TokenEndpoint, nil
}

func (s *TokenSource) doJSON(req *http.Request, out any) error {
	c := s.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return ErrTimeout
		}
		return fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return ErrTimeout
		}
		return fmt.Errorf("%w: reading body: %w", ErrUpstream, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("%w: %s answered status %d", ErrUpstream, req.URL.Path, resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%w: invalid JSON from %s", ErrUpstream, req.URL.Path)
	}
	return nil
}

func (s *TokenSource) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return 10 * time.Second
}
