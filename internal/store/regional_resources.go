package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

type (
	RegionalResourceStore interface {
		ListRegionalRetired(context.Context, RegionActor, int64, ListingKind, int64, int) ([]RegionalRetiredResource, error)
		VoucherListingOwner(context.Context, int64, string) (*string, error)
		MayUseRegionalListingTrust(context.Context, ListingKind, float64, float64, ListingIdentity) (bool, error)
		ListRegionOverlays(context.Context, RegionActor) ([]RegionOverlay, error)
		RegionalResource(context.Context, pgx.Tx, ListingKind, string, int64, bool) (RegionalResource, error)
		RegionalScopeCovers(context.Context, pgx.Tx, RegionActor, *float64, *float64) (bool, error)
		PreviewResourceListingFor(context.Context, pgx.Tx, ListingKind, *float64, *float64, ListingIdentity, *RegionalResource) (ListingPreview, error)
		CurrentRegionalListing(context.Context, pgx.Tx, RegionalResource) (ListingReview, error)
		RegionalListingFeed(context.Context, RegionActor, bool, int64, int, int64) ([]ListingReview, error)
		RegionalListingPendingCount(context.Context, RegionActor) (int64, error)
		BeginRegionalListing(context.Context, pgx.Tx, ListingKind, uint64, uint64, ListingPreview) error
		RecordVoucherDeploymentReview(context.Context, pgx.Tx, string, uint64, ListingPreview) error
		RegionalEdit(context.Context, pgx.Tx, RegionalResource) (string, RegionalDraft, string, error)
		CloseRegionalEdit(context.Context, pgx.Tx, RegionalResource, string) error
		SaveRegionalEdit(context.Context, pgx.Tx, RegionalResource, uint64, ListingPreview, RegionalDraft) (string, error)
		DecideRegionalListing(context.Context, pgx.Tx, RegionalResource, ListingReview, uint64, ListingStatus, string, bool) error
		SetRegionalRetired(context.Context, pgx.Tx, RegionalResource, uint64, bool, string) error
		RegionalCatalogMembers(context.Context, pgx.Tx, uint64) ([]RegionalCatalogMember, error)
	}

	RegionalRetiredResource struct {
		Kind ListingKind `json:"kind"`
		ID   int64       `json:"-"`
		Ref  string      `json:"resourceRef"`
		Name string      `json:"name"`
	}

	RegionOverlay struct {
		RegionReference

		Revision int64           `json:"revision"`
		Boundary json.RawMessage `json:"boundary"`
	}

	RegionalResource struct {
		Kind     ListingKind
		ID       uint64
		ChainID  int64
		Ref      string
		Name     string
		Owner    *string
		Lat, Lng *float64
		Active   bool
		Status   ListingStatus
		ReviewID *int64
		Revision string
	}

	// RegionalDraft separates the reviewer projection from the validated write.
	// Payload may include private inputs and must never be used as a response.
	RegionalDraft struct {
		Fields  map[string]any  `json:"fields"`
		Payload json.RawMessage `json:"payload"`
	}

	RegionalCatalogMember struct {
		ID      uint64      `json:"id"`
		Kind    ListingKind `json:"kind"`
		Name    string      `json:"name"`
		Address string      `json:"address"`
	}
)

func ReviewableListingKinds() []ListingKind {
	return []ListingKind{ListingPool, ListingVoucher, ListingWant, ListingCatalog, ListingPost}
}

func (pg *Pg) ListRegionOverlays(ctx context.Context, actor RegionActor) ([]RegionOverlay, error) {
	rows, err := pg.db.Query(ctx, pg.queries.RegionalMapOverlays, actor.ID, actor.Address)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RegionOverlay, error) {
		var region RegionOverlay
		err := row.Scan(&region.ID, &region.Name, &region.Revision, &region.Boundary)
		return region, err
	})
}

func (pg *Pg) RegionalResource(ctx context.Context, tx pgx.Tx, kind ListingKind, ref string, chainID int64, lock bool) (RegionalResource, error) {
	var resource RegionalResource
	if lock {
		query := ""
		var args []any
		switch kind {
		case ListingPool:
			query, args = pg.queries.LockRegionalPool, []any{ref, chainID}
		case ListingVoucher:
			query, args = pg.queries.LockRegionalVoucher, []any{ref, chainID}
		case ListingWant, ListingCatalog, ListingPost:
			id, err := strconv.ParseInt(ref, 10, 64)
			if err != nil || id <= 0 {
				return resource, pgx.ErrNoRows
			}
			args = []any{id}
			switch kind {
			case ListingWant:
				query = pg.queries.LockRegionalWant
			case ListingCatalog:
				query = pg.queries.LockRegionalCatalog
			case ListingPost:
				query = pg.queries.LockRegionalPost
			}
		default:
			return resource, pgx.ErrNoRows
		}
		var locked uint64
		if err := tx.QueryRow(ctx, query, args...).Scan(&locked); err != nil {
			return resource, err
		}
	}
	err := tx.QueryRow(ctx, pg.queries.GetRegionalResource, kind, ref, chainID).Scan(
		&resource.Kind, &resource.ID, &resource.ChainID, &resource.Ref, &resource.Name,
		&resource.Owner, &resource.Lat, &resource.Lng, &resource.Active, &resource.Status,
		&resource.ReviewID, &resource.Revision,
	)
	return resource, err
}

func (pg *Pg) RegionalScopeCovers(ctx context.Context, tx pgx.Tx, actor RegionActor, lat, lng *float64) (bool, error) {
	if lat == nil || lng == nil {
		return false, nil
	}
	regions, err := pg.RegionsCoveringPoint(ctx, tx, *lat, *lng)
	if err != nil || len(regions) != 1 {
		return false, err
	}
	region, err := strconv.ParseInt(regions[0].ID, 10, 64)
	if err != nil {
		return false, err
	}
	var assigned bool
	err = tx.QueryRow(ctx, pg.queries.PoolListingReviewerAssigned, region, actor.ID).Scan(&assigned)
	return assigned, err
}

func (pg *Pg) CurrentRegionalListing(ctx context.Context, tx pgx.Tx, resource RegionalResource) (ListingReview, error) {
	if resource.Kind == ListingPool {
		return pg.CurrentPoolListingReview(ctx, tx, resource.ID)
	}
	review, err := scanListingReview(tx.QueryRow(ctx, pg.queries.RegionalListingCurrent, resource.Kind, resource.ID))
	review.ChainID = resource.ChainID
	return review, err
}

func (pg *Pg) RegionalListingFeed(ctx context.Context, actor RegionActor, outcomes bool, before int64, limit int, chainID int64) ([]ListingReview, error) {
	rows, err := pg.db.Query(ctx, pg.queries.RegionalListingFeed, actor.ID, actor.Address, before, limit, outcomes, chainID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ListingReview, error) {
		return scanListingReview(row)
	})
}

func (pg *Pg) RegionalListingPendingCount(ctx context.Context, actor RegionActor) (int64, error) {
	var count int64
	err := pg.db.QueryRow(ctx, pg.queries.RegionalListingPendingCount, actor.ID, actor.Address).Scan(&count)
	return count, err
}

func (pg *Pg) setRegionalListingStatus(ctx context.Context, tx pgx.Tx, kind ListingKind, id uint64, status ListingStatus, review int64) error {
	var query string
	switch kind {
	case ListingVoucher:
		query = pg.queries.SetVoucherListingStatus
	case ListingWant:
		query = pg.queries.SetWantListingStatus
	case ListingCatalog:
		query = pg.queries.SetCatalogListingStatus
	case ListingPost:
		query = pg.queries.SetPostListingStatus
	default:
		return ErrListingPolicy
	}
	_, err := tx.Exec(ctx, query, id, status, review)
	return err
}

func (pg *Pg) BeginRegionalListing(ctx context.Context, tx pgx.Tx, kind ListingKind, id, actor uint64, preview ListingPreview) error {
	if _, err := tx.Exec(ctx, pg.queries.SupersedeRegionalListing, kind, id); err != nil {
		return err
	}
	var review int64
	err := tx.QueryRow(ctx, pg.queries.InsertRegionalListing, kind, id, nil, preview.RegionID, nullableString(preview.RegionName), actor).Scan(&review)
	if err != nil {
		return err
	}
	return pg.setRegionalListingStatus(ctx, tx, kind, id, ListingPending, review)
}

func (pg *Pg) RecordVoucherDeploymentReview(ctx context.Context, tx pgx.Tx, trackingID string, actor uint64, preview ListingPreview) error {
	var review int64
	return tx.QueryRow(ctx, pg.queries.InsertRegionalListing, ListingVoucher, nil, trackingID, preview.RegionID, nullableString(preview.RegionName), actor).Scan(&review)
}

func (pg *Pg) RegionalEdit(ctx context.Context, tx pgx.Tx, resource RegionalResource) (string, RegionalDraft, string, error) {
	var version, base string
	var draft RegionalDraft
	err := tx.QueryRow(ctx, pg.queries.CurrentRegionalEdit, resource.Kind, resource.ID).Scan(&version, &draft, &base)
	return version, draft, base, err
}

func (pg *Pg) CloseRegionalEdit(ctx context.Context, tx pgx.Tx, resource RegionalResource, version string) error {
	id, err := strconv.ParseInt(version, 10, 64)
	if err != nil {
		return ErrListingRevision
	}
	result, err := tx.Exec(ctx, pg.queries.CloseRegionalEdit, resource.Kind, resource.ID, id)
	if err == nil && result.RowsAffected() != 1 {
		return ErrListingRevision
	}
	return err
}

func (pg *Pg) SaveRegionalEdit(ctx context.Context, tx pgx.Tx, resource RegionalResource, actor uint64, preview ListingPreview, draft RegionalDraft) (string, error) {
	if preview.EditVersion != "" {
		if err := pg.CloseRegionalEdit(ctx, tx, resource, preview.EditVersion); err != nil {
			return "", err
		}
	}
	var version string
	err := tx.QueryRow(ctx, pg.queries.InsertRegionalEdit, resource.Kind, resource.ID, actor, preview.RegionID,
		nullableString(preview.RegionName), draft, resource.Revision, preview.CheckCreationPolicy).Scan(&version)
	return version, err
}

func (pg *Pg) DecideRegionalListing(ctx context.Context, tx pgx.Tx, resource RegionalResource, review ListingReview, actor uint64, status ListingStatus, reason string, self bool) error {
	id, err := strconv.ParseInt(review.ID, 10, 64)
	if err != nil {
		return err
	}
	res, err := tx.Exec(ctx, pg.queries.DecideRegionalListing, resource.Kind, resource.ID, id, status, actor, reason, self)
	if err != nil {
		return err
	}
	if res.RowsAffected() != 1 {
		return ErrListingRevision
	}
	if review.Action == ListingNew {
		return pg.setRegionalListingStatus(ctx, tx, resource.Kind, resource.ID, status, id)
	}
	return nil
}

func (pg *Pg) SetRegionalRetired(ctx context.Context, tx pgx.Tx, resource RegionalResource, actor uint64, retired bool, reason string) error {
	var query string
	switch resource.Kind {
	case ListingWant:
		query = pg.queries.SetWantRegionalRetired
	case ListingCatalog:
		query = pg.queries.SetCatalogRegionalRetired
	case ListingPost:
		query = pg.queries.SetPostRegionalRetired
	default:
		return ErrListingPolicy
	}
	result, err := tx.Exec(ctx, query, resource.ID, retired)
	if err != nil || result.RowsAffected() == 0 {
		return err
	}
	_, err = tx.Exec(ctx, pg.queries.RecordRegionalRetirement, resource.Kind, resource.ID, actor, retired, reason)
	return err
}

func (pg *Pg) RegionalCatalogMembers(ctx context.Context, tx pgx.Tx, id uint64) ([]RegionalCatalogMember, error) {
	rows, err := tx.Query(ctx, pg.queries.RegionalCatalogMembers, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RegionalCatalogMember, error) {
		var member RegionalCatalogMember
		err := row.Scan(&member.ID, &member.Kind, &member.Name, &member.Address)
		return member, err
	})
}

func (pg *Pg) PreviewResourceListingFor(ctx context.Context, tx pgx.Tx, kind ListingKind, lat, lng *float64, identity ListingIdentity, source *RegionalResource) (ListingPreview, error) {
	actor := identity.Actor
	safe := ""
	switch {
	case identity.Owner == "" || actor.Address == "":
		actor = RegionActor{}
	case strings.EqualFold(identity.Owner, actor.Address):
	case strings.EqualFold(identity.Owner, identity.VerifiedSafe):
		safe = identity.Owner
	default:
		actor = RegionActor{}
	}
	matches, err := pg.listingMatches(ctx, tx, kind, lat, lng, actor, identity.ChainID, safe)
	if err != nil {
		return ListingPreview{}, err
	}
	var prior, version string
	if source != nil && source.Status.Public() {
		previous, err := pg.listingMatches(ctx, tx, kind, source.Lat, source.Lng, RegionActor{}, 0, "")
		if err != nil {
			return ListingPreview{}, err
		}
		prior = "edit"
		if !slices.EqualFunc(previous, matches, func(a, b listingRegionMatch) bool { return a.ID == b.ID }) {
			prior = "cross-region"
		}
		if kind == ListingPool {
			version, err = pg.CurrentPoolEditVersion(ctx, tx, source.ID)
		} else {
			version, _, _, err = pg.RegionalEdit(ctx, tx, *source)
			if errors.Is(err, pgx.ErrNoRows) {
				err = nil
			}
		}
		if err != nil {
			return ListingPreview{}, err
		}
	}
	return previewFromListingMatches(lat, lng, matches, prior, version)
}

func (pg *Pg) VoucherListingOwner(ctx context.Context, chainID int64, address string) (*string, error) {
	var owner *string
	err := pg.db.QueryRow(ctx, pg.queries.VoucherListingOwner, address, chainID).Scan(&owner)
	return owner, err
}

func (pg *Pg) MayUseRegionalListingTrust(ctx context.Context, kind ListingKind, lat, lng float64, identity ListingIdentity) (bool, error) {
	matches, err := pg.listingMatches(ctx, pg.db, kind, &lat, &lng, identity.Actor, identity.ChainID, identity.Owner)
	return slices.ContainsFunc(matches, func(match listingRegionMatch) bool {
		return match.GrantID != nil && (match.Policy == ListingRequiresApproval || match.EditPolicy == ListingRequiresApproval)
	}), err
}

func (pg *Pg) ListRegionalRetired(ctx context.Context, actor RegionActor, chainID int64, afterKind ListingKind, afterID int64, limit int) ([]RegionalRetiredResource, error) {
	rows, err := pg.db.Query(ctx, pg.queries.ListRegionalRetired, actor.ID, actor.Address, chainID, afterKind, afterID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RegionalRetiredResource, error) {
		var resource RegionalRetiredResource
		err := row.Scan(&resource.Kind, &resource.ID, &resource.Ref, &resource.Name)
		return resource, err
	})
}
