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

// updateVoucherProfileHandler lets the current voucher owner edit the whole
// off-chain record their deploy wrote — the same fields the create flow asked
// for, on the same assign-all terms as the admin route. Chain facts (contract
// name, symbol, decimals, owner) stay out of it. Display name and display
// symbol are independent off-chain labels.
//
// Authorization is the offering rule: the locked voucher row's current owner,
// or an administrator. Locking and writing in one transaction means an ownership
// correction landing mid-request cannot leave a stale owner authorized.
func (a *API) updateVoucherProfileHandler(c *echo.Context) error {
	address, handled, err := offeringVoucherParam(c)
	if handled || err != nil {
		return err
	}
	req, handled, err := a.bindVoucherProfileRequest(c)
	if handled || err != nil {
		return err
	}
	if req.DisplayName != nil {
		trimmed := strings.TrimSpace(*req.DisplayName)
		req.DisplayName = &trimmed
	}

	_, callerAddress, callerRole := getUserClaims(c)
	if err := a.prepareVoucherListingTrust(c, address, req.GeoLat, req.GeoLng); err != nil {
		return regionalResourceError(c, err)
	}
	ctx := c.Request().Context()
	tx, err := a.beginListingWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	voucher, err := a.store.LockVoucherForOfferingCreate(ctx, tx, address)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return offeringVoucherNotFoundError(c)
		}
		return handlePostgresError(c, err)
	}
	if !voucher.Active {
		return handleConflictError(c, "voucher is retired and its details cannot be changed")
	}
	if !a.callerMayManageRecord(ctx, tx, callerAddress, callerRole, voucher.OwnerAddress) {
		ok, err := a.mayManageRegionalLocation(c, tx, store.ListingVoucher, address, req.GeoLat, req.GeoLng, true)
		if err != nil {
			return regionalResourceError(c, err)
		}
		if !ok {
			return handleForbiddenError(c, "only the voucher owner or an authorized administrator may change this voucher's details")
		}
	}

	return a.saveRegionalVoucherProfile(c, tx, address, req)

}

// bindVoucherProfileRequest decodes and validates a profile write. `handled`
// reports that a 400 has already been written.
func (a *API) bindVoucherProfileRequest(c *echo.Context) (apiresp.UpdateVoucherProfileRequest, bool, error) {
	var req apiresp.UpdateVoucherProfileRequest
	if err := c.Bind(&req); err != nil {
		return req, true, handleBindError(c, err)
	}
	if err := c.Validate(req); err != nil {
		return req, true, a.handleValidateError(c, err)
	}
	var valid bool
	req.DisplaySymbol, valid = normalizeDisplaySymbol(req.DisplaySymbol)
	if !valid {
		return req, true, invalidDisplaySymbol(c)
	}

	// A label without coordinates, or coordinates without a label, describes a
	// place nobody can point at. vouchers_geo_valid backstops this at the
	// database, but a 400 names the field the caller got wrong.
	if (req.GeoLat == nil) != (req.GeoLng == nil) {
		return req, true, c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok:          false,
			ErrCode:     apiresp.ErrCodeValidationFailed,
			Description: "Validation failed: geoLat and geoLng must be provided together",
		})
	}
	return req, false, nil
}

// saveVoucherProfile writes a validated profile inside the caller's transaction
// and reads the complete authenticated detail row back so the response can seed
// the caller's private cache. `handled` reports that an error response has
// already been written.
//
// The read-back is also what proves the write landed as intended — the update
// statement returns an id, not a row, and `get-market-voucher-by-address`
// filters on `v.active`, so an inactive voucher 404s here after a successful
// update rather than reporting a save the catalog will not serve.
func (a *API) saveVoucherProfile(
	c *echo.Context,
	ctx context.Context,
	tx pgx.Tx,
	address string,
	req apiresp.UpdateVoucherProfileRequest,
) (store.MarketVoucherDetail, bool, error) {
	current, err := a.store.GetAdminVoucherByAddress(ctx, tx, address)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.MarketVoucherDetail{}, true, voucherProfileNotFoundError(c)
		}
		return store.MarketVoucherDetail{}, true, handlePostgresError(c, err)
	}
	contacts, handled, err := protectResourceContacts(c,
		resourceContactFields{Email: current.Email, Phone: current.Phone, Website: current.Website},
		resourceContactFields{Email: req.Email, Phone: req.Phone, Website: req.Website},
		req.ClearContactFields,
	)
	if handled || err != nil {
		return store.MarketVoucherDetail{}, handled, err
	}
	req.Email, req.Phone, req.Website = contacts.Email, contacts.Phone, contacts.Website

	// An omitted or cleared display name falls back to the immutable contract
	// name, which is already unique enough to have deployed; only a new override
	// can collide. The voucher's own address is excluded so re-saving the profile
	// without touching the name is never a conflict.
	if req.DisplayName != nil && *req.DisplayName != "" {
		taken, err := a.store.VoucherDisplayNameTaken(ctx, tx, *req.DisplayName, &address)
		if err != nil {
			return store.MarketVoucherDetail{}, true, handlePostgresError(c, err)
		}
		if taken {
			return store.MarketVoucherDetail{}, true,
				handleConflictError(c, "a voucher with this name already exists")
		}
	}

	tags, handled, err := a.ensureTokenTags(c, tx, req.Tags)
	if handled || err != nil {
		return store.MarketVoucherDetail{}, true, err
	}
	req.Tags = tags
	if req.VoucherUoa != nil {
		unitOfAccount, handled, err := a.ensureUnitOfAccount(c, tx, *req.VoucherUoa)
		if handled || err != nil {
			return store.MarketVoucherDetail{}, true, err
		}
		req.VoucherUoa = &unitOfAccount.Value
	}

	voucherID, err := a.store.UpdateVoucherProfile(ctx, tx, address, store.VoucherProfile{
		DisplayName:   req.DisplayName,
		DisplaySymbol: req.DisplaySymbol,
		Description:   req.Description,
		VoucherUOA:    req.VoucherUoa,
		VoucherValue:  req.VoucherValue,
		Email:         req.Email,
		Website:       req.Website,
		Phone:         req.Phone,
		Terms:         req.Terms,
		LocationName:  req.LocationName,
		GeoLat:        req.GeoLat,
		GeoLng:        req.GeoLng,
		IconURL:       req.IconURL,
		BannerURL:     req.BannerURL,
		MarkerIcon:    req.MarkerIcon,
		MarkerColor:   req.MarkerColor,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.MarketVoucherDetail{}, true, voucherProfileNotFoundError(c)
		}
		return store.MarketVoucherDetail{}, true, handlePostgresError(c, err)
	}

	if err := a.store.ReplaceVoucherTags(ctx, tx, voucherID, tags); err != nil {
		return store.MarketVoucherDetail{}, true, handlePostgresError(c, err)
	}

	voucher, err := a.store.GetAdminVoucherByAddress(ctx, tx, address)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return store.MarketVoucherDetail{}, true, voucherProfileNotFoundError(c)
		}
		return store.MarketVoucherDetail{}, true, handlePostgresError(c, err)
	}
	return voucher.MarketVoucherDetail, false, nil
}

func voucherProfileNotFoundError(c *echo.Context) error {
	return c.JSON(http.StatusNotFound, apiresp.ErrResponse{
		Ok:          false,
		ErrCode:     apiresp.ErrCodeNotFound,
		Description: "voucher not found",
	})
}

func (a *API) saveRegionalVoucherProfile(c *echo.Context, tx pgx.Tx, address string, payload apiresp.UpdateVoucherProfileRequest) error {
	ctx := c.Request().Context()
	resource, err := a.store.RegionalResource(ctx, tx, store.ListingVoucher, address, a.chainID, false)
	if err != nil {
		return regionalResourceError(c, err)
	}
	version, handled, err := a.saveRegionalEdit(c, tx, resource, regionalEditPayload{Voucher: &payload}, payload.ListingEditVersion)
	if handled {
		return err
	}
	if err != nil {
		return regionalResourceError(c, err)
	}
	voucher, err := a.store.GetAdminVoucherByAddress(ctx, tx, address)
	if err != nil {
		return regionalResourceError(c, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	a.marketMapCache.clear()
	setPrivateNoStore(c)
	result := map[string]any{"voucher": voucher.MarketVoucherDetail, "listingStatus": resource.Status}
	if version != "" {
		result["submittedEditVersion"] = version
	}
	return listingResult(c, result)
}
