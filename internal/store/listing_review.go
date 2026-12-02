package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type (
	ListingKind string

	ListingPolicy string

	ListingPolicies map[ListingKind]ListingPolicy

	ListingEditPolicies map[ListingKind]ListingPolicy

	ListingStatus string

	ListingReviewStore interface {
		LockListingPolicy(context.Context, pgx.Tx) error
		PreviewPoolListing(context.Context, pgx.Tx, *float64, *float64) (ListingPreview, error)
		PoolListingOwner(context.Context, int64, string) (*string, error)
		MayUsePoolListingTrust(context.Context, float64, float64, ListingIdentity) (bool, error)
		PreviewPoolListingFor(context.Context, pgx.Tx, *float64, *float64, ListingIdentity, *Pool) (ListingPreview, error)
		RecordListingTrustUse(context.Context, pgx.Tx, uint64, ListingPreview, string) error
		CurrentPoolEditVersion(context.Context, pgx.Tx, uint64) (string, error)
		CurrentPoolEditProposal(context.Context, pgx.Tx, int64) (PoolEditProposal, string, error)
		SavePoolEditProposal(context.Context, pgx.Tx, uint64, uint64, ListingPreview, PoolEditProposal, string) (string, error)
		DiscardPoolEditProposal(context.Context, pgx.Tx, uint64, string) error
		DecidePoolEdit(context.Context, pgx.Tx, uint64, int64, uint64, ListingStatus, string, bool) error
		UpdatePoolListingContacts(context.Context, pgx.Tx, uint64, *string, *string, *string) error
		BumpPoolListingVisibility(context.Context, pgx.Tx) error
		RecordPoolDeploymentReview(context.Context, pgx.Tx, string, uint64, ListingPreview) error
		BeginPoolListingReview(context.Context, pgx.Tx, uint64, uint64, ListingPreview) error
		PoolListingVisibilityRevision(context.Context) (int64, error)
		ListingActorRole(context.Context, pgx.Tx, RegionActor, bool) (string, error)
		CurrentPoolListingReview(context.Context, pgx.Tx, uint64) (ListingReview, error)
		CanReviewListing(context.Context, pgx.Tx, RegionActor, string, ListingReview) (bool, error)
		PoolListingReviews(context.Context, RegionActor, bool, int64, int) ([]ListingReview, error)
		DecidePoolListing(context.Context, pgx.Tx, uint64, int64, uint64, ListingStatus, string, bool) error
		UnavailablePoolOperations(context.Context, int64, []string) (map[string]bool, error)
	}

	ListingPreview struct {
		Policy              ListingPolicy     `json:"policy"`
		PolicyVersion       string            `json:"policyVersion"`
		RegionName          string            `json:"regionName,omitempty"`
		RegionID            *int64            `json:"-"`
		EditVersion         string            `json:"editVersion,omitempty"`
		CheckCreationPolicy bool              `json:"-"`
		Trust               []listingTrustUse `json:"-"`
	}

	ListingReview struct {
		ID             string        `json:"id"`
		Kind           ListingKind   `json:"kind"`
		Action         ListingAction `json:"action"`
		ChainID        int64         `json:"chainId"`
		Address        string        `json:"address"`
		Name           string        `json:"name"`
		Status         ListingStatus `json:"status"`
		RegionName     *string       `json:"regionName"`
		SubmittedAt    time.Time     `json:"submittedAt"`
		DecidedAt      *time.Time    `json:"decidedAt"`
		DenialReason   *string       `json:"denialReason"`
		Username       *string       `json:"username"`
		ProfileAddress *string       `json:"profileAddress"`
		ReviewRegionID *int64        `json:"-"`
		SubmittedBy    *uint64       `json:"-"`
	}

	listingRegionMatch struct {
		ID         int64
		Name       string
		Revision   int64
		Policy     ListingPolicy
		EditPolicy ListingPolicy
		GrantID    *int64
	}

	ListingAction string

	// ListingIdentity is server-derived. A nonowner is eligible only with
	// fresh proof for this exact Safe, not the cached Safe projection.
	ListingIdentity struct {
		Actor        RegionActor
		ChainID      int64
		Owner        string
		VerifiedSafe string
	}

	listingTrustUse struct{ RegionID, GrantID int64 }

	listingScanner interface{ Scan(...any) error }
)

const (
	ListingPool             ListingKind   = "pool"
	ListingVoucher          ListingKind   = "voucher"
	ListingWant             ListingKind   = "want"
	ListingCatalog          ListingKind   = "catalog"
	ListingPost             ListingKind   = "post"
	ListingNew              ListingAction = "newListing"
	ListingEdit             ListingAction = "edit"
	ListingInherit          ListingPolicy = "inherit"
	ListingAutomatic        ListingPolicy = "automatic"
	ListingRequiresApproval ListingPolicy = "requiresApproval"
	ListingApproved         ListingStatus = "approved"
	ListingPending          ListingStatus = "pending"
	ListingDenied           ListingStatus = "denied"
)

var (
	ErrListingPolicy          = errors.New("unknown resource type or listing policy")
	ErrListingKindUnavailable = errors.New("listing approval is not available for that resource type")
	ErrListingPin             = errors.New("invalid listing coordinates")
	ErrListingRevision        = errors.New("the listing review has changed; refresh it before deciding")
)

func (p ListingPolicies) Validate() error {
	for kind, policy := range p {
		switch kind {
		case ListingPool, ListingVoucher, ListingWant, ListingCatalog, ListingPost:
		default:
			return ErrListingPolicy
		}
		switch policy {
		case ListingAutomatic:
		case ListingRequiresApproval:
			if kind != ListingPool {
				return ErrListingKindUnavailable
			}
		default:
			return ErrListingPolicy
		}
	}
	return nil
}

func (p ListingPolicies) withDefaults() ListingPolicies {
	policies := ListingPolicies{
		ListingPool: ListingAutomatic, ListingVoucher: ListingAutomatic, ListingWant: ListingAutomatic,
		ListingCatalog: ListingAutomatic, ListingPost: ListingAutomatic,
	}
	maps.Copy(policies, p)
	return policies
}

func (p ListingEditPolicies) Validate() error {
	overrides := make(ListingPolicies, len(p))
	for kind, value := range p {
		if value == ListingInherit {
			value = ListingAutomatic
		}
		overrides[kind] = value
	}
	return overrides.Validate()
}

func (p ListingEditPolicies) withDefaults() ListingEditPolicies {
	policies := ListingEditPolicies{
		ListingPool: ListingInherit, ListingVoucher: ListingInherit, ListingWant: ListingInherit,
		ListingCatalog: ListingInherit, ListingPost: ListingInherit,
	}
	maps.Copy(policies, p)
	return policies
}

func (p Pool) PubliclyListed() bool {
	return p.Active && p.ListingStatus.Public()
}

// Public reports whether a listing may be shown. Public projections omit the internal state.
func (s ListingStatus) Public() bool {
	return s == ListingApproved || s == ""
}

func (pg *Pg) LockListingPolicy(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, pg.queries.RegionalAuthorityLock)
	return err
}

func validListingCoordinate(value *float64, maxValue float64) bool {
	return value == nil || (!math.IsNaN(*value) && !math.IsInf(*value, 0) && math.Abs(*value) <= maxValue)
}

func (pg *Pg) PoolListingOwner(ctx context.Context, chainID int64, address string) (*string, error) {
	var owner *string
	err := pg.db.QueryRow(ctx, pg.queries.PoolListingOwner, address, chainID).Scan(&owner)
	return owner, err
}

func (pg *Pg) listingMatches(ctx context.Context, db regionQueryer, lat, lng *float64, actor RegionActor, chainID int64, safe string) ([]listingRegionMatch, error) {
	if !validListingCoordinate(lat, 90) || !validListingCoordinate(lng, 180) || (lat == nil) != (lng == nil) {
		return nil, ErrListingPin
	}
	if lat == nil {
		return nil, nil
	}
	rows, err := db.Query(ctx, pg.queries.ListingPolicyRegions, *lng, *lat, actor.ID, actor.Address, chainID, safe)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (listingRegionMatch, error) {
		var region listingRegionMatch
		err := row.Scan(&region.ID, &region.Name, &region.Revision, &region.Policy, &region.EditPolicy, &region.GrantID)
		return region, err
	})
}

func (pg *Pg) MayUsePoolListingTrust(ctx context.Context, lat, lng float64, identity ListingIdentity) (bool, error) {
	matches, err := pg.listingMatches(ctx, pg.db, &lat, &lng, identity.Actor, identity.ChainID, identity.Owner)
	return slices.ContainsFunc(matches, func(match listingRegionMatch) bool {
		return match.GrantID != nil && (match.Policy == ListingRequiresApproval || match.EditPolicy == ListingRequiresApproval)
	}), err
}

func (pg *Pg) PreviewPoolListing(ctx context.Context, tx pgx.Tx, lat, lng *float64) (ListingPreview, error) {
	return pg.PreviewPoolListingFor(ctx, tx, lat, lng, ListingIdentity{}, nil)
}

func (pg *Pg) PreviewPoolListingFor(ctx context.Context, tx pgx.Tx, lat, lng *float64, identity ListingIdentity, source *Pool) (ListingPreview, error) {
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
	matches, err := pg.listingMatches(ctx, tx, lat, lng, actor, identity.ChainID, safe)
	if err != nil {
		return ListingPreview{}, err
	}
	var prior, version string
	// In-progress first listings retain their separate review lifecycle.
	if source != nil && source.ListingStatus.Public() {
		previous, err := pg.listingMatches(ctx, tx, source.GeoLat, source.GeoLng, RegionActor{}, 0, "")
		if err != nil {
			return ListingPreview{}, err
		}
		if !slices.EqualFunc(previous, matches, func(a, b listingRegionMatch) bool { return a.ID == b.ID }) {
			prior = "cross-region"
		} else {
			prior = "edit"
		}
		version, err = pg.CurrentPoolEditVersion(ctx, tx, source.ID)
		if err != nil {
			return ListingPreview{}, err
		}
	}
	return previewFromListingMatches(lat, lng, matches, prior, version)
}

func previewFromListingMatches(lat, lng *float64, matches []listingRegionMatch, operation, editVersion string) (ListingPreview, error) {
	preview := ListingPreview{Policy: ListingAutomatic, EditVersion: editVersion, CheckCreationPolicy: operation == "cross-region"}
	for i, match := range matches {
		requiresApproval := match.Policy == ListingRequiresApproval
		if operation != "" {
			requiresApproval = match.EditPolicy == ListingRequiresApproval || (preview.CheckCreationPolicy && requiresApproval)
		}
		switch {
		case !requiresApproval || editVersion != "":
			matches[i].GrantID = nil
		case match.GrantID != nil:
			preview.Trust = append(preview.Trust, listingTrustUse{match.ID, *match.GrantID})
		default:
			preview.Policy = ListingRequiresApproval
		}
	}
	if editVersion != "" {
		preview.Policy = ListingRequiresApproval
	}
	if len(matches) == 1 {
		preview.RegionName = matches[0].Name
		preview.RegionID = &matches[0].ID
	} else if len(matches) > 1 && preview.Policy == ListingRequiresApproval {
		preview.RegionName = "Shared border"
	}
	if preview.Policy == ListingRequiresApproval {
		// When another region still needs review there was no exemption.
		preview.Trust = nil
	}
	encoded, err := json.Marshal(struct {
		Lat, Lng               *float64
		Regions                []listingRegionMatch
		Operation, EditVersion string
	}{lat, lng, matches, operation, editVersion})
	if err != nil {
		return ListingPreview{}, err
	}
	hash := sha256.Sum256(encoded)
	preview.PolicyVersion = hex.EncodeToString(hash[:])
	return preview, nil
}

func (pg *Pg) RecordPoolDeploymentReview(ctx context.Context, tx pgx.Tx, trackingID string, actor uint64, preview ListingPreview) error {
	_, err := pg.insertPoolListingReview(ctx, tx, nil, &trackingID, actor, preview)
	return err
}

func (pg *Pg) insertPoolListingReview(ctx context.Context, tx pgx.Tx, poolID *uint64, trackingID *string, actor uint64, preview ListingPreview) (int64, error) {
	var id int64
	var submittedBy *uint64
	if actor != 0 {
		submittedBy = &actor
	}
	err := tx.QueryRow(ctx, pg.queries.InsertListingReview, poolID, trackingID, preview.RegionID, nullableString(preview.RegionName), submittedBy).Scan(&id)
	return id, err
}

func nullableString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// BeginPoolListingReview requires the Pool row lock. One current review acts as the version,
// while decided records remain available to the submitting account.
func (pg *Pg) BeginPoolListingReview(ctx context.Context, tx pgx.Tx, poolID, actor uint64, preview ListingPreview) error {
	var previous *int64
	if err := tx.QueryRow(ctx, pg.queries.PoolListingCurrentReview, poolID).Scan(&previous); err != nil {
		return err
	}
	if previous != nil {
		if _, err := tx.Exec(ctx, pg.queries.SupersedeListingReview, *previous); err != nil {
			return err
		}
	}
	id, err := pg.insertPoolListingReview(ctx, tx, &poolID, nil, actor, preview)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, pg.queries.AttachPoolListingReview, poolID, id)
	return err
}

func (pg *Pg) PoolListingVisibilityRevision(ctx context.Context) (int64, error) {
	var revision int64
	err := pg.db.QueryRow(ctx, pg.queries.PoolListingVisibilityRevision).Scan(&revision)
	return revision, err
}

func (pg *Pg) ListingActorRole(ctx context.Context, tx pgx.Tx, actor RegionActor, lock bool) (string, error) {
	query := pg.queries.ListingActorRole
	if lock {
		query = pg.queries.RegionalAuthorityLockActor
	}
	var role string
	err := tx.QueryRow(ctx, query, actor.ID, actor.Address).Scan(&role)
	return role, err
}

func scanListingReview(row listingScanner) (ListingReview, error) {
	var r ListingReview
	err := row.Scan(&r.ID, &r.Kind, &r.ChainID, &r.Address, &r.Name, &r.Status, &r.RegionName, &r.SubmittedAt,
		&r.DecidedAt, &r.DenialReason, &r.Username, &r.ProfileAddress, &r.ReviewRegionID, &r.SubmittedBy, &r.Action)
	return r, err
}

func (pg *Pg) CurrentPoolListingReview(ctx context.Context, tx pgx.Tx, poolID uint64) (ListingReview, error) {
	return scanListingReview(tx.QueryRow(ctx, pg.queries.PoolListingReviewCurrent, poolID))
}

func (pg *Pg) CanReviewListing(ctx context.Context, tx pgx.Tx, actor RegionActor, role string, review ListingReview) (bool, error) {
	if IsAdministrativeRole(role) {
		return true, nil
	}
	if role != string(UserRoleRegionalAdmin) || review.ReviewRegionID == nil {
		return false, nil
	}
	var assigned bool
	err := tx.QueryRow(ctx, pg.queries.PoolListingReviewerAssigned, *review.ReviewRegionID, actor.ID).Scan(&assigned)
	return assigned, err
}

func (pg *Pg) PoolListingReviews(ctx context.Context, actor RegionActor, outcomes bool, before int64, limit int) ([]ListingReview, error) {
	sql := pg.queries.PoolListingQueue
	if outcomes {
		sql = pg.queries.PoolListingOutcomes
	}
	rows, err := pg.db.Query(ctx, sql, actor.ID, actor.Address, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ListingReview, error) {
		return scanListingReview(row)
	})
}

func (pg *Pg) DecidePoolListing(ctx context.Context, tx pgx.Tx, poolID uint64, reviewID int64, actor uint64, status ListingStatus, reason string, selfReview bool) error {
	result, err := tx.Exec(ctx, pg.queries.DecidePoolListing, poolID, reviewID, status, actor, reason, selfReview)
	if err == nil && result.RowsAffected() != 1 {
		return ErrListingRevision
	}
	return err
}

func (pg *Pg) UnavailablePoolOperations(ctx context.Context, chainID int64, addresses []string) (map[string]bool, error) {
	result := map[string]bool{}
	if len(addresses) == 0 {
		return result, nil
	}
	rows, err := pg.db.Query(ctx, pg.queries.ListUnavailablePoolOperations, chainID, addresses)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var address string
		if err := rows.Scan(&address); err != nil {
			return nil, err
		}
		result[address] = true
	}
	return result, rows.Err()
}
