package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
)

type (
	regionalEditPayload struct {
		Want         *store.WantWrite                     `json:"want,omitempty"`
		ReopenWant   bool                                 `json:"reopenWant,omitempty"`
		Catalog      *store.CuratedCatalogWrite           `json:"catalog,omitempty"`
		Membership   *regionalMembershipEdit              `json:"membership,omitempty"`
		Report       *store.ReportWrite                   `json:"report,omitempty"`
		ReportStatus *string                              `json:"reportStatus,omitempty"`
		Modifier     string                               `json:"modifier,omitempty"`
		Voucher      *apiresp.UpdateVoucherProfileRequest `json:"voucher,omitempty"`
		VoucherName  *string                              `json:"voucherName,omitempty"`
	}

	regionalMembershipEdit struct {
		ID      uint64 `json:"id"`
		Voucher bool   `json:"voucher"`
		Added   bool   `json:"added"`
	}
)

// beginListingWrite serializes policy and assignment changes with listing
// writes. Take the shared policy lock before any resource or user row locks:
// a region change takes the exclusive lock before locking its assignees.
func (a *API) beginListingWrite(ctx context.Context) (pgx.Tx, error) {
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.store.LockListingPolicy(ctx, tx); err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	return tx, nil
}

func regionalFields(value any, allow ...string) (map[string]any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	if len(allow) == 0 {
		return data, nil
	}
	projection := make(map[string]any, len(allow))
	for _, key := range allow {
		projection[key] = data[key]
	}
	return projection, nil
}

func (a *API) regionalSnapshot(ctx context.Context, tx pgx.Tx, resource store.RegionalResource) (map[string]any, error) {
	switch resource.Kind {
	case store.ListingPool:
		p, err := a.store.GetPoolByAddress(ctx, tx, resource.Ref)
		if err != nil {
			return nil, err
		}
		return regionalFields(publicPoolProposal(p, nil))
	case store.ListingVoucher:
		v, err := a.store.GetAdminVoucherByAddress(ctx, tx, resource.Ref)
		if err != nil {
			return nil, err
		}
		return regionalFields(v.MarketVoucherDetail,
			"name", "displaySymbol", "description", "voucherUoa", "voucherValue", "terms",
			"locationName", "geoLat", "geoLng", "iconUrl", "bannerUrl", "markerIcon", "markerColor", "tags")
	case store.ListingWant:
		w, err := a.store.GetWantForEdit(ctx, tx, resource.ID)
		if err != nil || w == nil {
			return nil, err
		}
		return regionalFields(w, "name", "description", "imageUrl", "locationName", "geoLat", "geoLng",
			"startsAt", "expiresAt", "status", "markerIcon", "markerColor", "tags")
	case store.ListingCatalog:
		c, err := a.store.GetCuratedCatalog(ctx, tx, resource.ID)
		if err != nil {
			return nil, err
		}
		fields, err := regionalFields(c, "name", "description", "imageUrl", "locationName", "geoLat", "geoLng", "tags")
		if err != nil {
			return nil, err
		}
		members, err := a.store.RegionalCatalogMembers(ctx, tx, resource.ID)
		fields["members"] = members
		return fields, err
	case store.ListingPost:
		p, err := a.store.GetReportForMutation(ctx, tx, resource.ID)
		if err != nil || p == nil {
			return nil, err
		}
		return regionalFields(p, "title", "description", "body", "imageUrl", "geoLat", "geoLng", "periodFrom", "periodTo",
			"hostName", "participants", "timeTaken", "markerIcon", "markerColor", "tags", "vouchers", "pools", "images", "attachments")
	default:
		return nil, store.ErrListingPolicy
	}
}

func (a *API) applyRegionalEdit(c *echo.Context, tx pgx.Tx, resource store.RegionalResource, edit regionalEditPayload) (bool, error) {
	ctx := c.Request().Context()
	switch resource.Kind {
	case store.ListingVoucher:
		if edit.Voucher != nil {
			_, handled, err := a.saveVoucherProfile(c, ctx, tx, resource.Ref, *edit.Voucher)
			return handled, err
		}
		if edit.VoucherName != nil {
			taken, err := a.store.VoucherDisplayNameTaken(ctx, tx, *edit.VoucherName, &resource.Ref)
			if err != nil {
				return true, handlePostgresError(c, err)
			}
			if taken {
				return true, handleConflictError(c, "a voucher with this name already exists")
			}
			return false, a.store.UpdateVoucherDisplayName(ctx, tx, resource.ID, *edit.VoucherName)
		}
	case store.ListingWant:
		if edit.Want != nil {
			want, err := a.store.GetWantForEdit(ctx, tx, resource.ID)
			if err != nil {
				return false, err
			}
			if want == nil {
				return false, pgx.ErrNoRows
			}
			w := *edit.Want
			creator, err := a.store.GetUserByID(ctx, tx, want.OwnerUserID)
			if err != nil {
				return false, err
			}
			if err := validateWantProfile(w, creator); err != nil && w.ContactPermission != want.ContactPermission {
				return true, respondCatalogSearchError(c, err)
			}
			now := time.Now()
			if edit.ReopenWant && w.ExpiresAt != nil && !w.ExpiresAt.After(now) {
				return true, respondCatalogSearchError(c, errors.New("expiresAt must be in the future when reopening a Want"))
			}
			counts := want.Status == store.WantStatusOpen && (want.ExpiresAt == nil || want.ExpiresAt.After(now))
			willCount := (edit.ReopenWant || want.Status == store.WantStatusOpen) && (w.ExpiresAt == nil || w.ExpiresAt.After(now))
			if willCount && !counts && resource.Active {
				if err := a.store.CheckUserResourceLimit(ctx, tx, want.OwnerUserID, "wants"); err != nil {
					return true, handleResourceLimitError(c, err)
				}
			}
			if err := a.store.UpdateWant(ctx, tx, resource.ID, w, edit.ReopenWant); err != nil {
				return false, err
			}
			return false, a.store.ReplaceWantTags(ctx, tx, resource.ID, w.Tags)
		}
	case store.ListingCatalog:
		if edit.Catalog != nil {
			w := *edit.Catalog
			if err := a.store.UpdateCuratedCatalog(ctx, tx, resource.ID, w); err != nil {
				return false, err
			}
			return false, a.store.ReplaceCuratedCatalogTags(ctx, tx, resource.ID, w.Tags)
		}
		if m := edit.Membership; m != nil {
			return false, a.store.SetCuratedMembership(ctx, tx, resource.ID, m.Voucher, m.ID, m.Added)
		}
	case store.ListingPost:
		if edit.Report != nil {
			if err := a.store.UpdateReport(ctx, tx, resource.ID, *edit.Report, edit.Modifier, edit.ReportStatus); err != nil {
				return false, err
			}
			return false, a.store.ReplaceReportRelations(ctx, tx, resource.ID, *edit.Report)
		}
	}
	return false, store.ErrListingPolicy
}

func (a *API) beginRegionalResourceListing(c *echo.Context, tx pgx.Tx, kind store.ListingKind, id uint64, ref string, lat, lng *float64) (store.ListingStatus, error) {
	ctx, actor := c.Request().Context(), regionActor(c)
	preview, err := a.store.PreviewResourceListingFor(ctx, tx, kind, lat, lng,
		store.ListingIdentity{Actor: actor, ChainID: a.chainID, Owner: actor.Address}, nil)
	if err != nil {
		return "", err
	}
	if preview.Policy == store.ListingRequiresApproval {
		return store.ListingPending, a.store.BeginRegionalListing(ctx, tx, kind, id, actor.ID, preview)
	}
	if len(preview.Trust) != 0 {
		if _, err := a.store.ListingActorRole(ctx, tx, actor, true); err != nil {
			return "", err
		}
	}
	return store.ListingApproved, a.store.RecordListingTrustUse(ctx, tx, actor.ID, preview, ref)
}

// saveRegionalEdit validates through the normal write path in a savepoint.
// The caller acquired the shared policy lock before locking the resource.
// The candidate is never committed before policy and scope have been checked.
func (a *API) saveRegionalEdit(c *echo.Context, tx pgx.Tx, resource store.RegionalResource, edit regionalEditPayload, expected string) (string, bool, error) {
	ctx, actor := c.Request().Context(), regionActor(c)
	before, err := a.regionalSnapshot(ctx, tx, resource)
	if err != nil {
		return "", false, err
	}
	candidate, err := tx.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer candidate.Rollback(ctx)
	if handled, err := a.applyRegionalEdit(c, candidate, resource, edit); handled || err != nil {
		return "", handled, err
	}
	updated, err := a.store.RegionalResource(ctx, candidate, resource.Kind, resource.Ref, resource.ChainID, false)
	if err != nil {
		return "", false, err
	}
	after, err := a.regionalSnapshot(ctx, candidate, updated)
	if err != nil {
		return "", false, err
	}
	oldJSON, err := json.Marshal(before)
	if err != nil {
		return "", false, err
	}
	newJSON, err := json.Marshal(after)
	if err != nil {
		return "", false, err
	}
	if bytes.Equal(oldJSON, newJSON) {
		// Read-only comparison fields can stay unchanged across a private
		// contact update. Pending payloads remain protected by their base revision.
		return "", false, candidate.Commit(ctx)
	}
	if resource.Status == store.ListingDenied {
		return "", false, candidate.Commit(ctx)
	}
	if resource.Status == store.ListingPending {
		current, err := a.store.CurrentRegionalListing(ctx, candidate, resource)
		if err != nil {
			return "", false, err
		}
		preview, err := a.store.PreviewResourceListingFor(ctx, candidate, resource.Kind, updated.Lat, updated.Lng, store.ListingIdentity{}, nil)
		if err != nil {
			return "", false, err
		}
		preserveListingReviewScope(&preview, current)
		if err := a.store.BeginRegionalListing(ctx, candidate, resource.Kind, resource.ID, actor.ID, preview); err != nil {
			return "", false, err
		}
		return "", false, candidate.Commit(ctx)
	}

	identity := store.ListingIdentity{Actor: actor, ChainID: resource.ChainID, Owner: listingOwner(resource.Owner)}
	// The trust bypass belongs to the verified signer and owner of this exact
	// Safe, not to an editor who merely has regional or global privileges.
	if resource.Kind == store.ListingVoucher && actor.Address != "" && !strings.EqualFold(identity.Owner, actor.Address) {
		if safe, ok := c.Get("regionalVoucherVerifiedSafe").(string); ok {
			identity.VerifiedSafe = safe
		}
	}
	preview, err := a.store.PreviewResourceListingFor(ctx, candidate, resource.Kind, updated.Lat, updated.Lng, identity, &resource)
	if err != nil {
		return "", false, err
	}
	if preview.EditVersion != expected {
		return "", true, listingPreviewConflict(c, preview)
	}
	if preview.Policy == store.ListingRequiresApproval {
		if err := candidate.Rollback(ctx); err != nil {
			return "", false, err
		}
		if preview.EditVersion != "" {
			review, err := a.store.CurrentRegionalListing(ctx, tx, resource)
			if err != nil {
				return "", false, err
			}
			preserveListingReviewScope(&preview, review)
		}
		payload, err := json.Marshal(edit)
		if err != nil {
			return "", false, err
		}
		version, err := a.store.SaveRegionalEdit(ctx, tx, resource, actor.ID, preview, store.RegionalDraft{Fields: after, Payload: payload})
		return version, false, err
	}
	if handled, err := a.recordPoolListingTrust(c, candidate, actor, preview, resource.Ref); handled || err != nil {
		return "", handled, err
	}
	if err := a.store.BumpPoolListingVisibility(ctx, candidate); err != nil {
		return "", false, err
	}
	return "", false, candidate.Commit(ctx)
}
