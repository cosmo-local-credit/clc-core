package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

func (a *API) poolListingPreviewHandler(c *echo.Context) error {
	setPrivateNoStore(c)
	var req struct {
		Kind        store.ListingKind `json:"kind"`
		ResourceRef string            `json:"resourceRef"`
		GeoLat      *float64          `json:"geoLat"`
		GeoLng      *float64          `json:"geoLng"`
		PoolAddress string            `json:"poolAddress"`
		Owner       string            `json:"owner"`
	}
	if err := readRegionBody(c, &req); err != nil {
		return invalidRegionBody(c, err)
	}
	if req.Kind != "" && req.Kind != store.ListingPool {
		if req.PoolAddress != "" {
			return invalidRegionRequest(c, "a Pool address applies only to Pools")
		}
		return a.previewRegionalListing(c, req.Kind, req.ResourceRef, req.Owner, req.GeoLat, req.GeoLng)
	}
	if req.PoolAddress != "" && (!common.IsHexAddress(req.PoolAddress) || req.Owner != "") {
		return invalidRegionRequest(c, "provide the existing Pool address or the new owner")
	}
	if req.Owner != "" && !common.IsHexAddress(req.Owner) {
		return invalidRegionRequest(c, "invalid Pool owner address")
	}
	ctx := c.Request().Context()
	var identity store.ListingIdentity
	if req.PoolAddress == "" {
		owner := req.Owner
		if owner == "" {
			owner = regionActor(c).Address
		}
		identity = a.poolListingIdentity(c, owner, req.GeoLat, req.GeoLng)
	} else {
		var err error
		identity, err = a.poolProfileListingIdentity(c, req.PoolAddress, req.GeoLat, req.GeoLng)
		if err != nil {
			return listingReadError(c, err)
		}
	}
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var source *store.Pool
	if req.PoolAddress != "" {
		pool, err := a.store.GetPoolByAddress(ctx, tx, req.PoolAddress)
		if err != nil {
			return listingReadError(c, err)
		}
		_, address, role := getUserClaims(c)
		if pool.ChainID != a.chainID {
			return poolProfileNotFoundError(c)
		}
		if !a.callerMayManageRecord(ctx, tx, address, role, pool.OwnerAddress) {
			ok, err := a.mayManageRegionalLocation(c, tx, store.ListingPool, req.PoolAddress, nil, nil, false)
			if err != nil {
				return regionalResourceError(c, err)
			}
			if !ok {
				return poolProfileNotFoundError(c)
			}
		}
		source = &pool
		identity.Owner = listingOwner(pool.OwnerAddress)
		if !pool.ListingStatus.Public() {
			identity = store.ListingIdentity{}
		}
	}
	preview, err := a.store.PreviewPoolListingFor(ctx, tx, req.GeoLat, req.GeoLng, identity, source)
	if errors.Is(err, store.ErrListingPin) {
		return invalidRegionRequest(c, err.Error())
	}
	if err != nil {
		return err
	}
	return listingResult(c, map[string]any{"preview": preview})
}

func listingResult(c *echo.Context, result map[string]any) error {
	return c.JSON(http.StatusOK, apiresp.OKResponse{Ok: true, Result: result})
}

func listingPreviewConflict(c *echo.Context, preview store.ListingPreview) error {
	setPrivateNoStore(c)
	return c.JSON(http.StatusConflict, map[string]any{
		"ok": false, "code": "LISTING_POLICY_CHANGED", "description": "The listing approval requirement changed. Review it and try again.",
		"listingPreview": preview,
	})
}

func listingPreviewMatches(preview store.ListingPreview, version string) bool {
	return version == preview.PolicyVersion || (version == "" && preview.Policy == store.ListingAutomatic && len(preview.Trust) == 0)
}

func (a *API) listingReviewsHandler(c *echo.Context) error {
	setPrivateNoStore(c)
	view := c.QueryParam("view")
	if view == "count" {
		count, err := a.store.RegionalListingPendingCount(c.Request().Context(), regionActor(c))
		if err != nil {
			return handlePostgresError(c, err)
		}
		return listingResult(c, map[string]any{"count": count})
	}
	if view != "" && view != "queue" && view != "outcomes" {
		return invalidRegionRequest(c, "unknown listing review view")
	}
	var before int64
	if value := c.QueryParam("before"); value != "" {
		var err error
		before, err = strconv.ParseInt(value, 10, 64)
		if err != nil || before < 1 {
			return invalidRegionRequest(c, "invalid listing review cursor")
		}
	}
	const pageSize = 20
	var reviews []store.ListingReview
	var err error
	if c.QueryParam("allKinds") == "true" {
		reviews, err = a.store.RegionalListingFeed(c.Request().Context(), regionActor(c), view == "outcomes", before, pageSize+1, a.chainID)
	} else {
		reviews, err = a.store.PoolListingReviews(c.Request().Context(), regionActor(c), view == "outcomes", before, pageSize+1)
	}
	if err != nil {
		return err
	}
	if reviews == nil {
		reviews = []store.ListingReview{}
	}
	var next *string
	if len(reviews) > pageSize {
		reviews = reviews[:pageSize]
		next = &reviews[pageSize-1].ID
	}
	return listingResult(c, map[string]any{"reviews": reviews, "next": next})
}

// Listing data need not be available through any administrative endpoint. Raw
// addresses and old session claims grant neither a review read nor a decision.
func (a *API) poolListingReviewHandler(c *echo.Context) error {
	return a.poolListingReview(c, "")
}

func (a *API) poolListingDecisionHandler(c *echo.Context) error {
	return a.poolListingReview(c, "decide")
}

func (a *API) poolListingResubmitHandler(c *echo.Context) error {
	return a.poolListingReview(c, "resubmit")
}

func (a *API) poolListingDiscardHandler(c *echo.Context) error {
	return a.poolListingReview(c, "discard")
}

func (a *API) poolListingReview(c *echo.Context, action string) error {
	setPrivateNoStore(c)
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

	if action != "" {
		if err := a.store.LockListingPolicy(ctx, tx); err != nil {
			return err
		}
		if _, err := a.store.LockPoolForProfileUpdate(ctx, tx, address); err != nil {
			return listingReadError(c, err)
		}
	}
	actor := regionActor(c)
	role, err := a.store.ListingActorRole(ctx, tx, actor, action != "")
	if err != nil {
		return listingReadError(c, err)
	}
	pool, err := a.store.GetPoolByAddress(ctx, tx, address)
	if err != nil {
		return listingReadError(c, err)
	}
	if pool.ChainID != a.chainID {
		return poolProfileNotFoundError(c)
	}
	review, err := a.store.CurrentPoolListingReview(ctx, tx, pool.ID)
	if err != nil {
		return listingReadError(c, err)
	}
	reviewer, err := a.store.CanReviewListing(ctx, tx, actor, role, review)
	if err != nil {
		return err
	}
	owner := a.isListingPoolOwner(ctx, tx, actor.Address, pool.OwnerAddress)
	submitted := review.SubmittedBy != nil && *review.SubmittedBy == actor.ID
	if !reviewer && !owner {
		return poolProfileNotFoundError(c)
	}
	selfReview := owner || submitted
	canDecide := reviewer && pool.Active && review.Status == store.ListingPending
	canResubmit := owner && pool.Active && review.Status == store.ListingDenied && review.Action == store.ListingNew
	canDiscard := (owner || store.IsAdministrativeRole(role) || reviewer && submitted) && review.Action == store.ListingEdit

	switch action {
	case "decide":
		if !reviewer {
			return poolProfileNotFoundError(c)
		}
		if !canDecide {
			return handleConflictError(c, store.ErrListingRevision.Error())
		}
		if handled, err := a.decidePoolListing(c, tx, pool, actor.ID, review, selfReview); handled || err != nil {
			return err
		}
	case "resubmit":
		if !owner {
			return poolProfileNotFoundError(c)
		}
		if !canResubmit {
			return handleConflictError(c, store.ErrListingRevision.Error())
		}
		if handled, err := a.resubmitPoolListing(c, tx, pool, actor.ID, review); handled || err != nil {
			return err
		}
	case "discard":
		if !canDiscard {
			return poolProfileNotFoundError(c)
		}
		var req struct {
			Version string `json:"version"`
		}
		if err := readRegionBody(c, &req); err != nil {
			return invalidRegionBody(c, err)
		}
		if err := a.store.DiscardPoolEditProposal(ctx, tx, pool.ID, req.Version); err != nil {
			if errors.Is(err, store.ErrListingRevision) {
				return handleConflictError(c, err.Error())
			}
			return err
		}
	default:
		var preview *store.ListingPreview
		var proposed *store.PoolEditProposal
		if review.Action == store.ListingEdit {
			reviewID, err := strconv.ParseInt(review.ID, 10, 64)
			if err != nil {
				return err
			}
			proposal, _, err := a.store.CurrentPoolEditProposal(ctx, tx, reviewID)
			if err != nil {
				return listingReadError(c, err)
			}
			proposed = &proposal
		}
		if canResubmit {
			current, err := a.store.PreviewPoolListing(ctx, tx, pool.GeoLat, pool.GeoLng)
			if err != nil {
				return err
			}
			preview = &current
		}
		// Include only catalog metadata. Contact information is not a reviewer
		// permission and remains on the independently protected info endpoint.
		pool.Email, pool.Phone, pool.Website = nil, nil, nil
		return listingResult(c, map[string]any{
			"pool": pool, "review": review, "canDecide": canDecide, "canResubmit": canResubmit,
			"selfReview": selfReview, "preview": preview, "proposed": proposed, "canDiscard": canDiscard,
		})
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if action == "decide" && review.Action == store.ListingNew {
		a.marketMapCache.clear()
	}
	return listingResult(c, map[string]any{"address": pool.Address, "resourceRef": pool.Address})
}

func (a *API) isListingPoolOwner(ctx context.Context, tx pgx.Tx, viewer string, owner *string) bool {
	return owner != nil && strings.EqualFold(*owner, a.actingOwner(ctx, tx, viewer, owner))
}

func listingReadError(c *echo.Context, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return poolProfileNotFoundError(c)
	}
	return handlePostgresError(c, err)
}

func (a *API) decidePoolListing(c *echo.Context, tx pgx.Tx, pool store.Pool, actorID uint64, review store.ListingReview, selfReview bool) (bool, error) {
	var req struct {
		Version           string              `json:"version"`
		Status            store.ListingStatus `json:"status"`
		Reason            string              `json:"reason"`
		ConfirmSelfReview bool                `json:"confirmSelfReview"`
	}
	if err := readRegionBody(c, &req); err != nil {
		return true, invalidRegionBody(c, err)
	}
	if req.Version != review.ID {
		return true, handleConflictError(c, store.ErrListingRevision.Error())
	}
	req.Reason = strings.TrimSpace(req.Reason)
	switch req.Status {
	case store.ListingApproved:
		if selfReview && !req.ConfirmSelfReview {
			return true, handleConflictError(c, "confirm approval of your own listing")
		}
		req.Reason = ""
	case store.ListingDenied:
		if req.Reason == "" || utf8.RuneCountInString(req.Reason) > 500 || strings.ContainsRune(req.Reason, 0) {
			return true, invalidRegionRequest(c, "a denial reason of 1 to 500 characters is required")
		}
	default:
		return true, invalidRegionRequest(c, "decision must approve or deny a listing")
	}
	id, err := strconv.ParseInt(review.ID, 10, 64)
	if err != nil {
		return true, err
	}
	ctx := c.Request().Context()
	if review.Action == store.ListingEdit {
		if req.Status == store.ListingApproved {
			if handled, err := a.applyReviewedPoolEdit(c, ctx, tx, pool, id); handled || err != nil {
				return handled, err
			}
		}
		err = a.store.DecidePoolEdit(ctx, tx, pool.ID, id, actorID, req.Status, req.Reason, selfReview)
	} else {
		err = a.store.DecidePoolListing(ctx, tx, pool.ID, id, actorID, req.Status, req.Reason, selfReview)
	}
	if errors.Is(err, store.ErrListingRevision) {
		return true, handleConflictError(c, err.Error())
	}
	return err != nil, err
}

func (a *API) resubmitPoolListing(c *echo.Context, tx pgx.Tx, pool store.Pool, actorID uint64, review store.ListingReview) (bool, error) {
	var req struct {
		Version       string `json:"version"`
		PolicyVersion string `json:"policyVersion"`
	}
	if err := readRegionBody(c, &req); err != nil {
		return true, invalidRegionBody(c, err)
	}
	if req.Version != review.ID {
		return true, handleConflictError(c, store.ErrListingRevision.Error())
	}
	ctx := c.Request().Context()
	preview, err := a.store.PreviewPoolListing(ctx, tx, pool.GeoLat, pool.GeoLng)
	if err != nil {
		return true, err
	}
	if req.PolicyVersion != preview.PolicyVersion {
		return true, listingPreviewConflict(c, preview)
	}
	preserveListingReviewScope(&preview, review)
	err = a.store.BeginPoolListingReview(ctx, tx, pool.ID, actorID, preview)
	return err != nil, err
}

func preserveListingReviewScope(preview *store.ListingPreview, existing store.ListingReview) {
	if preview.Policy != store.ListingRequiresApproval || preview.RegionID == nil ||
		existing.ReviewRegionID == nil || *preview.RegionID != *existing.ReviewRegionID {
		preview.RegionID = nil
		if existing.RegionName != nil {
			preview.RegionName = *existing.RegionName
		}
	}
}

func samePoolListingText(old, updated *string) bool {
	text := func(value *string) string {
		if value == nil {
			return ""
		}
		return strings.TrimSpace(*value)
	}
	return text(old) == text(updated)
}

func samePoolListingPoint(old, updated *float64) bool {
	return (old == nil && updated == nil) || (old != nil && updated != nil && *old == *updated)
}

func requiresPoolListingRecheck(old, updated store.Pool) bool {
	return !samePoolListingText(old.Name, updated.Name) ||
		!samePoolListingText(old.Description, updated.Description) ||
		!samePoolListingText(old.Terms, updated.Terms) ||
		!samePoolListingText(old.LocationName, updated.LocationName) ||
		!samePoolListingText(old.UnitOfAccount, updated.UnitOfAccount) ||
		!samePoolListingText(old.ImageURL, updated.ImageURL) ||
		!samePoolListingText(old.BannerURL, updated.BannerURL) ||
		!samePoolListingPoint(old.GeoLat, updated.GeoLat) ||
		!samePoolListingPoint(old.GeoLng, updated.GeoLng) ||
		!slices.Equal(old.Tags, updated.Tags)
}

func (a *API) recheckPendingPoolListing(c *echo.Context, tx pgx.Tx, updated store.Pool, version string) (bool, error) {
	ctx := c.Request().Context()
	preview, err := a.store.PreviewPoolListing(ctx, tx, updated.GeoLat, updated.GeoLng)
	if err != nil {
		return true, err
	}
	if !listingPreviewMatches(preview, version) {
		return true, listingPreviewConflict(c, preview)
	}
	submitter := regionActor(c).ID
	review, err := a.store.CurrentPoolListingReview(ctx, tx, updated.ID)
	if err != nil {
		return true, err
	}
	preserveListingReviewScope(&preview, review)
	// A staff correction must not replace the original creator's outcome.
	if review.SubmittedBy != nil {
		submitter = *review.SubmittedBy
	}
	err = a.store.BeginPoolListingReview(ctx, tx, updated.ID, submitter, preview)
	return err != nil, err
}
