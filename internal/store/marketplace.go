package store

import (
	"context"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5"
)

type (
	MarketplaceResult struct {
		Kind                 string    `db:"kind" json:"kind"`
		ID                   uint64    `db:"id" json:"id"`
		ChainID              *int64    `db:"chain_id" json:"chainId"`
		Address              *string   `db:"address" json:"address"`
		Name                 string    `db:"name" json:"name"`
		Description          *string   `db:"description" json:"description"`
		Symbol               *string   `db:"symbol" json:"symbol"`
		DisplaySymbol        *string   `db:"display_symbol" json:"displaySymbol"`
		ImageURL             *string   `db:"image_url" json:"imageUrl"`
		MarkerIcon           *string   `db:"marker_icon" json:"markerIcon"`
		MarkerColor          *string   `db:"marker_color" json:"markerColor"`
		VoucherKind          *string   `db:"voucher_kind" json:"voucherKind"`
		LocationName         *string   `db:"location_name" json:"locationName"`
		GeoLat               float64   `db:"geo_lat" json:"geoLat"`
		GeoLng               float64   `db:"geo_lng" json:"geoLng"`
		DistanceMeters       *float64  `db:"distance_meters" json:"distanceMeters"`
		Tags                 []string  `db:"tags" json:"tags"`
		VoucherAddress       *string   `db:"voucher_address" json:"voucherAddress"`
		VoucherName          *string   `db:"voucher_name" json:"voucherName"`
		VoucherSymbol        *string   `db:"voucher_symbol" json:"voucherSymbol"`
		VoucherDisplaySymbol *string   `db:"voucher_display_symbol" json:"voucherDisplaySymbol"`
		VoucherUOA           *string   `db:"voucher_uoa" json:"voucherUoa"`
		PriceText            *string   `db:"price_text" json:"priceText"`
		PriceInUnitOfAccount *string   `db:"price_in_unit_of_account" json:"priceInUnitOfAccount"`
		Unit                 *string   `db:"unit" json:"unit"`
		PoolCount            *uint64   `db:"pool_count" json:"poolCount"`
		VoucherCount         *uint64   `db:"voucher_count" json:"voucherCount"`
		RelatedKind          *string   `db:"related_kind" json:"relatedKind"`
		RelatedName          *string   `db:"related_name" json:"relatedName"`
		RelatedSymbol        *string   `db:"related_symbol" json:"relatedSymbol"`
		RelatedDisplaySymbol *string   `db:"related_display_symbol" json:"relatedDisplaySymbol"`
		Rank                 int       `db:"rank" json:"-"`
		CreatedAt            time.Time `db:"created_at" json:"createdAt"`
		UpdatedAt            time.Time `db:"updated_at" json:"updatedAt"`
		TagFacets            []byte    `db:"tag_facets" json:"-"`
		TotalCount           uint64    `db:"total_count" json:"-"`
	}

	MarketplaceCursor struct {
		Rank      int       `json:"rank"`
		Distance  float64   `json:"distance"`
		UpdatedAt time.Time `json:"updatedAt"`
		Kind      string    `json:"kind"`
		ID        uint64    `json:"id"`
		Origin    string    `json:"origin"`
	}
)

func (pg *Pg) ListMarketplace(
	ctx context.Context,
	tx pgx.Tx,
	filter CatalogFilter,
	kinds []string,
	nearby *CatalogLocation,
	cursor MarketplaceCursor,
	limit uint64,
	includeFacets bool,
) ([]MarketplaceResult, error) {
	lat, lng, minLng, minLat, maxLng, maxLat := 0.0, 0.0, 0.0, 0.0, 0.0, 0.0
	isNearby := nearby != nil
	origin := filter.SortOrigin
	if nearby != nil {
		origin = nearby
		bounds := nearby.bounds()
		minLng, minLat, maxLng, maxLat = bounds.MinLng, bounds.MinLat, bounds.MaxLng, bounds.MaxLat
	}
	isSorted := origin != nil
	if origin != nil {
		lat, lng = origin.Lat, origin.Lng
	}
	hasBounds, boundMinLng, boundMinLat, boundMaxLng, boundMaxLat, hasSecond, secondMinLng, secondMinLat, secondMaxLng, secondMaxLat := catalogBoundsQueryArgs(filter.Bounds)
	rows := []MarketplaceResult{}
	err := pgxscan.Select(ctx, tx, &rows, pg.queries.ListMarketplace,
		filter.likeTerm(), filter.prefixOnly(), filter.Tags, filter.TagMatch == TagMatchAll,
		filter.DiscoveryPoolIDs, kinds, isSorted, lat, lng, minLng, minLat, maxLng, maxLat,
		cursor.Rank, cursor.Distance, cursor.UpdatedAt, cursor.Kind, cursor.ID, limit,
		includeFacets,
		hasBounds, boundMinLng, boundMinLat, boundMaxLng, boundMaxLat,
		hasSecond, secondMinLng, secondMinLat, secondMaxLng, secondMaxLat,
		isNearby,
		filter.VoucherIDs, filter.VoucherMatch == TagMatchAll,
		filter.PoolIDs, filter.PoolMatch == TagMatchAll,
		filter.ReportTiming,
		voucherIDsParam(filter.CreditVoucherIDs),
	)
	return rows, err
}
