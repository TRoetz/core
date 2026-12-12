package handlers

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"windshift/internal/auth"
	"windshift/internal/database"
	"windshift/internal/models"
	"windshift/internal/repository"
)

// Workload Authorization Grant (WAG) — RFC 7523-style jwt-bearer grant for
// workload identities (crew / AWP agents). A Workload Identity Provider
// signs a short-lived RS256 assertion for one workload (sub) and presents it
// at /api/oauth/token together with
// grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer. The authorization
// server validates the assertion against a locally registered provider
// (issuer + JWKs + role→scope policy), provisions a JIT agent user on first
// sight of (iss, sub), and issues an ordinary scoped access token with NO
// refresh token. The whole surface is feature-flagged (WagEnabled); while the
// flag is off the token endpoint keeps rejecting the grant type exactly as
// before and no registration file is read.
const (
	// wagGrantTypeJWTBearer is the RFC 7523 grant type accepted on the token
	// endpoint while the WAG flag is on. Wire constant — don't rename.
	wagGrantTypeJWTBearer = "urn:ietf:params:oauth:grant-type:jwt-bearer"

	// wagAssertionTyp is the mandatory JOSE `typ` header value; any other
	// typ is rejected with invalid_grant.
	wagAssertionTyp = "oauth-wag+jwt"

	// wagGrantProfile is the authorization grant profile advertised in the
	// OAuth/MCP discovery metadata while the flag is on.
	wagGrantProfile = "urn:ietf:params:oauth:grant-profile:wag"

	// wagAccessTokenTTL bounds issued WAG access tokens (contract: <= the
	// assertion TTL; assertions live at most wagMaxAssertionLifetime).
	wagAccessTokenTTL = 300 * time.Second

	// wagMaxAssertionLifetime caps exp - iat on accepted assertions.
	wagMaxAssertionLifetime = 300 * time.Second

	// wagExpirySkew tolerates small clock skew between WiP and AS when
	// checking exp.
	wagExpirySkew = 30 * time.Second

	// wagReplayPurgeThreshold lazily sweeps expired replay-cache entries once
	// the map grows past this many entries.
	wagReplayPurgeThreshold = 4096

	// wagAgentUsernameMaxBase caps the readable part of the JIT agent
	// username so the deterministic suffix always fits.
	wagAgentUsernameMaxBase = 24
)

// Sentinel errors for administrator-action failures. Everything else that can
// fail on this path is an invalid assertion and is a platform action, per the
// draft's error-response guidance: the error_description says who must act.
var (
	// errWagUnmatchedIssuer: the assertion's iss has no registration (or the
	// registered tenant claim does not match). Administrator action.
	errWagUnmatchedIssuer = errors.New("untrusted workload identity provider")

	// errWagUnknownKid: the matched registration has no key with the
	// assertion's kid — the registered key set is stale. Administrator
	// action.
	errWagUnknownKid = errors.New("no registered signing key for the assertion's kid")
)

// ---- registration file ----

// wagPolicy maps one asserted role to the scopes the AS may grant it. A
// "role": "*" entry is the per-provider fallback mapping.
type wagPolicy struct {
	Role   string   `json:"role"`
	Scopes []string `json:"scopes"`
}

// wagJWK is one public RSA verification key in provider JWK form.
type wagJWK struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// wagJWKS is a minimal RFC 7517 key set.
type wagJWKS struct {
	Keys []wagJWK `json:"keys"`
}

// wagTenantClaim pins the optional disambiguating claim for deployments
// where several Workload Identity Providers share one issuer identifier
// (draft §multi-tenancy). The registration file carries it as
// `tenant_claim`, null when unused. Accepted shapes:
//
//   - null                          → no tenant constraint
//   - {"name":"tenant","value":"x"} → assertion must carry the named claim
//     with exactly the registered value
//   - "tenant" (string shorthand)   → assertion must carry the named claim
//     with a non-empty value; the single-field form has no registered value
//     to pin, so value pinning requires the object form.
type wagTenantClaim struct {
	Name  string
	Value string
}

func (t *wagTenantClaim) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "null" {
		return nil
	}
	var name string
	if err := json.Unmarshal(data, &name); err == nil {
		if name == "" {
			return errors.New("tenant_claim string shorthand must not be empty")
		}
		t.Name = name
		return nil
	}
	var obj struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return fmt.Errorf("tenant_claim must be null, a claim-name string, or a {name,value} object: %w", err)
	}
	if obj.Name == "" {
		return errors.New("tenant_claim object requires a name")
	}
	t.Name = obj.Name
	t.Value = obj.Value
	return nil
}

// MarshalJSON keeps the registration document's tenant_claim shape
// round-trippable: null when unset, {"name","value"} when pinned.
func (t wagTenantClaim) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}{Name: t.Name, Value: t.Value})
}

// wagRegistration is one trusted Workload Identity Provider. keys holds the
// compiled RSA verification keys by kid, filled at load time.
type wagRegistration struct {
	Issuer      string          `json:"issuer"`
	JWKS        wagJWKS         `json:"jwks"`
	TenantClaim *wagTenantClaim `json:"tenant_claim"`
	Policies    []wagPolicy     `json:"policies"`

	keys map[string]*rsa.PublicKey
}

// wagRegistrationsFile is the on-disk registration document.
type wagRegistrationsFile struct {
	Providers []wagRegistration `json:"providers"`
}

// wagStore loads the registration file at startup and hot-reloads it on mtime
// change. A stat per token request is cheap and keeps reloads trivially
// correct for a single-host deployment. While the flag is off no wagStore
// exists at all, so the file is never read.
type wagStore struct {
	mu        sync.Mutex
	path      string
	loaded    bool
	loadedMod time.Time
	current   []wagRegistration
}

func newWagStore(path string) *wagStore {
	return &wagStore{path: path}
}

// providers returns the current registration set, reloading when the file
// changed (or appeared/disappeared) since the last call. Failures are
// fail-closed: a missing or unreadable file yields zero providers, which makes
// every WAG request invalid_grant ("no trusted provider").
func (s *wagStore) providers() []wagRegistration {
	s.mu.Lock()
	defer s.mu.Unlock()

	info, err := os.Stat(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			// No file: no trusted providers. Reset the load state so a later
			// file creation is noticed on the next stat.
			s.loaded = true
			s.loadedMod = time.Time{}
			s.current = nil
			return nil
		}
		// Transient stat failure: keep serving the last known-good set.
		return s.current
	}
	if s.loaded && info.ModTime().Equal(s.loadedMod) {
		return s.current
	}

	providers, err := loadWagRegistrations(s.path)
	if err != nil {
		slog.Error("wag: registration file rejected, failing closed", "path", s.path, "error", err)
		s.loaded = true
		s.loadedMod = info.ModTime()
		s.current = nil
		return nil
	}
	s.loaded = true
	s.loadedMod = info.ModTime()
	s.current = providers
	return providers
}

// loadWagRegistrations reads, parses, and compiles the registration file. A
// malformed document or provider fails the whole load (fail closed) rather
// than trusting a partial set.
func loadWagRegistrations(path string) ([]wagRegistration, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file wagRegistrationsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("parse registrations: %w", err)
	}

	out := make([]wagRegistration, 0, len(file.Providers))
	seenIssuers := make(map[string]struct{}, len(file.Providers))
	for _, reg := range file.Providers {
		issuer := strings.TrimSpace(reg.Issuer)
		if issuer == "" {
			return nil, errors.New("registration missing issuer")
		}
		if _, dup := seenIssuers[issuer]; dup {
			return nil, fmt.Errorf("duplicate issuer %q", issuer)
		}
		seenIssuers[issuer] = struct{}{}
		if len(reg.JWKS.Keys) == 0 {
			return nil, fmt.Errorf("registration %q has no signing keys", issuer)
		}
		keys := make(map[string]*rsa.PublicKey, len(reg.JWKS.Keys))
		for _, jwk := range reg.JWKS.Keys {
			if jwk.Kty != "RSA" || jwk.Alg != "RS256" {
				return nil, fmt.Errorf("registration %q: unsupported key type %q/%q (only RSA/RS256)", issuer, jwk.Kty, jwk.Alg)
			}
			if jwk.Kid == "" || jwk.N == "" || jwk.E == "" {
				return nil, fmt.Errorf("registration %q: key missing kid/n/e", issuer)
			}
			if _, dup := keys[jwk.Kid]; dup {
				return nil, fmt.Errorf("registration %q: duplicate kid %q", issuer, jwk.Kid)
			}
			pub, err := rsaPublicKeyFromJWK(jwk)
			if err != nil {
				return nil, fmt.Errorf("registration %q key %q: %w", issuer, jwk.Kid, err)
			}
			keys[jwk.Kid] = pub
		}
		reg.Issuer = issuer
		reg.keys = keys
		out = append(out, reg)
	}
	return out, nil
}

// rsaPublicKeyFromJWK compiles an RSA public key from its base64url JWK
// modulus and exponent.
func rsaPublicKeyFromJWK(jwk wagJWK) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(jwk.N)
	if err != nil {
		return nil, fmt.Errorf("decode modulus: %w", err)
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(jwk.E)
	if err != nil {
		return nil, fmt.Errorf("decode exponent: %w", err)
	}
	n := new(big.Int).SetBytes(nBytes)
	e := new(big.Int).SetBytes(eBytes)
	if n.Sign() <= 0 || e.Sign() <= 0 || !e.IsInt64() {
		return nil, errors.New("invalid RSA parameters")
	}
	return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil
}

// matchWagRegistration finds the registration for an assertion issuer. String
// equality on iss; when the registration pins a tenant claim, the assertion
// must carry that claim with the registered value (or a non-empty value for
// the string-shorthand form). Duplicate issuers are rejected at load time, so
// at most one registration can match.
func matchWagRegistration(providers []wagRegistration, iss string, claims jwt.MapClaims) *wagRegistration {
	for i := range providers {
		reg := &providers[i]
		if reg.Issuer != iss {
			continue
		}
		if reg.TenantClaim != nil {
			got, ok := claims[reg.TenantClaim.Name].(string)
			if !ok || got == "" {
				continue
			}
			if reg.TenantClaim.Value != "" && subtle.ConstantTimeCompare([]byte(got), []byte(reg.TenantClaim.Value)) != 1 {
				continue
			}
		}
		return reg
	}
	return nil
}

// wagPolicyScopes unions the policy scopes for the asserted roles. Exact role
// entries win; "role": "*" is the per-provider fallback. When any role
// resolves to no policy entry it reports that role (and ok=false).
func wagPolicyScopes(reg *wagRegistration, roles []string) (scopes []string, unresolvedRole string, ok bool) {
	var wildcard *wagPolicy
	for i := range reg.Policies {
		if reg.Policies[i].Role == "*" {
			wildcard = &reg.Policies[i]
			break
		}
	}

	union := make([]string, 0, len(roles))
	seen := make(map[string]struct{})
	for _, role := range roles {
		var matched *wagPolicy
		for i := range reg.Policies {
			if reg.Policies[i].Role == role {
				matched = &reg.Policies[i]
				break
			}
		}
		if matched == nil {
			matched = wildcard
		}
		if matched == nil {
			return nil, role, false
		}
		for _, scope := range matched.Scopes {
			if _, dup := seen[scope]; dup {
				continue
			}
			seen[scope] = struct{}{}
			union = append(union, scope)
		}
	}
	return union, "", true
}

// ---- jti replay cache ----

// wagReplayCache remembers presented jti values for the remaining validity of
// the assertion that carried them (contract: in-memory, single-host).
type wagReplayCache struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func newWagReplayCache() *wagReplayCache {
	return &wagReplayCache{seen: make(map[string]time.Time)}
}

// claim records jti with the assertion's expiry and reports true when the jti
// was already presented within its validity window (a replay).
func (c *wagReplayCache) claim(jti string, expires time.Time) bool {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()

	if exp, ok := c.seen[jti]; ok && now.Before(exp) {
		return true
	}
	c.seen[jti] = expires
	if len(c.seen) > wagReplayPurgeThreshold {
		for k, exp := range c.seen {
			if now.After(exp) {
				delete(c.seen, k)
			}
		}
	}
	return false
}

// ---- grant handling ----

// wagContext is attached to the OAuth handler while the WAG flag is on. A nil
// handler field is the flag-off state: the grant type stays unsupported and
// the registration file is never read.
type wagContext struct {
	store  *wagStore
	replay *wagReplayCache
}

// tokenWorkloadAuthzGrant handles grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer
// (the WAG grant). Validation order per the deployment contract: JOSE typ →
// registration match (iss [+ tenant claim]) → RS256 signature under the
// matched registration's keys → claim checks (required claims, audience,
// lifetime window, expiry) → jti replay cache → role policy → scope
// intersection → JIT agent user → access-token issuance with no refresh row.
func (h *OAuthHandler) tokenWorkloadAuthzGrant(w http.ResponseWriter, r *http.Request, params url.Values) {
	if h.wag == nil {
		// Flag off: byte-identical to the default branch of Token.
		writeOAuthTokenError(w, http.StatusBadRequest, oauthErrUnsupportedGrantType,
			fmt.Sprintf("unsupported grant_type: %s", params.Get("grant_type")))
		return
	}

	assertion := params.Get("assertion")
	if assertion == "" {
		writeOAuthTokenError(w, http.StatusBadRequest, oauthErrInvalidRequest, "assertion is required")
		return
	}
	resource := params.Get("resource")

	// 1. JOSE header: typ must be exactly oauth-wag+jwt (contract §2).
	if _, err := wagParseAssertionHeader(assertion); err != nil {
		writeWagPlatformError(w, "%v", err)
		return
	}

	// 2. Match the registration by iss (+ registered tenant claim). Zero or
	// more-than-one matches fail closed; duplicates are rejected at load time,
	// so only the zero case remains.
	providers := h.wag.store.providers()
	unverified := jwt.MapClaims{}
	if _, _, err := jwt.NewParser().ParseUnverified(assertion, unverified); err != nil {
		writeWagPlatformError(w, "assertion is not a valid JWT: %v", err)
		return
	}
	iss, err := unverified.GetIssuer()
	if err != nil || iss == "" {
		writeWagPlatformError(w, "assertion is missing the iss claim")
		return
	}
	reg := matchWagRegistration(providers, iss, unverified)
	if reg == nil {
		writeWagAdminError(w, "workload identity provider %q is not a trusted registration at this authorization server", iss)
		return
	}

	// 3. Verify the RS256 signature under the matched registration's keys,
	// selected by the header's kid. Claim presence/expiry are enforced by the
	// parser options below.
	claims := jwt.MapClaims{}
	if _, err := jwt.ParseWithClaims(assertion, claims, func(t *jwt.Token) (any, error) {
		headerKid, _ := t.Header["kid"].(string)
		key, ok := reg.keys[headerKid]
		if !ok {
			return nil, errWagUnknownKid
		}
		return key, nil
	},
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(wagExpirySkew),
	); err != nil {
		switch {
		case errors.Is(err, errWagUnknownKid):
			writeWagAdminError(w, "the registered key set for %q has no key with the assertion's kid — refresh the registration", reg.Issuer)
		default:
			writeWagPlatformError(w, "assertion verification failed: %v", err)
		}
		return
	}

	// 4. Claim checks on the verified claims.
	sub, err := claims.GetSubject()
	if err != nil || sub == "" {
		writeWagPlatformError(w, "assertion is missing the sub claim")
		return
	}
	audience, err := claims.GetAudience()
	if err != nil || len(audience) != 1 || audience[0] != h.issuerURL {
		writeWagPlatformError(w, "assertion audience must be exactly this authorization server's issuer identifier %q", h.issuerURL)
		return
	}
	jti, _ := claims["jti"].(string)
	if jti == "" {
		writeWagPlatformError(w, "assertion is missing the jti claim")
		return
	}
	iat, err := claims.GetIssuedAt()
	if err != nil {
		writeWagPlatformError(w, "assertion is missing the iat claim")
		return
	}
	exp, err := claims.GetExpirationTime()
	if err != nil {
		writeWagPlatformError(w, "assertion is missing the exp claim")
		return
	}
	if exp.Time.Sub(iat.Time) > wagMaxAssertionLifetime {
		writeWagPlatformError(w, "assertion lifetime %v exceeds the %v maximum", exp.Time.Sub(iat.Time), wagMaxAssertionLifetime)
		return
	}

	// 5. jti replay cache.
	if h.wag.replay.claim(jti, exp.Time) {
		writeWagPlatformError(w, "assertion jti %q has already been presented (replay)", jti)
		return
	}

	// 6. Role policy: every asserted role must resolve to a policy entry.
	rolesRaw, _ := claims["roles"].([]any)
	if len(rolesRaw) == 0 {
		writeWagAdminError(w, "agent holds no permission for the request: assertion carries no roles")
		return
	}
	roles := make([]string, 0, len(rolesRaw))
	for _, rv := range rolesRaw {
		role, ok := rv.(string)
		if !ok || role == "" {
			writeWagPlatformError(w, "roles claim must be an array of non-empty strings")
			return
		}
		roles = append(roles, role)
	}
	policyScopes, unresolvedRole, ok := wagPolicyScopes(reg, roles)
	if !ok {
		writeWagAdminError(w, "agent holds no permission for the request: role %q has no policy entry in the registration for %q", unresolvedRole, reg.Issuer)
		return
	}
	// Admin-class scopes are never grantable through the OAuth surface (the
	// authorization-code path rejects them the same way).
	grantable := make([]string, 0, len(policyScopes))
	for _, scope := range policyScopes {
		if auth.IsAdminScope(scope) {
			continue
		}
		grantable = append(grantable, scope)
	}

	// 7. Granted scopes: policy set, or the requested scope intersected with
	// it. A requested scope the policy does not cover is invalid_scope.
	granted := grantable
	if scopeClaim, _ := claims["scope"].(string); strings.TrimSpace(scopeClaim) != "" {
		requested := splitOAuthScopes(scopeClaim)
		policySet := make(map[string]struct{}, len(grantable))
		for _, scope := range grantable {
			policySet[scope] = struct{}{}
		}
		for _, scope := range requested {
			if auth.IsAdminScope(scope) {
				writeOAuthTokenError(w, http.StatusBadRequest, oauthErrInvalidScope,
					fmt.Sprintf("authorization-server administrator action required: scope %q is not grantable via OAuth", scope))
				return
			}
			if _, covered := policySet[scope]; !covered {
				writeOAuthTokenError(w, http.StatusBadRequest, oauthErrInvalidScope,
					fmt.Sprintf("authorization-server administrator action required: scope %q is not covered by the registered policy for %q", scope, reg.Issuer))
				return
			}
		}
		granted = requested
	}

	// 8. JIT agent user via workload_identities (decision D5): one agent user
	// per (iss, sub), created on first WAG and reused thereafter.
	agentUser, err := h.findOrCreateWagAgentUser(iss, sub)
	if err != nil {
		writeOAuthTokenError(w, http.StatusInternalServerError, oauthErrServerError,
			fmt.Sprintf("failed to provision workload identity: %v", err))
		return
	}

	// 9. Issue an ordinary access token (same machinery as the
	// authorization-code grant) with NO refresh-token row. TTL is bounded by
	// both the WAG constant and the assertion's own expiry.
	expiresAt := time.Now().Add(wagAccessTokenTTL)
	if exp.Time.Before(expiresAt) {
		expiresAt = exp.Time
	}
	tr, err := h.tokenManager.CreateToken(agentUser.ID, models.APITokenCreate{
		Name:          "wag-" + sub,
		Permissions:   granted,
		ExpiresAt:     &expiresAt,
		OAuthResource: resource,
	})
	if err != nil {
		writeOAuthTokenError(w, http.StatusInternalServerError, oauthErrServerError,
			fmt.Sprintf("failed to mint access token: %v", err))
		return
	}

	h.audit(r, agentUser, "oauth.token.wag", &agentUser.ID, sub, true, map[string]any{
		"grant_type": wagGrantTypeJWTBearer,
		"issuer":     reg.Issuer,
		"subject":    sub,
		"scopes":     granted,
		"resource":   resource,
	})

	respondJSONOK(w, &oauthTokenResponse{
		AccessToken: tr.Token,
		TokenType:   "Bearer",
		ExpiresIn:   int(time.Until(expiresAt).Seconds()),
		Scope:       strings.Join(granted, " "),
	})
}

// writeWagAdminError reports invalid_grant stating that the authorization
// server's administrator must act (untrusted issuer, stale key set, or a role
// with no policy entry).
func writeWagAdminError(w http.ResponseWriter, format string, args ...any) {
	writeOAuthTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant,
		fmt.Sprintf("authorization-server administrator action required: %s", fmt.Sprintf(format, args...)))
}

// writeWagPlatformError reports invalid_grant stating that the platform (the
// WiP/workload side) must act: the assertion itself is invalid.
func writeWagPlatformError(w http.ResponseWriter, format string, args ...any) {
	writeOAuthTokenError(w, http.StatusBadRequest, oauthErrInvalidGrant,
		fmt.Sprintf("platform action required: %s", fmt.Sprintf(format, args...)))
}

// wagJOSEHeader is the decoded JOSE header of a WAG assertion.
type wagJOSEHeader struct {
	Typ string `json:"typ"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

// wagParseAssertionHeader decodes the unverified JOSE header of a compact JWT
// and enforces the mandatory typ. Structural problems and a wrong typ are
// both platform-action invalid_grants.
func wagParseAssertionHeader(assertion string) (*wagJOSEHeader, error) {
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		return nil, errors.New("assertion is not a compact-serialized JWT")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("assertion header is not base64url-encoded JSON")
	}
	var header wagJOSEHeader
	if err := json.Unmarshal(raw, &header); err != nil {
		return nil, errors.New("assertion header is not valid JSON")
	}
	if header.Typ != wagAssertionTyp {
		return nil, fmt.Errorf("assertion typ must be %q, got %q", wagAssertionTyp, header.Typ)
	}
	return &header, nil
}

// ---- JIT workload identity ----

// findOrCreateWagAgentUser returns the agent user mapped to (iss, sub),
// provisioning one on first use. The mapping is unique per (iss, sub); the
// username is derived deterministically from the pair so concurrent first
// presentations collide on the unique constraint instead of creating
// duplicate users.
func (h *OAuthHandler) findOrCreateWagAgentUser(iss, sub string) (*models.User, error) {
	if userID, ok, err := h.lookupWagIdentity(iss, sub); err != nil {
		return nil, err
	} else if ok {
		return h.loadWagAgentUser(userID)
	}

	username := wagAgentUsername(iss, sub)
	newID, err := repository.NewUserRepository(h.db).Create(repository.CreateUserParams{
		Email:           username + "@agents.local",
		Username:        username,
		FirstName:       "Workload",
		LastName:        sub,
		IsActive:        true,
		IsAgent:         true,
		EmailVerified:   true,
		AgentProvenance: "workload",
	})
	if err != nil {
		if errors.Is(err, repository.ErrDuplicateEntry) {
			// Deterministic username: the duplicate is a concurrent first WAG
			// for the same (iss, sub) winning the insert race.
			if userID, ok, lerr := h.lookupWagIdentity(iss, sub); lerr == nil && ok {
				return h.loadWagAgentUser(userID)
			}
		}
		return nil, err
	}

	if _, err := h.db.ExecWrite(`
		INSERT INTO workload_identities (iss, sub, user_id, created_at)
		VALUES (?, ?, ?, ?)
	`, iss, sub, newID, time.Now()); err != nil {
		if database.IsUniqueConstraintError(err) {
			// Lost the mapping race: another request mapped (iss, sub) first.
			// The user row it created wins; this one is left unreferenced.
			if userID, ok, lerr := h.lookupWagIdentity(iss, sub); lerr == nil && ok {
				return h.loadWagAgentUser(userID)
			}
		}
		return nil, err
	}
	return h.loadWagAgentUser(int(newID))
}

func (h *OAuthHandler) lookupWagIdentity(iss, sub string) (userID int, ok bool, err error) {
	err = h.db.QueryRow(`SELECT user_id FROM workload_identities WHERE iss = ? AND sub = ?`, iss, sub).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return userID, true, nil
}

func (h *OAuthHandler) loadWagAgentUser(userID int) (*models.User, error) {
	var user models.User
	var isActive bool
	err := h.db.QueryRow(`
		SELECT id, username, email, first_name, last_name, COALESCE(is_active, false)
		FROM users WHERE id = ?
	`, userID).Scan(&user.ID, &user.Username, &user.Email, &user.FirstName, &user.LastName, &isActive)
	if err != nil {
		return nil, fmt.Errorf("load workload identity user %d: %w", userID, err)
	}
	user.IsActive = isActive
	user.IsAgent = true
	return &user, nil
}

// wagAgentUsername derives the deterministic JIT agent username for a
// (iss, sub) pair: a readable sanitization of sub plus a short hash suffix
// that keeps distinct pairs collision-free.
func wagAgentUsername(iss, sub string) string {
	digest := sha256.Sum256([]byte(iss + "\x00" + sub))
	suffix := hex.EncodeToString(digest[:])[:8]

	base := make([]rune, 0, len(sub))
	lastDash := false
	for _, r := range strings.ToLower(sub) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			base = append(base, r)
			lastDash = false
		case !lastDash && len(base) > 0:
			base = append(base, '-')
			lastDash = true
		}
	}
	readable := strings.Trim(string(base), "-")
	if len(readable) > wagAgentUsernameMaxBase {
		readable = readable[:wagAgentUsernameMaxBase] // ASCII-only by construction
	}
	if readable == "" {
		readable = "agent"
	}
	return fmt.Sprintf("wag-%s-%s", readable, suffix)
}
