package api

import (
	"errors"
	"net/http"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

func setPrivateNoStore(c *echo.Context) {
	c.Response().Header().Set("Cache-Control", "private, no-store")
}

// voucherInfoHandler returns contact-bearing voucher metadata only after the
// caller has established a user session. Active vouchers are available to any
// signed-in user; retired rows retain their owner-or-administrator boundary.
func (a *API) voucherInfoHandler(c *echo.Context) error {
	address, handled, err := adminUserAddress(c)
	if handled || err != nil {
		return err
	}
	ctx := c.Request().Context()
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	voucher, err := a.store.GetAdminVoucherByAddress(ctx, tx, address)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return voucherProfileNotFoundError(c)
		}
		return handlePostgresError(c, err)
	}
	if !voucher.Active || !voucher.ListingStatus.Public() {
		_, callerAddress, callerRole := getUserClaims(c)
		if !a.callerMayManageRecord(ctx, tx, callerAddress, callerRole, voucher.OwnerAddress) {
			ok, err := a.mayManageRegionalLocation(c, tx, store.ListingVoucher, address, nil, nil, false)
			if err != nil {
				return regionalResourceError(c, err)
			}
			if !ok {
				return voucherProfileNotFoundError(c)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return handlePostgresError(c, err)
	}

	result := map[string]any{"voucher": voucher.MarketVoucherDetail, "listingStatus": voucher.ListingStatus}
	_, _, role := getUserClaims(c)
	if a.chainID > 0 && voucher.ChainID == a.chainID && hasActiveVoucherHolderSession(c) &&
		(store.IsAdministrativeRole(role) || store.IsRegionalAdminRole(role)) {
		// This hint is independent of access to the info response. Do the
		// live ownership check after releasing the metadata transaction.
		_, err := a.authorizeVoucherHolders(ctx, voucher.Address, regionActor(c), role)
		if err != nil && !errors.Is(err, errVoucherHolderAccessDenied) {
			a.logg.WarnContext(ctx, "voucher holder capability unavailable", "voucher", voucher.Address, "err", err)
		}
		result["canViewHolders"] = err == nil
	}
	setPrivateNoStore(c)
	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok: true, Description: "Voucher information",
		Result: result,
	})
}

// poolInfoHandler applies the same visibility rule as voucherInfoHandler to a
// pool's complete catalog record.
func (a *API) poolInfoHandler(c *echo.Context) error {
	address, handled, err := adminUserAddress(c)
	if handled || err != nil {
		return err
	}
	ctx := c.Request().Context()
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	pool, err := a.store.GetPoolByAddress(ctx, tx, address)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return poolProfileNotFoundError(c)
		}
		return handlePostgresError(c, err)
	}
	if !pool.PubliclyListed() {
		_, callerAddress, callerRole := getUserClaims(c)
		inScope, err := a.mayManageRegionalLocation(c, tx, store.ListingPool, address, nil, nil, false)
		if err != nil {
			return regionalResourceError(c, err)
		}
		if !inScope && !a.callerMayManageRecord(ctx, tx, callerAddress, callerRole, pool.OwnerAddress) {
			if pool.ListingStatus.Public() {
				return poolProfileNotFoundError(c)
			}
			actor := regionActor(c)
			role, err := a.store.ListingActorRole(ctx, tx, actor, false)
			if err != nil {
				return listingReadError(c, err)
			}
			review, err := a.store.CurrentPoolListingReview(ctx, tx, pool.ID)
			if err != nil {
				return listingReadError(c, err)
			}
			canReview, err := a.store.CanReviewListing(ctx, tx, actor, role, review)
			if err != nil {
				return err
			}
			if !canReview {
				return poolProfileNotFoundError(c)
			}
			pool.Email, pool.Phone, pool.Website = nil, nil, nil
		}
	}
	version, err := a.visiblePoolEditVersion(c, tx, pool)
	if err != nil {
		return listingReadError(c, err)
	}
	result := map[string]any{"pool": pool}
	if version != "" {
		result["listingEditVersion"] = version
	}

	if err := tx.Commit(ctx); err != nil {
		return handlePostgresError(c, err)
	}

	setPrivateNoStore(c)
	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok: true, Description: "Pool information",
		Result: result,
	})
}

type (
	wantContactResponse struct {
		Text  *string `json:"text,omitempty"`
		Email *string `json:"email,omitempty"`
		Phone *string `json:"phone,omitempty"`
	}
)

// wantContactHandler exposes only the contact methods the Want creator selected
// and only while the Want is publicly active.
func (a *API) wantContactHandler(c *echo.Context) error {
	id, err := wantIDParam(c)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	want, err := a.store.GetWant(ctx, tx, id, nil)
	if err != nil {
		return handlePostgresError(c, err)
	}
	if want == nil {
		return wantNotFound(c)
	}
	if err := tx.Commit(ctx); err != nil {
		return handlePostgresError(c, err)
	}

	var contact *wantContactResponse
	if want.ContactText != nil || want.Email != nil || want.Phone != nil {
		contact = &wantContactResponse{
			Text: want.ContactText, Email: want.Email, Phone: want.Phone,
		}
	}
	setPrivateNoStore(c)
	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok: true, Description: "Want contact",
		Result: map[string]any{"contact": contact},
	})
}
