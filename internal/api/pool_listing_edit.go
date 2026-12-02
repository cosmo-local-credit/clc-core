package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

func listingOwner(owner *string) string {
	if owner == nil {
		return ""
	}
	return *owner
}

func (a *API) poolProfileListingIdentity(c *echo.Context, address string, lat, lng *float64) (store.ListingIdentity, error) {
	if lat == nil || lng == nil || regionActor(c).ID == 0 {
		return store.ListingIdentity{}, nil
	}
	owner, err := a.store.PoolListingOwner(c.Request().Context(), a.chainID, address)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ListingIdentity{}, nil
	}
	if err != nil {
		return store.ListingIdentity{}, err
	}
	return a.poolListingIdentity(c, listingOwner(owner), lat, lng), nil
}

func publicPoolProposal(p store.Pool, displayName *string) store.PoolEditProposal {
	tags := append([]string{}, p.Tags...)
	slices.Sort(tags)
	return store.PoolEditProposal{
		Name: p.Name, DisplayName: displayName, Description: p.Description, UnitOfAccount: p.UnitOfAccount,
		Terms: p.Terms, LocationName: p.LocationName, GeoLat: p.GeoLat, GeoLng: p.GeoLng,
		ImageURL: p.ImageURL, BannerURL: p.BannerURL, Tags: tags,
	}
}

func poolEditBase(p store.Pool) (string, error) {
	encoded, err := json.Marshal(struct {
		Owner  string
		Fields store.PoolEditProposal
	}{strings.ToLower(listingOwner(p.OwnerAddress)), publicPoolProposal(p, nil)})
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:]), nil
}

func (a *API) savePoolProfile(c *echo.Context, ctx context.Context, tx pgx.Tx, address string, req apiresp.UpdatePoolProfileRequest, identity store.ListingIdentity) (store.Pool, string, bool, error) {
	if _, err := a.store.LockPoolForProfileUpdate(ctx, tx, address); err != nil {
		return store.Pool{}, "", true, listingReadError(c, err)
	}
	if err := a.store.LockListingPolicy(ctx, tx); err != nil {
		return store.Pool{}, "", true, err
	}
	current, err := a.store.GetPoolByAddress(ctx, tx, address)
	if err != nil {
		return store.Pool{}, "", true, listingReadError(c, err)
	}
	identity.Owner = listingOwner(current.OwnerAddress)

	// Validate with the normal writer and constraints. A savepoint lets us
	// roll back vocabulary, identity claims, tags and material changes while
	// keeping the normalized proposal and the serialized authority checks.
	candidate, err := tx.Begin(ctx)
	if err != nil {
		return store.Pool{}, "", true, err
	}
	defer candidate.Rollback(ctx)
	updated, handled, err := a.applyPoolProfile(c, ctx, candidate, current, req)
	if handled || err != nil {
		return store.Pool{}, "", handled, err
	}
	material := requiresPoolListingRecheck(current, updated)
	switch {
	case !material || current.ListingStatus == store.ListingDenied:
		// Denied first listings stay private until explicit resubmission.
	case current.ListingStatus == store.ListingPending:
		if handled, err := a.recheckPendingPoolListing(c, candidate, updated, req.ListingPolicyVersion); handled || err != nil {
			return store.Pool{}, "", handled, err
		}
		updated.ListingStatus = store.ListingPending
	default:
		preview, err := a.store.PreviewPoolListingFor(ctx, candidate, updated.GeoLat, updated.GeoLng, identity, &current)
		if err != nil {
			return store.Pool{}, "", true, err
		}
		if req.ListingEditVersion != preview.EditVersion || !listingPreviewMatches(preview, req.ListingPolicyVersion) {
			return store.Pool{}, "", true, listingPreviewConflict(c, preview)
		}
		if preview.Policy == store.ListingRequiresApproval {
			if err := candidate.Rollback(ctx); err != nil {
				return store.Pool{}, "", true, err
			}
			return a.stagePoolEdit(c, ctx, tx, current, updated, req.DisplayName, preview)
		}
		if handled, err := a.recordPoolListingTrust(c, candidate, identity.Actor, preview, current.Address); handled || err != nil {
			return store.Pool{}, "", handled, err
		}
		if err := a.store.BumpPoolListingVisibility(ctx, candidate); err != nil {
			return store.Pool{}, "", true, err
		}
	}
	return updated, "", false, candidate.Commit(ctx)
}

func (a *API) stagePoolEdit(c *echo.Context, ctx context.Context, tx pgx.Tx, current, updated store.Pool, displayName *string, preview store.ListingPreview) (store.Pool, string, bool, error) {
	contactsChanged := !samePoolListingText(current.Email, updated.Email) ||
		!samePoolListingText(current.Phone, updated.Phone) || !samePoolListingText(current.Website, updated.Website)

	if preview.EditVersion != "" {
		review, err := a.store.CurrentPoolListingReview(ctx, tx, current.ID)
		if err != nil {
			return store.Pool{}, "", true, listingReadError(c, err)
		}
		if contactsChanged {
			id, err := strconv.ParseInt(review.ID, 10, 64)
			if err != nil {
				return store.Pool{}, "", true, err
			}
			existing, _, err := a.store.CurrentPoolEditProposal(ctx, tx, id)
			if err != nil {
				return store.Pool{}, "", true, listingReadError(c, err)
			}
			if !requiresPoolListingRecheck(poolFromProposal(existing), updated) {
				saved, err := a.savePoolEditContacts(ctx, tx, current, updated)
				return saved, "", err != nil, err
			}
		}

		preserveListingReviewScope(&preview, review)
	}
	base, err := poolEditBase(current)
	if err != nil {
		return store.Pool{}, "", true, err
	}
	version, err := a.store.SavePoolEditProposal(ctx, tx, current.ID, regionActor(c).ID, preview, publicPoolProposal(updated, displayName), base)
	if err != nil {
		return store.Pool{}, "", true, err
	}
	if contactsChanged {
		current, err = a.savePoolEditContacts(ctx, tx, current, updated)
	}
	return current, version, err != nil, err
}

func (a *API) savePoolEditContacts(ctx context.Context, tx pgx.Tx, current, updated store.Pool) (store.Pool, error) {
	if err := a.store.UpdatePoolListingContacts(ctx, tx, current.ID, updated.Email, updated.Phone, updated.Website); err != nil {
		return store.Pool{}, err
	}
	current.Email, current.Phone, current.Website = updated.Email, updated.Phone, updated.Website
	return current, nil
}

func (a *API) applyReviewedPoolEdit(c *echo.Context, ctx context.Context, tx pgx.Tx, current store.Pool, id int64) (bool, error) {
	proposed, base, err := a.store.CurrentPoolEditProposal(ctx, tx, id)
	if err != nil {
		return true, listingReadError(c, err)
	}
	version, err := poolEditBase(current)
	if err != nil {
		return true, err
	}
	if version != base || !current.ListingStatus.Public() {
		return true, handleConflictError(c, "The published listing or owner changed. Ask the current owner to review and resubmit these changes.")
	}
	req := apiresp.UpdatePoolProfileRequest{
		DisplayName: proposed.DisplayName, Description: proposed.Description, Terms: proposed.Terms,
		UnitOfAccount: proposed.UnitOfAccount, LocationName: proposed.LocationName, GeoLat: proposed.GeoLat, GeoLng: proposed.GeoLng,
		ImageURL: explicitPoolEditText(proposed.ImageURL), BannerURL: explicitPoolEditText(proposed.BannerURL), Tags: proposed.Tags,
	}
	if err := c.Validate(req); err != nil {
		return true, a.handleValidateError(c, err)
	}
	applied, handled, err := a.applyPoolProfile(c, ctx, tx, current, req)
	if handled || err != nil {
		return handled, err
	}
	// Vocabulary normalization or a changed immutable fallback must not
	// publish different information from the version staff reviewed.
	if requiresPoolListingRecheck(poolFromProposal(proposed), applied) {
		return true, handleConflictError(c, "The proposed listing is out of date. Ask the owner to resubmit the changes.")
	}
	err = a.store.BumpPoolListingVisibility(ctx, tx)
	return err != nil, err
}

func explicitPoolEditText(text *string) *string {
	if text == nil {
		empty := ""
		return &empty
	}
	return text
}

func poolFromProposal(proposed store.PoolEditProposal) store.Pool {
	return store.Pool{
		Name: proposed.Name, Description: proposed.Description, Terms: proposed.Terms,
		UnitOfAccount: proposed.UnitOfAccount, LocationName: proposed.LocationName, GeoLat: proposed.GeoLat, GeoLng: proposed.GeoLng,
		ImageURL: proposed.ImageURL, BannerURL: proposed.BannerURL, Tags: proposed.Tags,
	}
}

// An optional version lets the signed-in UI link to the protected review.
// Neither the existence of a draft nor its fields belong in public projections.
func (a *API) visiblePoolEditVersion(c *echo.Context, tx pgx.Tx, pool store.Pool) (string, error) {
	ctx := c.Request().Context()
	actor := regionActor(c)
	if actor.ID == 0 {
		return "", nil
	}
	version, err := a.store.CurrentPoolEditVersion(ctx, tx, pool.ID)
	if err != nil || version == "" {
		return "", err
	}
	role, err := a.store.ListingActorRole(ctx, tx, actor, false)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if store.IsAdministrativeRole(role) || a.isListingPoolOwner(ctx, tx, actor.Address, pool.OwnerAddress) {
		return version, nil
	}
	if role != string(store.UserRoleRegionalAdmin) {
		return "", nil
	}
	review, err := a.store.CurrentPoolListingReview(ctx, tx, pool.ID)
	if err != nil {
		return "", err
	}
	if review.Action != store.ListingEdit {
		return "", nil
	}
	canReview, err := a.store.CanReviewListing(ctx, tx, actor, role, review)
	if !canReview {
		return "", err
	}
	return review.ID, nil
}
