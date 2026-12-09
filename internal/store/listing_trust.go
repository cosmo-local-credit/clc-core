package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

func (pg *Pg) CheckRegionAuthority(ctx context.Context, actor RegionActor) error {
	var role string
	err := pg.db.QueryRow(ctx, pg.queries.ListingActorRole, actor.ID, actor.Address).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !IsAdministrativeRole(role)) {
		return ErrRegionAuthority
	}
	return err
}

func (pg *Pg) SetRegionTrust(ctx context.Context, tx pgx.Tx, actor RegionActor, id int64, change RegionTrustChange) (MarketplaceRegion, error) {
	if _, err := pg.lockRegionAuthority(ctx, tx, actor); err != nil {
		return MarketplaceRegion{}, err
	}
	var active bool
	var revision int64
	if err := tx.QueryRow(ctx, pg.queries.RegionalLockRegion, id).Scan(&active, &revision); err != nil {
		return MarketplaceRegion{}, err
	}
	var grantID int64
	event := "granted"
	var err error
	switch {
	case change.RemoveID != 0:
		event = "revoked"
		err = tx.QueryRow(ctx, pg.queries.RemoveRegionTrust, id, change.RemoveID).Scan(&grantID)
	case change.VerifiedSafe != "":
		err = tx.QueryRow(ctx, pg.queries.SetRegionTrustedSafe, id, change.ChainID, change.VerifiedSafe).Scan(&grantID)
	default:
		var userID uint64
		var role string
		var eligible bool
		err = tx.QueryRow(ctx, pg.queries.RegionalAuthorityLockAssignee, change.Account).Scan(&userID, &role, &eligible)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !eligible) {
			return MarketplaceRegion{}, ErrRegionAssignee
		}
		if err != nil {
			return MarketplaceRegion{}, err
		}
		err = tx.QueryRow(ctx, pg.queries.SetRegionTrustedAccount, id, userID).Scan(&grantID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return pg.updatedRegion(ctx, tx, actor, id)
	}
	if err != nil {
		return MarketplaceRegion{}, err
	}
	if _, err := tx.Exec(ctx, pg.queries.BumpRegionRevision, id); err != nil {
		return MarketplaceRegion{}, err
	}
	if _, err := tx.Exec(ctx, pg.queries.RecordRegionTrustEvent, id, actor.ID, grantID, event, nil); err != nil {
		return MarketplaceRegion{}, err
	}
	return pg.updatedRegion(ctx, tx, actor, id)
}

func (pg *Pg) RecordListingTrustUse(ctx context.Context, tx pgx.Tx, actor uint64, preview ListingPreview, ref string) error {
	for _, grant := range preview.Trust {
		if _, err := tx.Exec(ctx, pg.queries.RecordRegionTrustEvent, grant.RegionID, actor, grant.GrantID, "used", ref); err != nil {
			return err
		}
	}
	return nil
}
