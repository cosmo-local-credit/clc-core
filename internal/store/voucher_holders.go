package store

import (
	"context"

	"github.com/georgysavva/scany/v2/pgxscan"
)

type (
	VoucherHolderKind string

	VoucherHolderSubject struct {
		Address  string
		Symbol   string
		Decimals *int
	}

	VoucherHolderIdentity struct {
		Address                 string
		Kind                    VoucherHolderKind
		DisplayName             *string
		HasPublicProfile        bool
		CanMessage              bool
		HasPublicSignerProfiles bool
	}

	// FederationVoucherHolder is chain data only. The server may reuse it across
	// authorized viewers, even when account visibility or messaging changes.
	FederationVoucherHolder struct {
		Address    string
		BalanceRaw string
		Snapshot   int64
	}
)

const (
	VoucherHolderAccount  VoucherHolderKind = "account"
	VoucherHolderPool     VoucherHolderKind = "pool"
	VoucherHolderMultisig VoucherHolderKind = "multisig"
	VoucherHolderAddress  VoucherHolderKind = "address"
)

func (pg *Pg) GetVoucherHolderSubject(ctx context.Context, address string, chainID int64) (VoucherHolderSubject, error) {
	var voucher VoucherHolderSubject
	err := pgxscan.Get(ctx, pg.db, &voucher, pg.queries.VoucherHolderSubject, address, chainID)
	return voucher, err
}

func (pg *Pg) RegionalVoucherHolderAccess(ctx context.Context, actor RegionActor, chainID int64, address string, controllers []string) (bool, error) {
	var allowed bool
	err := pg.db.QueryRow(ctx, pg.queries.RegionalVoucherHolderAccess, actor.ID, actor.Address, chainID, address, controllers).Scan(&allowed)
	return allowed, err
}

func (pg *Pg) ListVoucherHolderIdentities(ctx context.Context, addresses []string, chainID int64, viewer string) ([]VoucherHolderIdentity, error) {
	var identities []VoucherHolderIdentity
	err := pgxscan.Select(ctx, pg.db, &identities, pg.queries.ListVoucherHolderIdentities, addresses, chainID, viewer)
	return identities, err
}

func (pg *Pg) VoucherHolderSignerProfiles(ctx context.Context, chainID int64, address string) ([]PublicProfileReference, error) {
	var profiles []PublicProfileReference
	err := pg.db.QueryRow(ctx, pg.queries.VoucherHolderSignerProfiles, chainID, address).Scan(&profiles)
	return profiles, err
}

func (s *FederationPg) ListVoucherHolderBalances(ctx context.Context, address string, snapshot *int64, afterBalance *string, afterAddress string, limit int) ([]FederationVoucherHolder, error) {
	var items []FederationVoucherHolder
	err := pgxscan.Select(ctx, s.db, &items, s.queries.ListVoucherHolderBalances, address, snapshot, afterBalance, afterAddress, limit)
	return items, err
}

func (s *FederationPg) VoucherHolderHasBalance(ctx context.Context, address, holder string) (bool, error) {
	var hasBalance bool
	err := s.db.QueryRow(ctx, s.queries.VoucherHolderHasBalance, address, holder).Scan(&hasBalance)
	return hasBalance, err
}
