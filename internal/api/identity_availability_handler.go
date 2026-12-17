package api

import (
	"net/http"
	"strings"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/ethereum/go-ethereum/common"
	"github.com/labstack/echo/v5"
	"golang.org/x/text/unicode/norm"
)

// Older clients may send contacts alongside a username. Only check the name.
func (a *API) identityAvailabilityHandler(c *echo.Context) error {
	username := norm.NFC.String(strings.TrimSpace(c.QueryParam("username")))
	if username == "" || !store.ValidUsername(username) {
		return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			ErrCode: apiresp.ErrCodeValidationFailed, Description: "A valid username is required",
		})
	}

	ctx := c.Request().Context()
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	taken, err := a.store.IdentityAvailability(ctx, tx, username, a.sessionOwnerKey(c))
	if err != nil {
		return handlePostgresError(c, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}

	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok:          true,
		Description: "Identity availability",
		Result:      map[string]any{"username": map[string]bool{"available": !taken}},
	})
}

// sessionOwnerKey is the session cookie's address, lowercased the way
// identity_claims keys a user, or nil for a guest. Resolved like
// webAuthnCredentialsHandler: from the cookie only, never a service bearer, and
// a cookie that does not verify is a guest rather than an error.
func (a *API) sessionOwnerKey(c *echo.Context) *string {
	cookie, err := c.Cookie(userCookieName(c))
	if err != nil || cookie.Value == "" {
		return nil
	}
	token, err := a.parseUserJWT(cookie.Value)
	if err != nil || !common.IsHexAddress(token.EthereumAddress) {
		return nil
	}
	owner := strings.ToLower(common.HexToAddress(token.EthereumAddress).Hex())
	return &owner
}
