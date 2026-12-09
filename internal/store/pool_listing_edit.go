package store

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
)

type (
	// PoolEditProposal contains only fields reviewed for publication. Contacts and
	// operational settings are never copied into a proposed listing.
	PoolEditProposal struct {
		Name          *string  `json:"name"`
		DisplayName   *string  `json:"-"`
		Description   *string  `json:"description"`
		UnitOfAccount *string  `json:"unitOfAccount"`
		Terms         *string  `json:"terms"`
		LocationName  *string  `json:"locationName"`
		GeoLat        *float64 `json:"geoLat"`
		GeoLng        *float64 `json:"geoLng"`
		ImageURL      *string  `json:"imageUrl"`
		BannerURL     *string  `json:"bannerUrl"`
		Tags          []string `json:"tags"`
	}

	storedPoolEdit struct {
		PoolEditProposal

		StoredDisplayName *string `json:"displayName"`
	}
)

func (pg *Pg) CurrentPoolEditVersion(ctx context.Context, tx pgx.Tx, poolID uint64) (string, error) {
	var version string
	err := tx.QueryRow(ctx, pg.queries.CurrentPoolEditVersion, poolID).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return version, err
}

func (pg *Pg) CurrentPoolEditProposal(ctx context.Context, tx pgx.Tx, id int64) (PoolEditProposal, string, error) {
	var stored storedPoolEdit
	var base string
	err := tx.QueryRow(ctx, pg.queries.CurrentPoolEditProposal, id).Scan(&stored, &base)
	stored.DisplayName = stored.StoredDisplayName
	return stored.PoolEditProposal, base, err
}

func (pg *Pg) SavePoolEditProposal(ctx context.Context, tx pgx.Tx, poolID, actorID uint64, preview ListingPreview, proposal PoolEditProposal, base string) (string, error) {
	if preview.EditVersion != "" {
		if err := pg.DiscardPoolEditProposal(ctx, tx, poolID, preview.EditVersion); err != nil {
			return "", err
		}
	}
	var version string
	var submitter *uint64
	if actorID != 0 {
		submitter = &actorID
	}
	err := tx.QueryRow(ctx, pg.queries.InsertPoolEditReview, poolID, submitter, preview.RegionID, nullableString(preview.RegionName),
		storedPoolEdit{PoolEditProposal: proposal, StoredDisplayName: proposal.DisplayName}, base, preview.CheckCreationPolicy).Scan(&version)
	return version, err
}

func (pg *Pg) DiscardPoolEditProposal(ctx context.Context, tx pgx.Tx, poolID uint64, version string) error {
	id, err := strconv.ParseInt(version, 10, 64)
	if err != nil {
		return ErrListingRevision
	}
	command, err := tx.Exec(ctx, pg.queries.ClosePoolEdit, poolID, id)
	if err == nil && command.RowsAffected() != 1 {
		return ErrListingRevision
	}
	return err
}

func (pg *Pg) DecidePoolEdit(ctx context.Context, tx pgx.Tx, poolID uint64, reviewID int64, actor uint64, status ListingStatus, reason string, selfReview bool) error {
	command, err := tx.Exec(ctx, pg.queries.DecidePoolEdit, poolID, reviewID, status, actor, reason, selfReview)
	if err == nil && command.RowsAffected() != 1 {
		return ErrListingRevision
	}
	return err
}

func (pg *Pg) UpdatePoolListingContacts(ctx context.Context, tx pgx.Tx, poolID uint64, email, phone, website *string) error {
	_, err := tx.Exec(ctx, pg.queries.UpdatePoolListingContacts, poolID, email, phone, website)
	return err
}

func (pg *Pg) BumpPoolListingVisibility(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, pg.queries.BumpPoolListingVisibility)
	return err
}
