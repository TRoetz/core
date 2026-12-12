package wag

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

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	// AssertionTyp is the JWT type the token endpoint accepts for WAG
	// assertions (WAG-CONTRACT.md §2); anything else is rejected.
	AssertionTyp = "oauth-wag+jwt"
	// GrantType is the OAuth grant type of the jwt-bearer assertion grant
	// (WAG-CONTRACT.md §3).
	GrantType = "urn:ietf:params:oauth:grant-type:jwt-bearer"

	// assertionTTL bounds the assertion lifetime: exp - iat <= 300s.
	assertionTTL = 300 * time.Second
	// refreshMargin re-acquires a cached token once <=30s of it remains
	// (WAG-CONTRACT.md §5).
	refreshMargin = 30 * time.Second

	maxNicknameLen = 64
	maxBodyBytes   = 1 << 20
)

// Subject returns the workload identity (sub) of a crew role (WAG-CONTRACT.md
// §1): opaque and family-granularity, never instance-derived.
func Subject(roleKey string) string { return "agent/crew:" + roleKey }

// Provider mints and caches WAG access tokens for crew workloads. Build one
// with NewProvider. A Provider existing means the flag is ON: every
// Windshift bearer it returns is a least-privilege token, never the shared
// env token.
type Provider struct {
	issuerID string // iss claim: the WiP issuer identifier
	aud      string // aud claim: the Windshift base URL
	tokenURL string // the token endpoint
	resource string // resource form parameter (base URL + "/")

	key         *KeyStore
	consoleRole string            // role key behind the console's own workload identity
	names       map[string]string // role key -> display name (nickname claim)

	http *http.Client
	now  func() time.Time

	mu    sync.Mutex
	cache map[string]cachedToken
}

type cachedToken struct {
	token  string
	expiry time.Time
}

// NewProvider builds the token provider for one WiP. issuerID is the WiP
// issuer identifier (http://localhost:<console port>/wip), windshiftBase the
// Windshift base URL (aud and token endpoint host), consoleRole the role key
// behind the console's own workload identity (used for role ""), and names
// maps role keys to display names for the optional nickname claim.
func NewProvider(issuerID, windshiftBase, consoleRole string, names map[string]string, key *KeyStore) *Provider {
	aud := strings.TrimRight(windshiftBase, "/")
	return &Provider{
		issuerID:    issuerID,
		aud:         aud,
		tokenURL:    aud + "/api/oauth/token",
		resource:    aud + "/",
		key:         key,
		consoleRole: consoleRole,
		names:       names,
		http:        &http.Client{Timeout: 30 * time.Second},
		now:         time.Now,
		cache:       map[string]cachedToken{},
	}
}

// Token returns a Windshift access token for a workload. roleKey is a crew
// role key; an empty roleKey selects the console's own workload identity.
// Tokens are cached per sub and re-acquired once <=30s remain. Fail closed:
// a token-endpoint error is returned carrying the server's error body, and
// nothing falls back to a shared credential.
func (p *Provider) Token(ctx context.Context, roleKey string) (string, error) {
	if roleKey == "" {
		roleKey = p.consoleRole
	}
	if roleKey == "" {
		return "", errors.New("wag: no workload role key")
	}
	sub := Subject(roleKey)

	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now().UTC()
	if c, ok := p.cache[sub]; ok && c.expiry.After(now.Add(refreshMargin)) {
		return c.token, nil
	}
	token, expiry, err := p.acquire(ctx, sub, roleKey, now)
	if err != nil {
		return "", err
	}
	p.cache[sub] = cachedToken{token: token, expiry: expiry}
	return token, nil
}

// SignAssertion builds the WAG JWT for a workload (WAG-CONTRACT.md §2):
// typ=oauth-wag+jwt, RS256, kid in the header; iss/sub/aud/iat/exp/jti
// claims; roles carries the single role key.
func (p *Provider) SignAssertion(sub, roleKey, nickname string, now time.Time) (string, error) {
	if len(nickname) > maxNicknameLen {
		nickname = nickname[:maxNicknameLen]
	}
	claims := jwt.MapClaims{
		"iss":   p.issuerID,
		"sub":   sub,
		"aud":   p.aud,
		"iat":   now.Unix(),
		"exp":   now.Add(assertionTTL).Unix(),
		"jti":   uuid.NewString(),
		"roles": []string{roleKey},
	}
	if nickname != "" {
		claims["nickname"] = nickname
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["typ"] = AssertionTyp
	tok.Header["kid"] = p.key.Kid
	return tok.SignedString(p.key.Private)
}

// acquire signs a fresh assertion and exchanges it at the token endpoint
// (WAG-CONTRACT.md §3): form-encoded, no client authentication.
func (p *Provider) acquire(ctx context.Context, sub, roleKey string, now time.Time) (string, time.Time, error) {
	assertion, err := p.SignAssertion(sub, roleKey, p.names[roleKey], now)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("wag: sign assertion: %w", err)
	}
	form := url.Values{
		"grant_type": {GrantType},
		"assertion":  {assertion},
		"resource":   {p.resource},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.http.Do(req)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("wag: token endpoint %s: %w", p.tokenURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("wag: token endpoint %s: read response: %w", p.tokenURL, err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", time.Time{}, fmt.Errorf("wag: token endpoint %s: HTTP %d: %s",
			p.tokenURL, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var envelope struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return "", time.Time{}, fmt.Errorf("wag: token endpoint %s: decode response: %w", p.tokenURL, err)
	}
	if envelope.AccessToken == "" {
		return "", time.Time{}, fmt.Errorf("wag: token endpoint %s: no access_token in response", p.tokenURL)
	}
	ttl := time.Duration(envelope.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = assertionTTL
	}
	return envelope.AccessToken, now.Add(ttl), nil
}
