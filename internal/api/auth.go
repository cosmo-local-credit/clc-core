package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/ethereum/go-ethereum/common"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

type (
	callerVerification uint8

	// JWTCustomClaims holds claims for EdDSA service tokens.
	JWTCustomClaims struct {
		jwt.RegisteredClaims

		PublicKey string `json:"publicKey"`
		Service   bool   `json:"service"`
	}

	// UserJWTClaims holds claims for user-facing EdDSA JWTs delivered via cookie.
	UserJWTClaims struct {
		jwt.RegisteredClaims

		UserID          uint64 `json:"userId"`
		EthereumAddress string `json:"ethereumAddress"`
		Role            string `json:"role"`
	}
)

const (
	callerInvalid callerVerification = iota
	callerVerified
	callerUnavailable

	userAuthCookieName    = "__clc_auth"
	serviceAuthCookieName = "__ge_cust_auth"
	userCookieDuration    = 2 * time.Hour
	adminAuthCookieName   = "__clc_admin_auth"
	clientHeader          = "X-CLC-Client"
	sessionHeader         = "X-CLC-Session"
)

// generateUserToken creates a signed EdDSA JWT for a user session with a fresh inactivity deadline.
func (a *API) generateUserToken(user store.User) (string, error) {
	now := time.Now()
	claims := UserJWTClaims{
		UserID:          user.ID,
		EthereumAddress: user.EthereumAddress,
		Role:            user.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        uuid.NewString(),
			ExpiresAt: jwt.NewNumericDate(now.Add(userCookieDuration)),
			IssuedAt:  jwt.NewNumericDate(now),
		},
	}
	return a.signSession(claims)
}

func (a *API) signSession(claims UserJWTClaims) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	return token.SignedString(a.signingKey)
}

// authCookieSameSite picks the SameSite policy for the session cookie.
//
// In production the web app and API are served from different sites (e.g.
// *.pages.dev previews, or app.cosmolocal.credit calling the API on
// cosmolocal.credit), so the cookie must be SameSite=None to be sent on
// cross-site XHR; None requires Secure, which prod already sets. Locally
// (non-prod HTTP, same-origin) we use Lax so the cookie still works without
// Secure.
func (a *API) authCookieSameSite() http.SameSite {
	if a.prod {
		return http.SameSiteNoneMode
	}
	return http.SameSiteLaxMode
}

// Web and Admin share an API host. Select exactly one cookie per request.
// This selector grants no privileges. All authorization uses verified claims.
func userCookieName(c *echo.Context) string {
	if c.Request().Header.Get(clientHeader) == "admin" {
		return adminAuthCookieName
	}
	return userAuthCookieName
}

// setUserAuthCookie writes an HttpOnly cookie carrying the user JWT.
// Secure is only set in production mode so local HTTP dev still works.
func (a *API) setUserAuthCookie(c *echo.Context, tokenStr string) {
	a.writeSessionCookie(c, tokenStr, time.Now().Add(userCookieDuration))
}

func (a *API) writeSessionCookie(c *echo.Context, tokenStr string, expiry time.Time) {
	c.Response().Header().Set("Cache-Control", "private, no-store")
	c.SetCookie(&http.Cookie{
		Name:     userCookieName(c),
		Value:    tokenStr,
		Expires:  expiry,
		HttpOnly: true,
		Secure:   a.prod,
		Path:     "/",
		SameSite: a.authCookieSameSite(),
	})
}

// clearUserAuthCookie immediately expires the auth cookie. Attributes must
// match setUserAuthCookie so the browser overwrites the existing cookie.
func (a *API) clearUserAuthCookie(c *echo.Context) {
	c.SetCookie(&http.Cookie{
		Name:     userCookieName(c),
		Value:    "",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   a.prod,
		Path:     "/",
		SameSite: a.authCookieSameSite(),
	})
}

// storageTokenHandler hands the caller a readable copy of their own session
// token.
//
// The image service takes a `clc-core` JWT in an Authorization header. It reads
// no cookies, and it is served from another host, so the session cookie can
// neither be read by JavaScript nor be sent there. Every sign-in path except
// POST /auth/siwe/verify returns only { userId, role }, and putting the token in
// those responses would still not help after a reload: the cookie survives one,
// an in-memory token does not, and the user would find uploads broken with no
// recovery but signing out and back in. So this endpoint exists to answer "give
// me a token for the session I already have".
//
// It echoes the token that authenticated the request rather than minting a new
// one. Calling generateUserToken here would issue a fresh two-hour token on every
// upload, rolling the session forward for as long as someone keeps uploading —
// a session that never expires.
//
// Nothing is scoped or shortened, which is a deliberate trade recorded here: this
// is the full session token, flexibleAuthMiddleware accepts a user JWT in an
// Authorization header as well as in the cookie, and there is no blocklist, so a
// copy that leaks is API access as that user until it expires. The client is
// required to keep it in memory only. If that trade needs reversing, this handler
// is where a scoped, short-lived token would be minted instead, and no client
// changes with it.
func (a *API) storageTokenHandler(c *echo.Context) error {
	tokenStr := ""
	if cookie, err := c.Cookie(userCookieName(c)); err == nil {
		tokenStr = cookie.Value
	}
	// A caller already authenticating by header gets that same token back, so the
	// endpoint means one thing however the request arrived.
	if tokenStr == "" {
		if header := c.Request().Header.Get(echo.HeaderAuthorization); strings.HasPrefix(header, "Bearer ") {
			tokenStr = strings.TrimPrefix(header, "Bearer ")
		}
	}

	claims, err := a.parseUserJWT(tokenStr)
	if err != nil || claims.ExpiresAt == nil {
		// The middleware already authenticated this request, so reaching here
		// means the credential was a service token or an unparseable user token.
		return c.JSON(http.StatusUnauthorized, apiresp.ErrResponse{
			Ok:          false,
			ErrCode:     apiresp.ErrJWTAuth,
			Description: "a user session is required",
		})
	}

	// Never stored by a proxy or the browser cache: it is a bearer credential.
	c.Response().Header().Set("Cache-Control", "no-store")

	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok:          true,
		Description: "Storage token issued",
		Result: map[string]any{
			"token":     tokenStr,
			"expiresAt": claims.ExpiresAt.UTC().Format(time.RFC3339),
		},
	})
}

// flexibleAuthMiddleware accepts either a user JWT cookie (EdDSA) or a service
// JWT (EdDSA, Authorization header or legacy cookie). It sets the following
// context keys for downstream handlers:
//
//	"callerType"    → "user" or "service"
//	"callerUserID"  → uint64 user id (user callers only)
//	"callerAddress" → lowercase Ethereum address
//	"callerRole"    → "USER", "REGIONAL_ADMIN", "ADMIN", "SUPERADMIN", or "SERVICE"
//	"callerStatus" → the account’s current approval status (user callers only)
//	"callerLifecycle" → the account's retirement state (user callers only)
func (a *API) flexibleAuthMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			verification := a.authenticateCaller(c)
			if verification == callerVerified {
				return next(c)
			}
			return callerVerificationFailure(c, verification, "valid authentication required")
		}
	}
}

// authenticateCaller sets the context keys flexibleAuthMiddleware documents
// from the first valid credential. It reports an unavailable lookup only if
// no other credential succeeds, preserving service and user bearer fallback.
// It writes no response, so public reads can still fall back to guest access.
func (a *API) authenticateCaller(c *echo.Context) callerVerification {
	verification := callerInvalid

	// 1. Try user JWT from __clc_auth cookie.
	if cookie, err := c.Cookie(userCookieName(c)); err == nil && cookie.Value != "" {
		if claims, parseErr := a.parseUserJWT(cookie.Value); parseErr == nil {
			verification = a.verifyUserCredential(c, claims)
			if verification == callerVerified {
				return callerVerified
			}
		}
	}

	// 2. Extract token from Authorization header or legacy cookie.
	tokenStr := ""
	if authHeader := c.Request().Header.Get("Authorization"); strings.HasPrefix(authHeader, "Bearer ") {
		tokenStr = strings.TrimPrefix(authHeader, "Bearer ")
	} else if cookie, err := c.Cookie(serviceAuthCookieName); err == nil {
		tokenStr = cookie.Value
	}

	if tokenStr == "" {
		return verification
	}

	// 2a. Try service JWT first. A genuine service token also
	// unmarshals successfully as a UserJWTClaims (same signing
	// key, unknown fields ignored by json.Unmarshal), so service
	// tokens must be checked — and gated on claims.Service — before
	// falling back to the permissive user-JWT parse below.
	token, parseErr := jwt.ParseWithClaims(tokenStr, &JWTCustomClaims{},
		func(t *jwt.Token) (any, error) {
			if _, ok := t.Method.(*jwt.SigningMethodEd25519); !ok {
				return nil, errors.New("unexpected signing method")
			}
			return a.verifyingKey, nil
		},
	)
	if parseErr == nil && token.Valid {
		if claims, ok := token.Claims.(*JWTCustomClaims); ok && claims.Service {
			c.Set("callerType", "service")
			c.Set("callerAddress", strings.ToLower(claims.PublicKey))
			c.Set("callerRole", "SERVICE")
			c.Set("publicKey", claims.PublicKey)
			c.Set("service", claims.Service)
			return callerVerified
		}
	}

	// 2b. Fall back to user JWT — allows clients to send Bearer <user-jwt>.
	if claims, parseErr := a.parseUserJWT(tokenStr); parseErr == nil {
		if bearerVerification := a.verifyUserCredential(c, claims); bearerVerification != callerInvalid {
			return bearerVerification
		}
	}

	return verification
}

// verifyUserCredential reports whether a user JWT is still current, and on success
// sets the caller context keys authenticateCaller documents.
//
// Two things make a token stale. Replacing a sign-in card moves the account to a
// new address in place, keeping its user id, so a token issued for the old
// address -- including any copy held by whoever compromised that card -- must
// stop authenticating the moment the rotation commits. And a ban
// (users.status REJECTED) must end every open session at once, not only block
// the next sign-in. A failed primary-key lookup never establishes a caller.
//
// A retiring account stays signed in but loses its stored role for the request:
// callerRole is USER, so no administrative guard admits it, and
// enforceRecoveryAccess limits what it may write.
func (a *API) verifyUserCredential(c *echo.Context, claims *UserJWTClaims) callerVerification {
	if a.store == nil {
		return callerUnavailable
	}
	ctx := c.Request().Context()
	access, err := a.store.GetUserAccessByID(ctx, claims.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return callerInvalid
	}
	if err != nil {
		if a.logg != nil {
			a.logg.ErrorContext(ctx, "user session lookup failed", "user_id", claims.UserID, "err", err)
		}
		return callerUnavailable
	}
	if !strings.EqualFold(access.EthereumAddress, claims.EthereumAddress) {
		return callerInvalid
	}
	// Only a ban ends a session here. A pending account keeps the access it had
	// before this check existed; sign-in is what gates approval.
	if access.Status == "REJECTED" {
		return callerInvalid
	}

	lifecycle := access.Lifecycle
	if lifecycle == "" {
		lifecycle = store.LifecycleActive
	}
	role := claims.Role
	if lifecycle != store.LifecycleActive {
		role = string(store.UserRoleUser)
	}
	c.Set("callerType", "user")
	c.Set("callerUserID", claims.UserID)
	c.Set("callerAddress", common.HexToAddress(claims.EthereumAddress).Hex())
	c.Set("callerRole", role)
	c.Set("callerStatus", access.Status)
	c.Set("callerLifecycle", lifecycle)
	c.Set("callerClosesAt", access.ClosesAt)
	return callerVerified
}

// Keep the current write error behavior so a newly retryable error cannot
// change an existing mutation's replay policy.
func callerVerificationFailure(c *echo.Context, verification callerVerification, reason string) error {
	method := c.Request().Method
	if verification == callerUnavailable && (method == http.MethodGet || method == http.MethodHead) {
		return sessionUnavailable(c)
	}
	return handleJWTAuthError(c, reason)
}

func sessionUnavailable(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "private, no-store")
	c.Response().Header().Set("Retry-After", "5")
	return c.JSON(http.StatusServiceUnavailable, apiresp.ErrResponse{
		Ok:          false,
		ErrCode:     apiresp.ErrCodeInternalServerError,
		Description: "Session verification is temporarily unavailable. Please retry.",
	})
}

// requireUserAuth rejects requests that arrived via a service JWT.
// USER, REGIONAL_ADMIN, ADMIN, and SUPERADMIN callers pass this guard.
func (a *API) requireUserAuth() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if callerType, _ := c.Get("callerType").(string); callerType != "user" {
				return handleForbiddenError(c, "this endpoint requires user authentication")
			}
			return next(c)
		}
	}
}

// revalidatePrivilegedRole makes the database authoritative for long-lived
// global and regional administrative sessions. A stale privileged JWT is never enough to
// authorize a protected request after the account has been demoted or rejected.
// The access lookup owns no transaction beyond its Scan: holding a connection
// while next runs can starve handlers that need another pooled connection when
// several administrative reads arrive together.
func (a *API) revalidatePrivilegedRole() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if callerType, _ := c.Get("callerType").(string); callerType != "user" {
				return next(c)
			}
			role, _ := c.Get("callerRole").(string)
			if !store.IsAdministrativeRole(role) && !store.IsRegionalAdminRole(role) {
				return next(c)
			}
			if a.store == nil {
				return callerVerificationFailure(c, callerUnavailable, "current account status could not be verified")
			}

			userID, _ := c.Get("callerUserID").(uint64)
			ctx := c.Request().Context()
			user, err := a.store.GetUserAccessByID(ctx, userID)
			claimedAddress, _ := c.Get("callerAddress").(string)
			if err != nil {
				a.logPrivilegedRoleRevalidationFailure(ctx, userID, "lookup_failed", err)
				if !errors.Is(err, pgx.ErrNoRows) {
					return callerVerificationFailure(c, callerUnavailable, "current account status could not be verified")
				}
				return handleJWTAuthError(c, "current account status could not be verified")
			}
			if user.Status != "APPROVED" || !strings.EqualFold(user.EthereumAddress, claimedAddress) {
				a.logPrivilegedRoleRevalidationFailure(ctx, userID, "account_mismatch", nil)
				return handleJWTAuthError(c, "current account status could not be verified")
			}
			c.Set("callerAddress", common.HexToAddress(user.EthereumAddress).Hex())
			c.Set("callerRole", user.Role)
			return next(c)
		}
	}
}

func (a *API) logPrivilegedRoleRevalidationFailure(
	ctx context.Context,
	userID uint64,
	reason string,
	err error,
) {
	if a.logg == nil {
		return
	}
	attrs := []any{
		"event", "privileged_role_revalidation_failed",
		"user_id", userID,
		"reason", reason,
	}
	if err != nil {
		attrs = append(attrs, "err", err)
	}
	a.logg.ErrorContext(ctx, "privileged role revalidation failed", attrs...)
}

// requireAdmin permits either administrative role.
func (a *API) requireAdmin() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if role, _ := c.Get("callerRole").(string); !store.IsAdministrativeRole(role) {
				return handleForbiddenError(c, "admin access required")
			}
			return next(c)
		}
	}
}

// requireSuperAdmin rejects any caller whose role is not SUPERADMIN.
func (a *API) requireSuperAdmin() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if callerRole, _ := c.Get("callerRole").(string); !store.IsSuperadminRole(callerRole) {
				return handleForbiddenError(c, "superadmin access required")
			}
			return next(c)
		}
	}
}

// parseUserJWT validates a user JWT cookie value using the API's EdDSA public key.
func (a *API) parseUserJWT(tokenStr string) (*UserJWTClaims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &UserJWTClaims{},
		func(t *jwt.Token) (any, error) {
			if _, ok := t.Method.(*jwt.SigningMethodEd25519); !ok {
				return nil, errors.New("unexpected signing method")
			}
			return a.verifyingKey, nil
		},
	)
	if err != nil || !token.Valid {
		return nil, errors.New("invalid token")
	}
	claims, ok := token.Claims.(*UserJWTClaims)
	if !ok || claims.UserID == 0 || claims.IssuedAt == nil || claims.ExpiresAt == nil ||
		claims.IssuedAt.After(time.Now()) || !claims.ExpiresAt.After(claims.IssuedAt.Time) ||
		claims.ExpiresAt.Sub(claims.IssuedAt.Time) > userCookieDuration {
		return nil, errors.New("invalid claims")
	}
	return claims, nil
}

// getUserClaims extracts the caller's identity from context.
// Returns zero values for service-token callers.
func getUserClaims(c *echo.Context) (userID uint64, address, role string) {
	userID, _ = c.Get("callerUserID").(uint64)
	address, _ = c.Get("callerAddress").(string)
	role, _ = c.Get("callerRole").(string)
	return
}
