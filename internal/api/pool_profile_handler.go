package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

// updatePoolProfileHandler lets the current pool owner edit the mutable half of
// their catalog row. The current owner is read under a row lock in the same
// transaction as the write, so a concurrent ownership correction cannot leave
// a stale owner authorized. An administrator may edit any pool, including an
// imported row whose owner is not yet known.
func (a *API) updatePoolProfileHandler(c *echo.Context) error {
	address, handled, err := adminUserAddress(c)
	if handled || err != nil {
		return err
	}
	req, handled, err := a.bindPoolProfileRequest(c)
	if handled || err != nil {
		return err
	}

	_, callerAddress, callerRole := getUserClaims(c)
	ctx := c.Request().Context()
	identity, err := a.poolProfileListingIdentity(c, address, req.GeoLat, req.GeoLng)
	if err != nil {
		return listingReadError(c, err)
	}
	tx, err := a.beginListingWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	pool, err := a.store.LockPoolForProfileUpdate(ctx, tx, address)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return poolProfileNotFoundError(c)
		}
		return handlePostgresError(c, err)
	}
	if !a.callerMayManageRecord(ctx, tx, callerAddress, callerRole, pool.OwnerAddress) {
		allowed, err := a.mayManageRegionalLocation(c, tx, store.ListingPool, address, req.GeoLat, req.GeoLng, true)
		if err != nil {
			return regionalResourceError(c, err)
		}
		if !allowed {
			return handleForbiddenError(c, "only the pool owner or an authorized administrator may change its details")
		}
	}

	saved, editVersion, handled, err := a.savePoolProfile(c, ctx, tx, address, req, identity)
	if handled || err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}

	return respondPoolProfile(c, saved, editVersion)
}

// bindPoolProfileRequest keeps the owner and admin routes on one wire contract.
// handled reports that a 400 has already been written.
func (a *API) bindPoolProfileRequest(c *echo.Context) (apiresp.UpdatePoolProfileRequest, bool, error) {
	var req apiresp.UpdatePoolProfileRequest
	if err := c.Bind(&req); err != nil {
		return req, true, handleBindError(c, err)
	}
	if req.DisplayName != nil {
		trimmed := strings.TrimSpace(*req.DisplayName)
		req.DisplayName = &trimmed
	}
	if err := c.Validate(req); err != nil {
		return req, true, a.handleValidateError(c, err)
	}

	if (req.GeoLat == nil) != (req.GeoLng == nil) {
		return req, true, c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok:          false,
			ErrCode:     apiresp.ErrCodeValidationFailed,
			Description: "Validation failed: geoLat and geoLng must be provided together",
		})
	}
	return req, false, nil
}

// applyPoolProfile performs the normal profile validation and writes. A
// caller deciding whether to stage an edit runs this in a savepoint.
func (a *API) applyPoolProfile(
	c *echo.Context,
	ctx context.Context,
	tx pgx.Tx,
	current store.Pool,
	req apiresp.UpdatePoolProfileRequest,
) (store.Pool, bool, error) {
	address := current.Address
	if current.QuoterType != nil && *current.QuoterType == "oracle" {
		if req.UnitOfAccount != nil && (current.UnitOfAccount == nil || !strings.EqualFold(
			strings.Join(strings.Fields(*req.UnitOfAccount), " "), *current.UnitOfAccount,
		)) {
			return store.Pool{}, true, vocabularyConflictError(c, "the unit of account of an existing oracle pool cannot be changed")
		}
		// Older clients omit this metadata during unrelated edits. Preserve the
		// deployed oracle base instead of clearing it.
		req.UnitOfAccount = current.UnitOfAccount
	} else if req.UnitOfAccount != nil {
		unitOfAccount, handled, err := a.ensureUnitOfAccount(c, tx, *req.UnitOfAccount)
		if handled || err != nil {
			return store.Pool{}, true, err
		}
		req.UnitOfAccount = &unitOfAccount.Value
	}

	contacts, handled, err := protectResourceContacts(c,
		resourceContactFields{Email: current.Email, Phone: current.Phone, Website: current.Website},
		resourceContactFields{Email: req.Email, Phone: req.Phone, Website: req.Website},
		req.ClearContactFields,
	)
	if handled || err != nil {
		return store.Pool{}, handled, err
	}
	req.Email, req.Phone, req.Website = contacts.Email, contacts.Phone, contacts.Website

	// See saveVoucherProfile: only a non-empty override can collide, and the
	// pool's own address is excluded so an unchanged re-save is not a conflict.
	if req.DisplayName != nil && *req.DisplayName != "" {
		taken, err := a.store.PoolDisplayNameTaken(ctx, tx, *req.DisplayName, &address)
		if err != nil {
			return store.Pool{}, true, handlePostgresError(c, err)
		}
		if taken {
			return store.Pool{}, true,
				handleConflictError(c, "a pool with this name already exists")
		}
	}

	tags, handled, err := a.ensureTokenTags(c, tx, req.Tags)
	if handled || err != nil {
		return store.Pool{}, true, err
	}
	req.Tags = tags

	poolID, err := a.store.UpdatePoolProfile(ctx, tx, address, store.PoolProfile{
		DisplayName:   req.DisplayName,
		Description:   req.Description,
		UnitOfAccount: req.UnitOfAccount,
		Email:         req.Email,
		Website:       req.Website,
		Phone:         req.Phone,
		Terms:         req.Terms,
		LocationName:  req.LocationName,
		ImageURL:      req.ImageURL,
		BannerURL:     req.BannerURL,
		GeoLat:        req.GeoLat,
		GeoLng:        req.GeoLng,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.Pool{}, true, poolProfileNotFoundError(c)
		}
		return store.Pool{}, true, handlePostgresError(c, err)
	}

	if err := a.store.ReplacePoolTags(ctx, tx, poolID, tags); err != nil {
		return store.Pool{}, true, handlePostgresError(c, err)
	}

	pool, err := a.store.GetPoolByAddress(ctx, tx, address)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.Pool{}, true, poolProfileNotFoundError(c)
		}
		return store.Pool{}, true, handlePostgresError(c, err)
	}
	return pool, false, nil
}

func respondPoolProfile(c *echo.Context, pool store.Pool, editVersion string) error {
	setPrivateNoStore(c)
	result := map[string]any{"pool": pool}
	description := "Pool profile updated"
	if editVersion != "" {
		result["submittedEditVersion"] = editVersion
		description = "Pool listing changes submitted for review"
	}
	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok: true, Description: description, Result: result,
	})
}

func poolProfileNotFoundError(c *echo.Context) error {
	return c.JSON(http.StatusNotFound, apiresp.ErrResponse{
		Ok:          false,
		ErrCode:     apiresp.ErrCodeNotFound,
		Description: "pool not found",
	})
}
