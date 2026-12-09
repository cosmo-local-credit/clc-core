package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	"github.com/stretchr/testify/require"
)

// Use committed fixtures and the real HTTP routes to catch a predicate missing
// from any public projection. Pending and retired are independent of the Want
// schedule and the Post approval status.
func TestRegionalListingsRemainPrivateAcrossPublicReadsDB(t *testing.T) {
	f := newPublicProfileBoundary(t)
	db, ctx := f.a.store.Pool(), t.Context()
	marker := "RegionalProof" + f.voucher[2:14]
	voucher := "/api/v2/vouchers/" + f.voucher
	pool := "/api/v2/pools/" + f.pool
	want := fmt.Sprintf("/api/v2/wants/%d", f.wantID)
	catalog := fmt.Sprintf("/api/v2/catalogs/%d", f.catalogID)
	post := fmt.Sprintf("/api/v2/reports/%d", f.postID)
	offer := fmt.Sprintf("%s/offerings/%d", voucher, f.offerID)
	profile := "/api/v2/profiles/" + f.owner.Address

	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.Exec(ctx, query, args...)
		require.NoError(t, err)
	}
	exec(`UPDATE vouchers SET name=$2,geo_lat=-3.6789,geo_lng=39.8345 WHERE id=$1`, f.voucherID, marker+" Voucher")
	exec(`UPDATE pools SET name=$2 WHERE id=$1`, f.poolID, marker+" Pool")
	exec(`UPDATE wants SET name=$2 WHERE id=$1`, f.wantID, marker+" Want")
	exec(`UPDATE catalogs SET name=$2 WHERE id=$1`, f.catalogID, marker+" Catalog")
	exec(`UPDATE reports SET title=$2,geo_lat=-3.6789,geo_lng=39.8345 WHERE id=$1`, f.postID, marker+" Post")
	exec(`UPDATE offerings SET commodity_name=$2 WHERE id=$1`, f.offerID, marker+" Offer")
	exec(`INSERT INTO catalog_vouchers (catalog_id,voucher_id) VALUES ($1,$2)`, f.catalogID, f.voucherID)
	exec(`INSERT INTO report_vouchers (report_id,voucher_id) VALUES ($1,$2)`, f.postID, f.voucherID)
	exec(`INSERT INTO voucher_tags (voucher_id,tag_value) VALUES ($1,'Art')`, f.voucherID)
	t.Cleanup(func() {
		_, err := db.Exec(context.Background(), `DELETE FROM catalog_vouchers WHERE catalog_id=$1`, f.catalogID)
		require.NoError(t, err)
	})
	visible := profileBoundaryVisibility()
	visible.Posts = true
	f.publish(visible)

	filter := "?q=" + url.QueryEscape(marker)
	mapPaths := []string{
		"/api/v2/market-map/points" + filter + "&kinds=voucher",
		"/api/v2/market-map/points" + filter,
		"/api/v2/market-map" + filter + "&zoom=20",
		"/api/v2/market-map/facets" + filter + "&kinds=voucher&bbox=39.83,-3.69,39.85,-3.67",
	}
	profileSections := []string{"vouchers", "pools", "wants", "posts", "catalogs", "offers"}
	collections := []string{"/api/v2/vouchers", "/api/v2/pools", "/api/v2/wants", "/api/v2/catalogs", "/api/v2/reports", "/api/v2/offerings"}

	requireResponse := func(path, token string, status int) string {
		t.Helper()
		res := f.get(path, token)
		require.Equal(t, status, res.Code, "GET %s: %s", path, res.Body.String())
		return res.Body.String()
	}
	requireVisibility := func(public bool) {
		t.Helper()
		detailStatus := http.StatusNotFound
		if public {
			detailStatus = http.StatusOK
		}
		for _, path := range []string{voucher, pool, want, catalog, post, offer, catalog + "/vouchers"} {
			requireResponse(path, "", detailStatus)
		}
		for _, path := range append(collections, "/api/v2/marketplace") {
			body := requireResponse(path+filter, "", http.StatusOK)
			require.Equal(t, public, strings.Contains(body, marker), path)
		}
		for _, section := range profileSections {
			items := profileBoundaryItems(t, f.get(profile+"/"+section, ""))
			if public {
				require.Len(t, items, 1, section)
			} else {
				require.Empty(t, items, section)
			}
		}
		for _, path := range mapPaths[:len(mapPaths)-1] {
			body := requireResponse(path, "", http.StatusOK)
			require.Equal(t, public, strings.Contains(body, marker), path)
		}
		body := requireResponse(mapPaths[len(mapPaths)-1], "", http.StatusOK)
		require.Equal(t, public, strings.Contains(body, `"tag":"Art","count":1`), "visibility-filtered facet count")
	}

	// Warm the points and facet caches while the resources are visible.
	requireVisibility(true)
	setListingStatus := func(status store.ListingStatus) {
		t.Helper()
		exec(`UPDATE vouchers SET listing_status=$2 WHERE id=$1`, f.voucherID, status)
		exec(`UPDATE pools SET listing_status=$2 WHERE id=$1`, f.poolID, status)
		exec(`UPDATE wants SET listing_status=$2 WHERE id=$1`, f.wantID, status)
		exec(`UPDATE catalogs SET listing_status=$2 WHERE id=$1`, f.catalogID, status)
		exec(`UPDATE reports SET listing_status=$2 WHERE id=$1`, f.postID, status)
	}

	setListingStatus(store.ListingPending)
	requireVisibility(false)
	requireResponse(voucher+"/info", f.viewer.Token, http.StatusNotFound)
	requireResponse(voucher+"/info", f.owner.Token, http.StatusOK)
	requireResponse(want+"/contact", f.viewer.Token, http.StatusNotFound)
	require.Contains(t, requireResponse("/api/v2/users/me/catalogs", f.owner.Token, http.StatusOK), marker)

	// An approved parent must not expose an unapproved child.
	exec(`UPDATE catalogs SET listing_status='approved' WHERE id=$1`, f.catalogID)
	exec(`UPDATE reports SET listing_status='approved' WHERE id=$1`, f.postID)
	require.NotContains(t, requireResponse(catalog+"/vouchers", "", http.StatusOK), f.voucher)
	require.NotContains(t, requireResponse(post, "", http.StatusOK), f.voucher)
	require.NotContains(t, requireResponse("/api/v2/reports"+filter+"&facets=true", "", http.StatusOK), f.voucher)
	setListingStatus(store.ListingDenied)
	requireVisibility(false)

	setListingStatus(store.ListingApproved)
	requireVisibility(true)
	exec(`UPDATE vouchers SET active=FALSE WHERE id=$1`, f.voucherID)
	exec(`UPDATE pools SET active=FALSE WHERE id=$1`, f.poolID)
	exec(`UPDATE wants SET regional_retired=TRUE WHERE id=$1`, f.wantID)
	exec(`UPDATE catalogs SET regional_retired=TRUE WHERE id=$1`, f.catalogID)
	exec(`UPDATE reports SET regional_retired=TRUE WHERE id=$1`, f.postID)
	requireVisibility(false)

	exec(`UPDATE vouchers SET active=TRUE WHERE id=$1`, f.voucherID)
	exec(`UPDATE pools SET active=TRUE WHERE id=$1`, f.poolID)
	exec(`UPDATE wants SET regional_retired=FALSE WHERE id=$1`, f.wantID)
	exec(`UPDATE catalogs SET regional_retired=FALSE WHERE id=$1`, f.catalogID)
	exec(`UPDATE reports SET regional_retired=FALSE WHERE id=$1`, f.postID)
	requireVisibility(true)
}
