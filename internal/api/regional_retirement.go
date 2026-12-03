package api

import (
	"errors"
	"net/http"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

func (a *API) manageRegionalRetirement(c *echo.Context, kind store.ListingKind, ref string, retiring bool) error {
	body, err := retirementReason(c, true)
	if err != nil {
		return err
	}
	if kind != store.ListingVoucher && body.DisplaySymbol != nil {
		return invalidRegionRequest(c, "a replacement symbol applies only to vouchers")
	}
	ctx, actor := c.Request().Context(), regionActor(c)
	tx, err := a.beginListingWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	financial := kind == store.ListingPool || kind == store.ListingVoucher
	// Financial restore must take the creator's quota locks before the
	// resource lock, the same order as in the existing console action.
	record, err := a.store.RegionalResource(ctx, tx, kind, ref, a.chainID, !financial || retiring)
	if err != nil {
		return regionalResourceError(c, err)
	}
	role, err := a.store.ListingActorRole(ctx, tx, actor, false)
	if err != nil {
		return regionalResourceError(c, err)
	}
	allowed, err := a.regionalStaffMayManage(ctx, tx, actor, role, record)
	if !allowed && err == nil {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return regionalResourceError(c, err)
	}

	// A repeated action has no state to change. In particular, a stale
	// retirement request must not lock the actor or compete with a restore
	// that needs this resource's quota owner first.
	if record.Active != retiring {
		return listingResult(c, map[string]any{"resourceRef": record.Ref})
	}

	var changed bool
	if financial && !retiring {
		if kind == store.ListingVoucher {
			symbol, valid := normalizeDisplaySymbol(body.DisplaySymbol)
			if !valid {
				return invalidDisplaySymbol(c)
			}
			changed, err = a.store.RestoreVoucherWithinLimitsWithSymbolChanged(ctx, tx, record.Ref, symbol)
			if errors.Is(err, store.ErrVoucherDisplaySymbolRequired) {
				return c.JSON(http.StatusConflict, apiresp.ErrResponse{
					Ok: false, ErrCode: apiresp.ErrCodeConflict, Description: err.Error(),
					Result: map[string]any{"field": "displaySymbol"},
				})
			}
		} else {
			changed, err = a.store.RestorePoolWithinLimitsChanged(ctx, tx, record.Ref)
		}
		if err != nil {
			return handleResourceLimitError(c, err)
		}
		record, err = a.store.RegionalResource(ctx, tx, kind, ref, a.chainID, true)
		if err != nil {
			return regionalResourceError(c, err)
		}
	}
	// Financial restoration has already acquired quota, resource and cache
	// revision locks in the existing order. An authoritative reread avoids
	// waiting on an actor row held by a concurrent retirement.
	role, err = a.store.ListingActorRole(ctx, tx, actor, !financial || retiring)
	if err != nil {
		return regionalResourceError(c, err)
	}
	allowed, err = a.regionalStaffMayManage(ctx, tx, actor, role, record)
	if !allowed && err == nil {
		err = pgx.ErrNoRows
	}
	if err != nil {
		return regionalResourceError(c, err)
	}

	if financial {
		resource, err := store.GetRetirementResource(ctx, tx, string(kind), record.Ref, a.chainID, false)
		if err != nil {
			return regionalResourceError(c, err)
		}
		if retiring {
			if _, handled, err := a.retireFinancialResource(c, tx, resource, body); handled || err != nil {
				return err
			}
			changed = resource.Active
		} else if changed {
			if err := store.InsertRetirementEvent(ctx, tx, resource, nil, "restored", actor.Address, body.Reason); err != nil {
				return err
			}
		}
		if changed {
			if err := a.store.BumpPoolListingVisibility(ctx, tx); err != nil {
				return err
			}
		}
	} else {
		if !retiring && !record.Active && kind == store.ListingWant {
			// A restored, still-open Want consumes the creator's quota.
			want, err := a.store.GetWantForEdit(ctx, tx, record.ID)
			if err != nil {
				return regionalResourceError(c, err)
			}
			if want != nil && (want.State == "active" || want.State == "scheduled") {
				if err := a.store.CheckUserResourceLimit(ctx, tx, want.OwnerUserID, "wants"); err != nil {
					return handleResourceLimitError(c, err)
				}
			}
		}
		if !retiring && !record.Active && kind == store.ListingCatalog && record.Owner != nil {
			owner, err := a.store.GetUserByAddress(ctx, tx, *record.Owner)
			if err != nil {
				return regionalResourceError(c, err)
			}
			if err := a.store.CheckUserResourceLimit(ctx, tx, owner.ID, "catalogs"); err != nil {
				return handleResourceLimitError(c, err)
			}
		}
		if err := a.store.SetRegionalRetired(ctx, tx, record, actor.ID, retiring, body.Reason); err != nil {
			return regionalResourceError(c, err)
		}
		changed = record.Active == retiring
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if changed {
		a.marketMapCache.clear()
	}
	return listingResult(c, map[string]any{"resourceRef": record.Ref})
}
