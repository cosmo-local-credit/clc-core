package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

// updateVoucherDisplayNameHandler lets the current voucher owner correct the
// catalog label without redeploying the ERC20. It owns one field; the whole
// record is edited through updateVoucherProfileHandler.
func (a *API) updateVoucherDisplayNameHandler(c *echo.Context) error {
	address, handled, err := offeringVoucherParam(c)
	if handled || err != nil {
		return err
	}

	var req apiresp.UpdateVoucherDisplayNameRequest
	if err := c.Bind(&req); err != nil {
		return handleBindError(c, err)
	}
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if err := c.Validate(req); err != nil {
		return a.handleValidateError(c, err)
	}
	if req.DisplayName == "" {
		return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok:          false,
			ErrCode:     apiresp.ErrCodeValidationFailed,
			Description: "Validation failed: displayName must not be blank",
		})
	}

	_, callerAddress, callerRole := getUserClaims(c)
	ctx := c.Request().Context()
	tx, err := a.beginListingWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// The lock makes the authorization decision and the following write one
	// transaction. A concurrent ownership correction cannot leave a stale owner
	// authorized after their ownership has changed.
	voucher, err := a.store.LockVoucherForOfferingCreate(ctx, tx, address)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return offeringVoucherNotFoundError(c)
		}
		return handlePostgresError(c, err)
	}
	if !voucher.Active {
		return handleConflictError(c, "voucher is retired and its display name cannot be changed")
	}
	resource, err := a.store.RegionalResource(ctx, tx, store.ListingVoucher, address, a.chainID, false)
	if err != nil {
		return regionalResourceError(c, err)
	}
	if !a.callerMayManageRecord(ctx, tx, callerAddress, callerRole, voucher.OwnerAddress) {
		allowed, err := a.mayManageRegionalLocation(c, tx, store.ListingVoucher, address, resource.Lat, resource.Lng, true)
		if err != nil {
			return regionalResourceError(c, err)
		}
		if !allowed {
			return handleForbiddenError(c, "only the voucher owner or an authorized administrator may change its name")
		}
	}
	version, handled, err := a.saveRegionalEdit(c, tx, resource, regionalEditPayload{VoucherName: &req.DisplayName}, req.ListingEditVersion)
	if handled {
		return err
	}
	if err != nil {
		return regionalResourceError(c, err)
	}
	saved, err := a.store.GetAdminVoucherByAddress(ctx, tx, address)
	if err != nil {
		return regionalResourceError(c, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}

	a.marketMapCache.clear()
	setPrivateNoStore(c)
	saved.Email, saved.Phone, saved.Website = nil, nil, nil
	result := map[string]any{"voucher": saved.MarketVoucherDetail, "listingStatus": resource.Status}
	if version != "" {
		result["submittedEditVersion"] = version
	}
	return listingResult(c, result)
}
