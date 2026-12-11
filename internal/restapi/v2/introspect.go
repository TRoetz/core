package v2

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"windshift/internal/auth"
	"windshift/internal/database"
	"windshift/internal/models"
	"windshift/internal/repository"
	"windshift/internal/services"
)

// IntrospectStore bundles the stores the service-to-service introspection
// surface reads: effective-permission resolution, group memberships, and the
// raw row access needed to attribute OAuth-minted agent tokens to the human
// behind them. Wired once by the server; nil leaves the surface unconfigured.
type IntrospectStore struct {
	Permissions *services.PermissionService
	Groups      *repository.GroupRepository
	DB          database.Database
}

// introspectRequest is the RFC 7662-shaped body: the token the relying party
// wants resolved. The caller authenticates with its own bearer (gated by the
// route's identity:introspect scope), not with the token being introspected.
type introspectRequest struct {
	Token string `json:"token"`
}

type introspectResponse struct {
	Active         bool               `json:"active"`
	Reason         string             `json:"reason,omitempty"`
	UserID         int                `json:"user_id,omitempty"`
	Username       string             `json:"username,omitempty"`
	Email          string             `json:"email,omitempty"`
	IsAgent        bool               `json:"is_agent"`
	HasSystemAdmin bool               `json:"has_system_admin"`
	Permissions    []string           `json:"permissions"`
	Groups         []models.TeamGroup `json:"groups"`
	OnBehalfOf     *introspectHuman   `json:"on_behalf_of,omitempty"`
}

type introspectHuman struct {
	UserID   int    `json:"user_id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

// registerIntrospectRoute registers POST /auth/introspect on the bearer mount
// only: session clients already have richer self-service endpoints, and the
// scope gate exists for machine callers (StepFlow, AWP) holding a service PAT.
func registerIntrospectRoute(b *routeBuilder, deps Deps) {
	previous := b.exposure
	b.exposure = ExposureBearer
	defer func() { b.exposure = previous }()
	b.JSON[introspectRequest, introspectResponse](
		http.MethodPost, "/auth/introspect", http.StatusOK, false,
		AuthAuthenticated, []string{auth.ScopeIdentityIntrospect},
		introspectOperation(deps),
	)
}

// introspectOperation resolves the requested token to identity, the human
// behind OAuth-minted agent tokens, and the acting principal's effective
// permissions and group memberships. Resolution fails closed: a permission
// cache build error is a server error, never an empty permission set a relying
// party might read as "no access".
func introspectOperation(deps Deps) jsonOperation[introspectRequest, introspectResponse] {
	return func(r *http.Request, req introspectRequest) (introspectResponse, error) {
		token := strings.TrimSpace(req.Token)
		if token == "" {
			return introspectResponse{}, newError(http.StatusBadRequest, "invalid_request", "token is required")
		}
		if deps.Introspect == nil {
			return introspectResponse{}, newError(http.StatusServiceUnavailable, "not_configured", "token introspection is not configured on this server")
		}
		user, _, err := deps.Tokens.ValidateToken(token)
		if err != nil || user == nil {
			// RFC 7662: an unusable token is an inactive token, not a server error.
			return introspectResponse{
				Active:      false,
				Reason:      "invalid or expired token",
				Permissions: []string{},
				Groups:      []models.TeamGroup{},
			}, nil
		}

		actingID := user.ID
		var onBehalf *introspectHuman
		if user.IsAgent {
			if human := deps.Introspect.oAuthHuman(user.ID); human != nil {
				actingID = human.ID
				onBehalf = &introspectHuman{UserID: human.ID, Username: human.Username, Email: human.Email}
			}
		}

		cache, err := deps.Introspect.Permissions.GetUserEffectivePermissions(actingID)
		if err != nil {
			return introspectResponse{}, internalError(err)
		}

		permissions := make([]string, 0, len(cache.GlobalPermissions))
		for key, has := range cache.GlobalPermissions {
			if has {
				permissions = append(permissions, key)
			}
		}
		sort.Strings(permissions)

		groups := []models.TeamGroup{}
		if memberships, err := deps.Introspect.Groups.ListUserMemberships(actingID); err == nil && memberships != nil {
			groups = memberships
		}

		return introspectResponse{
			Active:         true,
			UserID:         user.ID,
			Username:       user.Username,
			Email:          user.Email,
			IsAgent:        user.IsAgent,
			HasSystemAdmin: cache.IsSystemAdmin,
			Permissions:    permissions,
			Groups:         groups,
			OnBehalfOf:     onBehalf,
		}, nil
	}
}

// oAuthHuman recovers the person behind an agent user: the most recent
// unexpired, unrevoked refresh-token row that bound this agent to a human.
// Returns nil when the agent token was minted outside an OAuth flow or the row
// has lapsed — the caller then resolves as the agent itself.
func (s *IntrospectStore) oAuthHuman(agentID int) *models.User {
	var user models.User
	err := s.DB.QueryRow(`
		SELECT u.id, u.username, u.email
		FROM oauth_refresh_tokens ort
		JOIN users u ON u.id = ort.user_id
		WHERE ort.agent_id = ?
		  AND ort.revoked_at IS NULL
		  AND ort.expires_at > ?
		ORDER BY ort.created_at DESC
		LIMIT 1`, agentID, time.Now()).
		Scan(&user.ID, &user.Username, &user.Email)
	if err != nil {
		return nil
	}
	return &user
}
