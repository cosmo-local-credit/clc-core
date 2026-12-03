package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/cosmo-local-credit/clc-core/internal/safe"
	"github.com/cosmo-local-credit/clc-core/internal/store"
	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

func (a *API) freshListingSafe(ctx context.Context, address string) (*safe.State, error) {
	if a.safeReader == nil {
		return nil, errors.New("safe verification is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, safeReadTimeout)
	defer cancel()
	state, _, err := a.safeReader.ReadSafeLatest(ctx, common.HexToAddress(address))
	if err == nil && (state == nil || state.Threshold < 1 || state.Threshold > len(state.Owners)) {
		err = safe.ErrNotSafe
	}
	return state, err
}

// Fetch strong signer evidence only when a grant could apply and before taking
// database locks. The locked policy check re-reads grants and proves this is
// still the Pool's owner address. A projection or RPC failure cannot grant an
// exemption.
func (a *API) poolListingIdentity(c *echo.Context, owner string, lat, lng *float64) store.ListingIdentity {
	return a.regionalListingIdentity(c, store.ListingPool, owner, lat, lng)
}

func (a *API) regionalListingIdentity(c *echo.Context, kind store.ListingKind, owner string, lat, lng *float64) store.ListingIdentity {
	identity := store.ListingIdentity{Actor: regionActor(c), ChainID: a.chainID, Owner: owner}
	if identity.Actor.ID == 0 || !common.IsHexAddress(owner) || strings.EqualFold(identity.Actor.Address, owner) ||
		a.safeReader == nil || lat == nil || lng == nil {
		return identity
	}
	ctx := c.Request().Context()
	eligible, err := a.store.MayUseRegionalListingTrust(ctx, kind, *lat, *lng, identity)
	if err != nil || !eligible {
		return identity
	}
	state, err := a.freshListingSafe(ctx, owner)
	if err == nil && slices.Contains(state.Owners, common.HexToAddress(identity.Actor.Address)) {
		identity.VerifiedSafe = owner
	}
	return identity
}

func (a *API) addAdminRegionTrust(c *echo.Context) error {
	privateRegionResponse(c)
	id, ok := parseRegionID(c)
	if !ok {
		return invalidRegionRequest(c, "invalid region ID")
	}
	var req struct {
		Kind    string `json:"kind"`
		Address string `json:"address"`
	}
	if err := readRegionBody(c, &req); err != nil {
		return invalidRegionBody(c, err)
	}
	if !common.IsHexAddress(req.Address) || common.HexToAddress(req.Address) == (common.Address{}) {
		return invalidRegionRequest(c, "a valid wallet or Safe address is required")
	}
	address := common.HexToAddress(req.Address).Hex()
	change := store.RegionTrustChange{}
	switch req.Kind {
	case "account":
		change.Account = address
	case "safe":
		ctx := c.Request().Context()
		if err := a.store.CheckRegionAuthority(ctx, regionActor(c)); err != nil {
			return regionResponseError(c, err)
		}
		if _, err := a.freshListingSafe(ctx, address); err != nil {
			if errors.Is(err, safe.ErrNotSafe) {
				return invalidRegionRequest(c, "the address is not a verified Safe on this chain")
			}
			return handleConflictError(c, "Safe verification is unavailable. Try again.")
		}
		change.VerifiedSafe, change.ChainID = address, a.chainID
	default:
		return invalidRegionRequest(c, "choose an account or a Safe")
	}
	return a.writeRegionTrust(c, id, change)
}

func (a *API) removeAdminRegionTrust(c *echo.Context) error {
	privateRegionResponse(c)
	id, ok := parseRegionID(c)
	grant, err := strconv.ParseInt(c.Param("grant"), 10, 64)
	if !ok || err != nil || grant <= 0 {
		return invalidRegionRequest(c, "invalid region or trusted-account ID")
	}
	return a.writeRegionTrust(c, id, store.RegionTrustChange{RemoveID: grant})
}

func (a *API) writeRegionTrust(c *echo.Context, id int64, change store.RegionTrustChange) error {
	ctx := c.Request().Context()
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	region, err := a.store.SetRegionTrust(ctx, tx, regionActor(c), id, change)
	if errors.Is(err, pgx.ErrNoRows) {
		return c.NoContent(http.StatusNotFound)
	}
	if err != nil {
		return regionResponseError(c, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return listingResult(c, map[string]any{"region": region})
}

func (a *API) recordPoolListingTrust(c *echo.Context, tx pgx.Tx, actor store.RegionActor, preview store.ListingPreview, ref string) (bool, error) {
	if len(preview.Trust) == 0 {
		return false, nil
	}
	ctx := c.Request().Context()
	if _, err := a.store.ListingActorRole(ctx, tx, actor, true); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return true, handleConflictError(c, "The trusted account is no longer active. Refresh and try again.")
		}
		return true, err
	}
	err := a.store.RecordListingTrustUse(ctx, tx, actor.ID, preview, ref)
	return err != nil, err
}

func (a *API) prepareVoucherListingTrust(c *echo.Context, address string, lat, lng *float64) error {
	if lat == nil || lng == nil || a.safeReader == nil {
		return nil
	}
	owner, err := a.store.VoucherListingOwner(c.Request().Context(), a.chainID, address)
	if err != nil {
		return err
	}
	identity := a.regionalListingIdentity(c, store.ListingVoucher, listingOwner(owner), lat, lng)
	c.Set("regionalVoucherVerifiedSafe", identity.VerifiedSafe)
	return nil
}
