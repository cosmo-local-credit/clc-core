package api

import (
	"context"
	"encoding/json"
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

var (
	errRegionalEditScope = errors.New("the resource or its proposed location is outside your assigned regions")
)

func regionalResourceRef(c *echo.Context) (store.ListingKind, string, bool) {
	kind, ref := store.ListingKind(c.Param("kind")), c.Param("address")
	switch kind {
	case store.ListingPool, store.ListingVoucher:
		return kind, ref, common.IsHexAddress(ref)
	case store.ListingWant, store.ListingCatalog, store.ListingPost:
		id, err := strconv.ParseInt(ref, 10, 64)
		return kind, strconv.FormatInt(id, 10), err == nil && id > 0
	default:
		return kind, ref, false
	}
}

func (a *API) regionalStaffMayManage(ctx context.Context, tx pgx.Tx, actor store.RegionActor, role string, resource store.RegionalResource) (bool, error) {
	if store.IsAdministrativeRole(role) {
		return true, nil
	}
	if !store.IsRegionalAdminRole(role) {
		return false, nil
	}
	return a.store.RegionalScopeCovers(ctx, tx, actor, resource.Lat, resource.Lng)
}

func (a *API) mayManageRegionalLocation(c *echo.Context, tx pgx.Tx, kind store.ListingKind, ref string, lat, lng *float64, write bool) (bool, error) {
	_, _, claim := getUserClaims(c)
	if !store.IsRegionalAdminRole(claim) {
		return false, nil
	}
	ctx, actor := c.Request().Context(), regionActor(c)
	// Writers already hold the shared policy lock from before the resource
	// was locked. Use the live role and assignment, not the session claim.
	role, err := a.store.ListingActorRole(ctx, tx, actor, write)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil || !store.IsRegionalAdminRole(role) {
		return false, err
	}
	resource, err := a.store.RegionalResource(ctx, tx, kind, ref, a.chainID, false)
	if err != nil {
		return false, err
	}
	current, err := a.regionalStaffMayManage(ctx, tx, actor, role, resource)
	if !current || err != nil || !write {
		return current, err
	}
	ok, err := a.store.RegionalScopeCovers(ctx, tx, actor, lat, lng)
	if !ok && err == nil {
		return false, errRegionalEditScope
	}
	return ok, err
}

func regionalResourceError(c *echo.Context, err error) error {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return c.JSON(http.StatusNotFound, apiresp.ErrResponse{Ok: false, ErrCode: apiresp.ErrCodeNotFound, Description: "resource not found"})
	case errors.Is(err, store.ErrListingRevision):
		return handleConflictError(c, err.Error())
	case errors.Is(err, errRegionalEditScope):
		return handleForbiddenError(c, err.Error())
	case errors.Is(err, store.ErrListingPin):
		return invalidRegionRequest(c, err.Error())
	default:
		return handlePostgresError(c, err)
	}
}

func (a *API) myRegionOverlays(c *echo.Context) error {
	setPrivateNoStore(c)
	regions, err := a.store.ListRegionOverlays(c.Request().Context(), regionActor(c))
	if err != nil {
		return handlePostgresError(c, err)
	}
	if regions == nil {
		regions = []store.RegionOverlay{}
	}
	return listingResult(c, map[string]any{"regions": regions})
}

func (a *API) regionalResourceHandler(action string) echo.HandlerFunc {
	return func(c *echo.Context) error {
		setPrivateNoStore(c)
		kind, ref, valid := regionalResourceRef(c)
		if !valid {
			return invalidRegionRequest(c, "invalid resource reference")
		}
		if kind == store.ListingPool {
			switch action {
			case "decision":
				return a.poolListingDecisionHandler(c)
			case "discard":
				return a.poolListingDiscardHandler(c)
			case "resubmit":
				return a.poolListingResubmitHandler(c)
			}
		}
		if action == "retire" || action == "restore" {
			return a.manageRegionalRetirement(c, kind, ref, action == "retire")
		}

		ctx, actor := c.Request().Context(), regionActor(c)
		tx, err := a.store.Pool().Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if action != "" {
			if err := a.store.LockListingPolicy(ctx, tx); err != nil {
				return err
			}
		}
		resource, err := a.store.RegionalResource(ctx, tx, kind, ref, a.chainID, action != "")
		if err != nil {
			return regionalResourceError(c, err)
		}
		role, err := a.store.ListingActorRole(ctx, tx, actor, action != "")
		if err != nil {
			return regionalResourceError(c, err)
		}
		staff, err := a.regionalStaffMayManage(ctx, tx, actor, role, resource)
		if err != nil {
			return regionalResourceError(c, err)
		}
		review, err := a.store.CurrentRegionalListing(ctx, tx, resource)
		hasReview := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return regionalResourceError(c, err)
		}
		reviewer := false
		if hasReview {
			reviewer, err = a.store.CanReviewListing(ctx, tx, actor, role, review)
			if err != nil {
				return regionalResourceError(c, err)
			}
		}
		// Avoid an unnecessary Safe lookup for an ordinary bystander or a
		// staff capability check on an already public record.
		owner := resource.Owner != nil && (strings.EqualFold(*resource.Owner, actor.Address) ||
			(hasReview || !resource.Active) && strings.EqualFold(*resource.Owner, a.actingOwner(ctx, tx, actor.Address, resource.Owner)))
		if !staff && !reviewer && !owner {
			return regionalResourceError(c, pgx.ErrNoRows)
		}
		submitted := review.SubmittedBy != nil && *review.SubmittedBy == actor.ID
		self := owner || submitted
		canDecide := reviewer && resource.Active && review.Status == store.ListingPending
		canResubmit := owner && resource.Active && review.Status == store.ListingDenied && review.Action == store.ListingNew
		canDiscard := (owner || store.IsAdministrativeRole(role) || staff && submitted) && review.Action == store.ListingEdit && review.Status != store.ListingApproved

		if action == "" {
			var preview *store.ListingPreview
			if canResubmit {
				next, err := a.store.PreviewResourceListingFor(ctx, tx, kind, resource.Lat, resource.Lng, store.ListingIdentity{}, nil)
				if err != nil {
					return regionalResourceError(c, err)
				}
				preview = &next
			}
			var item *store.ListingReview
			var proposed map[string]any
			if hasReview && (reviewer || owner) {
				item = &review
				if review.Action == store.ListingEdit {
					// Pool uses its existing specialized comparison and preview.
					if kind == store.ListingPool {
						id, err := strconv.ParseInt(review.ID, 10, 64)
						if err != nil {
							return err
						}
						draft, _, err := a.store.CurrentPoolEditProposal(ctx, tx, id)
						if err != nil {
							return regionalResourceError(c, err)
						}
						proposed, err = regionalFields(draft)
						if err != nil {
							return err
						}
					} else {
						_, draft, _, err := a.store.RegionalEdit(ctx, tx, resource)
						if err != nil {
							return regionalResourceError(c, err)
						}
						proposed = draft.Fields
					}
				}
			}
			published, err := a.regionalSnapshot(ctx, tx, resource)
			if err != nil {
				return regionalResourceError(c, err)
			}
			if !resource.Status.Public() {
				proposed, published = published, nil
			}
			if err := tx.Commit(ctx); err != nil {
				return err
			}
			return listingResult(c, map[string]any{
				"name": resource.Name, "canEdit": resource.Active && (staff || owner),
				"canRetire": staff && resource.Active, "canRestore": staff && !resource.Active,
				"review": item, "published": published, "proposed": proposed,
				"canDecide": canDecide, "selfReview": self,
				"canResubmit": canResubmit, "canDiscard": canDiscard, "preview": preview,
			})
		}

		var request struct {
			Version           string              `json:"version"`
			Status            store.ListingStatus `json:"status"`
			Reason            string              `json:"reason"`
			ConfirmSelfReview bool                `json:"confirmSelfReview"`
			PolicyVersion     string              `json:"policyVersion"`
		}
		if err := readRegionBody(c, &request); err != nil {
			return invalidRegionBody(c, err)
		}
		if !hasReview || request.Version != review.ID {
			return regionalResourceError(c, store.ErrListingRevision)
		}
		switch action {
		case "decision":
			if !canDecide {
				return regionalResourceError(c, pgx.ErrNoRows)
			}
			reason := strings.TrimSpace(request.Reason)
			switch request.Status {
			case store.ListingApproved:
				if self && !request.ConfirmSelfReview {
					return handleConflictError(c, "confirm approval of your own listing")
				}
				reason = ""
				if review.Action == store.ListingEdit {
					version, draft, base, err := a.store.RegionalEdit(ctx, tx, resource)
					if err != nil {
						return regionalResourceError(c, err)
					}
					if version != review.ID || base != resource.Revision || !resource.Status.Public() {
						return regionalResourceError(c, store.ErrListingRevision)
					}
					var edit regionalEditPayload
					if err := json.Unmarshal(draft.Payload, &edit); err != nil {
						return err
					}
					if handled, err := a.applyRegionalEdit(c, tx, resource, edit); handled || err != nil {
						return err
					}
				}
			case store.ListingDenied:
				if reason == "" || utf8.RuneCountInString(reason) > 500 || strings.ContainsRune(reason, 0) {
					return invalidRegionRequest(c, "a denial reason of 1 to 500 characters is required")
				}
			default:
				return invalidRegionRequest(c, "decision must approve or deny a listing")
			}
			if err := a.store.DecideRegionalListing(ctx, tx, resource, review, actor.ID, request.Status, reason, self); err != nil {
				return regionalResourceError(c, err)
			}
			if request.Status == store.ListingApproved && review.Action == store.ListingEdit {
				if err := a.store.BumpPoolListingVisibility(ctx, tx); err != nil {
					return err
				}
			}
		case "discard":
			if !canDiscard {
				return regionalResourceError(c, pgx.ErrNoRows)
			}
			if err := a.store.CloseRegionalEdit(ctx, tx, resource, request.Version); err != nil {
				return regionalResourceError(c, err)
			}
		case "resubmit":
			if !canResubmit {
				return regionalResourceError(c, pgx.ErrNoRows)
			}
			preview, err := a.store.PreviewResourceListingFor(ctx, tx, kind, resource.Lat, resource.Lng, store.ListingIdentity{}, nil)
			if err != nil {
				return regionalResourceError(c, err)
			}
			if preview.PolicyVersion != request.PolicyVersion {
				return listingPreviewConflict(c, preview)
			}
			preserveListingReviewScope(&preview, review)
			if err := a.store.BeginRegionalListing(ctx, tx, kind, resource.ID, actor.ID, preview); err != nil {
				return regionalResourceError(c, err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		a.marketMapCache.clear()
		return listingResult(c, map[string]any{"resourceRef": resource.Ref})
	}
}

func (a *API) previewRegionalListing(c *echo.Context, kind store.ListingKind, ref, owner string, lat, lng *float64) error {
	if !slices.Contains(store.ReviewableListingKinds(), kind) {
		return invalidRegionRequest(c, "invalid resource type")
	}
	if owner != "" && (kind != store.ListingVoucher || !common.IsHexAddress(owner) || ref != "") {
		return invalidRegionRequest(c, "provide the existing resource or the prospective Voucher owner")
	}
	ctx, actor := c.Request().Context(), regionActor(c)
	if owner == "" {
		owner = actor.Address
	}
	if kind == store.ListingVoucher && ref != "" {
		value, err := a.store.VoucherListingOwner(ctx, a.chainID, ref)
		if err != nil {
			return regionalResourceError(c, err)
		}
		owner = listingOwner(value)
	}
	identity := a.regionalListingIdentity(c, kind, owner, lat, lng)
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var current *store.RegionalResource
	if ref != "" {
		resource, err := a.store.RegionalResource(ctx, tx, kind, ref, a.chainID, false)
		if err != nil {
			return regionalResourceError(c, err)
		}
		role, err := a.store.ListingActorRole(ctx, tx, actor, false)
		if err != nil {
			return regionalResourceError(c, err)
		}
		staff, err := a.regionalStaffMayManage(ctx, tx, actor, role, resource)
		if err != nil {
			return regionalResourceError(c, err)
		}
		if !staff && !a.callerMayManageRecord(ctx, tx, actor.Address, role, resource.Owner) {
			return regionalResourceError(c, pgx.ErrNoRows)
		}
		identity.Owner = listingOwner(resource.Owner)
		if !resource.Status.Public() {
			identity = store.ListingIdentity{}
		}
		current = &resource
	}
	preview, err := a.store.PreviewResourceListingFor(ctx, tx, kind, lat, lng, identity, current)
	if err != nil {
		return regionalResourceError(c, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return listingResult(c, map[string]any{"preview": preview})
}

func (a *API) regionalRetiredResources(c *echo.Context) error {
	setPrivateNoStore(c)
	var kind store.ListingKind
	var id int64
	if cursor := c.QueryParam("after"); cursor != "" {
		k, r, ok := strings.Cut(cursor, ":")
		var err error
		kind = store.ListingKind(k)
		id, err = strconv.ParseInt(r, 10, 64)
		if !ok || err != nil || id < 1 || !slices.Contains(store.ReviewableListingKinds(), kind) {
			return invalidRegionRequest(c, "invalid retired resource cursor")
		}
	}
	const pageSize = 20
	resources, err := a.store.ListRegionalRetired(c.Request().Context(), regionActor(c), a.chainID, kind, id, pageSize+1)
	if err != nil {
		return handlePostgresError(c, err)
	}
	if resources == nil {
		resources = []store.RegionalRetiredResource{}
	}
	var next *string
	if len(resources) > pageSize {
		resources = resources[:pageSize]
		last := resources[pageSize-1]
		value := string(last.Kind) + ":" + strconv.FormatInt(last.ID, 10)
		next = &value
	}
	return listingResult(c, map[string]any{"resources": resources, "next": next})
}
