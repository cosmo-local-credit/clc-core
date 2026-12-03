package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRegionalResourceApprovalManagementDB(t *testing.T) {
	a, super := newAdminAPI(t)
	a.chainID = 42220
	a.retirementPreviewReader = retirementFixturePreview
	ctx := context.Background()
	db := a.store.Pool()
	const op = "0x6a30000000000000000000000000000000000001"
	const creator = "0x6a30000000000000000000000000000000000002"
	const regional = "0x6a30000000000000000000000000000000000003"
	const voucherAddress = "0x6a30000000000000000000000000000000000004"
	const poolAddress = "0x6a30000000000000000000000000000000000005"
	const name = "zq-all-resource-policy"
	tracking := uuid.NewString()
	admin := seedRoleTestUser(t, a, op, "ADMIN", "APPROVED")
	user := seedRoleTestUser(t, a, creator, "USER", "APPROVED")
	scoped := seedRoleTestUser(t, a, regional, "USER", "APPROVED")
	t.Cleanup(func() {
		for _, q := range []struct {
			sql string
			arg any
		}{
			{`DELETE FROM regional_resource_retirement_events WHERE actor_id=$1`, scoped.ID},
			{`DELETE FROM reports WHERE lower(author_address)=lower($1)`, creator},
			{`DELETE FROM wants WHERE owner_user_id=$1`, user.ID},
			{`DELETE FROM catalogs WHERE owner_user_id=$1`, user.ID},
			{`DELETE FROM retirement_events WHERE pool_id IN (SELECT id FROM pools WHERE address=$1)`, poolAddress},
			{`DELETE FROM retirement_events WHERE voucher_id IN (SELECT id FROM vouchers WHERE address=$1)`, voucherAddress},
			{`DELETE FROM retirement_requests WHERE pool_id IN (SELECT id FROM pools WHERE address=$1)`, poolAddress},
			{`DELETE FROM retirement_requests WHERE voucher_id IN (SELECT id FROM vouchers WHERE address=$1)`, voucherAddress},
			{`DELETE FROM deployed_tokens WHERE otx_id IN (SELECT id FROM otx WHERE tracking_id=$1::UUID)`, tracking},
			{`DELETE FROM vouchers WHERE lower(address)=lower($1)`, voucherAddress},
			{`DELETE FROM pools WHERE lower(address)=lower($1)`, poolAddress},
			{`DELETE FROM regional_listing_reviews WHERE submitted_by=$1`, scoped.ID},
			{`DELETE FROM regional_listing_reviews WHERE submitted_by=$1`, user.ID},
			{`DELETE FROM regional_listing_reviews WHERE region_id IN (SELECT id FROM marketplace_regions WHERE name=$1)`, name},
			{`DELETE FROM marketplace_region_events WHERE region_id IN (SELECT id FROM marketplace_regions WHERE name=$1)`, name},
			{`DELETE FROM marketplace_regions WHERE name=$1`, name},
		} {
			_, err := db.Exec(ctx, q.sql, q.arg)
			require.NoError(t, err)
		}
		var key *uint64
		require.NoError(t, db.QueryRow(ctx, `SELECT MAX(signer_account) FROM otx WHERE tracking_id=$1::UUID`, tracking).Scan(&key))
		_, err := db.Exec(ctx, `DELETE FROM otx WHERE tracking_id=$1::UUID`, tracking)
		require.NoError(t, err)
		if key != nil {
			_, err := db.Exec(ctx, `DELETE FROM noncestore WHERE keystore_id=$1`, key)
			require.NoError(t, err)
			_, err = db.Exec(ctx, `DELETE FROM keystore WHERE id=$1`, key)
			require.NoError(t, err)
		}
		cleanupRoleTestUsers(t, a)
	})
	require.NoError(t, db.QueryRow(ctx, `UPDATE users SET max_wants=3,max_catalogs=3 WHERE id=$1 RETURNING id`, user.ID).Scan(&user.ID))

	mint := func(account store.User) string {
		t.Helper()
		session, err := a.generateUserToken(account)
		require.NoError(t, err)
		return session
	}
	adminToken, userToken := mint(admin), mint(user)
	type result struct {
		Region          store.MarketplaceRegion         `json:"region"`
		Regions         []store.RegionOverlay           `json:"regions"`
		ReviewableKinds []store.ListingKind             `json:"reviewableKinds"`
		Preview         store.ListingPreview            `json:"preview"`
		Want            store.Want                      `json:"want"`
		Catalog         store.CuratedCatalog            `json:"catalog"`
		Report          store.Report                    `json:"report"`
		Review          *store.ListingReview            `json:"review"`
		Reviews         []store.ListingReview           `json:"reviews"`
		Status          store.ListingStatus             `json:"listingStatus"`
		Edit            string                          `json:"submittedEditVersion"`
		Retired         []store.RegionalRetiredResource `json:"resources"`
		Count           int64                           `json:"count"`
		CanEdit         bool                            `json:"canEdit"`
		CanDecide       bool                            `json:"canDecide"`
		CanRestore      bool                            `json:"canRestore"`
		Proposed        map[string]any                  `json:"proposed"`
		Published       map[string]any                  `json:"published"`
	}
	call := func(auth, method, path, body string, status int) result {
		t.Helper()
		response := roleHTTP(t, a, auth, method, "/api/v2"+path, body)
		require.Equal(t, status, response.Code, "%s %s %s", method, path, response.Body.String())
		var envelope struct {
			Result result `json:"result"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
		if status == http.StatusOK && (path == "/regions/me/overlay" || len(path) >= 18 && path[:18] == "/listing-resources") {
			require.Equal(t, "private, no-store", response.Header().Get("Cache-Control"))
		}
		return envelope.Result
	}
	region := call(adminToken, "POST", "/admin/regions", fmt.Sprintf(
		`{"name":%q,"active":true,"boundary":{"type":"Polygon","coordinates":[[[89,27],[91,27],[91,29],[89,29],[89,27]]]},
		"listingPolicies":{"pool":"requiresApproval","voucher":"requiresApproval","want":"requiresApproval","catalog":"requiresApproval","post":"requiresApproval"}}`, name), 201).Region
	require.Empty(t, region.AssignedAdmins)
	require.ElementsMatch(t, store.ReviewableListingKinds(), call(adminToken, "GET", "/admin/regions", "", 200).ReviewableKinds)
	want := func(title string, lng float64) string {
		return fmt.Sprintf(`{"name":%q,"description":"want description","locationName":"Test pin","geoLat":27.47,"geoLng":%g,
			"startsAt":%q,"markerIcon":"question","markerColor":"purple","contactText":"Private instructions"}`, title, lng, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
	}
	catalog := func(title string) string {
		return fmt.Sprintf(`{"name":%q,"locationName":"Test pin","geoLat":27.47,"geoLng":89.64}`, title)
	}
	require.NoError(t, db.QueryRow(ctx, `INSERT INTO pools (chain_id,address,owner_address,name,symbol,geo_lat,geo_lng)
		VALUES (42220,$1,$2,'Fixture Regional Pool','RGFX2',27.47,89.64) RETURNING id`, poolAddress, creator).Scan(new(uint64)))
	post := func(title string) string {
		return fmt.Sprintf(`{"title":%q,"body":"Text to review","geoLat":27.47,"geoLng":89.64, "pools":[{"chainId":42220,"address":%q}]}`, title, poolAddress)
	}
	createdWant := call(userToken, "POST", "/users/me/wants", want("Pending Want", 89.64), 201)
	createdCatalog := call(userToken, "POST", "/catalogs", catalog("Pending Catalog"), 200)
	createdPost := call(userToken, "POST", "/reports", post("Pending Post"), 201)
	for _, s := range []store.ListingStatus{createdWant.Status, createdCatalog.Status, createdPost.Status} {
		require.Equal(t, store.ListingPending, s)
	}

	preview := call(userToken, "POST", "/regions/listing-preview", `{"kind":"voucher","geoLat":27.47,"geoLng":89.64}`, 200).Preview
	require.Equal(t, store.ListingRequiresApproval, preview.Policy)
	tx, err := db.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	require.NoError(t, a.store.RecordVoucherDeploymentReview(ctx, tx, tracking, user.ID,
		store.ListingPreview{Policy: preview.Policy, RegionID: parseRegionTestID(t, region.ID), RegionName: name}))
	var keyID, otxID, platformID uint64
	require.NoError(t, tx.QueryRow(ctx, `INSERT INTO keystore(public_key, private_key) VALUES ('0x'||lpad(md5($1::TEXT),40,'0'),'regional-fixture-key') RETURNING id`, tracking).Scan(&keyID))
	require.NoError(t, tx.QueryRow(ctx, `INSERT INTO otx(tracking_id, otx_type, signer_account, raw_tx, tx_hash, nonce)
		VALUES ($1::UUID, 'TOKEN_PROXY_DEPLOY', $3, '0x00', $2, 0) RETURNING id`, tracking, "0x"+tracking, keyID).Scan(&otxID))
	require.NoError(t, tx.QueryRow(ctx, `SELECT id FROM platform_contracts WHERE chain_id=42220 AND contract_type='ERC20'`).Scan(&platformID))
	lat, lng, symbol := 27.47, 89.64, "RGFX1"
	token, err := a.store.InsertDeployedToken(ctx, tx, store.DeployedToken{
		OTXID: otxID, PlatformContractID: platformID, Name: "Pending Voucher", Symbol: symbol, DisplaySymbol: &symbol,
		Decimals: 6, Admin: creator, GeoLat: &lat, GeoLng: &lng,
	})
	require.NoError(t, err)
	_, err = a.store.ConfirmDeployedToken(ctx, tx, otxID, voucherAddress)
	require.NoError(t, err)
	_, err = a.store.UpsertVoucherFromDeploy(ctx, tx, token)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))

	wantRef, catalogRef, postRef := fmt.Sprint(createdWant.Want.ID), fmt.Sprint(createdCatalog.Catalog.ID), fmt.Sprint(createdPost.Report.ID)
	testResources := []struct {
		kind, ref, publicPath, editPath, body, field, value string
	}{
		{"want", wantRef, "/wants/" + wantRef, "/wants/" + wantRef, want("Edited Want", 89.65), "name", "Edited Want"},
		{"catalog", catalogRef, "/catalogs/" + catalogRef, "/catalogs/" + catalogRef, catalog("Edited Catalog"), "name", "Edited Catalog"},
		{"post", postRef, "/reports/" + postRef, "/reports/" + postRef, post("Edited Post"), "title", "Edited Post"},
		{"voucher", voucherAddress, "/vouchers/" + voucherAddress, "/vouchers/" + voucherAddress + "/profile",
			`{"displayName":"Edited Voucher","description":"Voucher editing fixture","locationName":"Test pin","geoLat":27.47,"geoLng":89.65}`,
			"name", "Edited Voucher"},
	}
	require.Empty(t, call(adminToken, "GET", "/listing-reviews", "", 200).Reviews, "older clients keep the Pool-only queue")
	require.Len(t, call(adminToken, "GET", "/listing-reviews?allKinds=true", "", 200).Reviews, 4)
	require.EqualValues(t, 4, call(super, "GET", "/listing-reviews?view=count", "", 200).Count)
	require.Empty(t, call(userToken, "GET", "/regions/me/overlay", "", 200).Regions)

	assign := "/admin/regions/" + region.ID + "/assignments/" + scoped.EthereumAddress
	call(adminToken, "PUT", assign, `{"assigned":true}`, 200)
	scoped.Role = string(store.UserRoleRegionalAdmin)
	scopeToken := mint(scoped)
	require.Len(t, call(scopeToken, "GET", "/regions/me/overlay", "", 200).Regions, 1)
	require.EqualValues(t, 4, call(scopeToken, "GET", "/listing-reviews?view=count", "", 200).Count)
	decision := func(id string, self bool) string {
		return fmt.Sprintf(`{"version":%q,"status":"approved","confirmSelfReview":%t}`, id, self)
	}
	for _, item := range testResources {
		t.Run(item.kind, func(t *testing.T) {
			private := "/listing-resources/" + item.kind + "/" + item.ref
			call("", "GET", item.publicPath, "", 404)
			call("", "GET", private, "", 401)
			pending := call(scopeToken, "GET", private, "", 200)
			require.True(t, pending.CanDecide)
			require.NotNil(t, pending.Review)
			require.Nil(t, pending.Published)
			require.NotContains(t, pending.Proposed, "contactText")
			call(userToken, "POST", private+"/decision", decision(pending.Review.ID, true), 404)
			call(scopeToken, "POST", private+"/decision", decision(pending.Review.ID, false), 200)
			call("", "GET", item.publicPath, "", 200)

			edited := call(scopeToken, "PUT", item.editPath, item.body, 200)
			require.NotEmpty(t, edited.Edit)
			comparison := call(scopeToken, "GET", private, "", 200)
			require.Equal(t, edited.Edit, comparison.Review.ID)
			require.NotEqual(t, item.value, comparison.Published[item.field])
			require.Equal(t, item.value, comparison.Proposed[item.field])
			call(scopeToken, "POST", private+"/decision", decision(edited.Edit, false), 409)
			call(scopeToken, "POST", private+"/decision", decision(edited.Edit, true), 200)
			public := roleHTTP(t, a, "", "GET", "/api/v2"+item.publicPath, "")
			require.Contains(t, public.Body.String(), item.value)

			if item.kind == "voucher" {
				return
			}
			call(scopeToken, "POST", private+"/retire", `{"reason":"Staging audit fixture"}`, 200)
			call(scopeToken, "POST", private+"/retire", `{"reason":"Repeated action"}`, 200)
			call("", "GET", item.publicPath, "", 404)
			require.True(t, call(scopeToken, "GET", private, "", 200).CanRestore)
			require.Len(t, call(scopeToken, "GET", "/listing-resources/retired", "", 200).Retired, 1)
			require.Empty(t, call(userToken, "GET", "/listing-resources/retired", "", 200).Retired)

			call(scopeToken, "POST", private+"/restore", `{"reason":"Restored on review"}`, 200)
			call("", "GET", item.publicPath, "", 200)
			var events int
			require.NoError(t, db.QueryRow(ctx, `SELECT COUNT(*) FROM regional_resource_retirement_events
				WHERE kind=$1 AND resource_id=$2::TEXT::BIGINT AND actor_id=$3`, item.kind, item.ref, scoped.ID).Scan(&events))
			require.Equal(t, 2, events)
		})
	}
	for _, financial := range []struct{ kind, address string }{{"pool", poolAddress}, {"voucher", voucherAddress}} {
		resource := "/listing-resources/" + financial.kind + "/" + financial.address
		call(scopeToken, "GET", "/"+financial.kind+"s/"+financial.address+"/retirement-preview", "", 200)
		call(scopeToken, "POST", resource+"/retire", `{"reason":"Financial fixture"}`, 409)
		call(scopeToken, "POST", resource+"/retire", `{"reason":"Financial fixture","acknowledgeBalances":true}`, 200)
		call("", "GET", "/"+financial.kind+"s/"+financial.address, "", 404)
		require.True(t, call(scopeToken, "GET", resource, "", 200).CanRestore)
		if financial.kind == "voucher" {
			_, err := db.Exec(ctx, `UPDATE vouchers SET symbol='LEGACY-TICKER', display_symbol=NULL WHERE address=$1`, voucherAddress)
			require.NoError(t, err)
			call(scopeToken, "POST", resource+"/restore", `{"reason":"Restore legacy fixture"}`, 409)
			call(scopeToken, "POST", resource+"/restore", `{"reason":"Restore legacy fixture","displaySymbol":"RGFX3"}`, 200)
		} else {
			call(scopeToken, "POST", resource+"/restore", `{"reason":"Restore financial fixture"}`, 200)
		}
	}
	// Common editor routes must enforce destination scope as well as source.
	call(scopeToken, "PUT", "/wants/"+wantRef, want("Moved across the border", 92), 403)
	call(adminToken, "PUT", assign, `{"assigned":false}`, 200)
	require.Empty(t, call(scopeToken, "GET", "/regions/me/overlay", "", 200).Regions)
	require.EqualValues(t, 0, call(scopeToken, "GET", "/listing-reviews?view=count", "", 200).Count)
	call(scopeToken, "GET", "/listing-resources/want/"+wantRef, "", 404)
	call(scopeToken, "POST", "/listing-resources/catalog/"+catalogRef+"/retire", `{"reason":"No longer assigned"}`, 404)
}

// An assignment writer takes the exclusive policy lock before updating the
// assignee. A concurrent create must wait for the policy lock without holding
// that same assignee's quota row.
func TestRegionalCreateWaitsForPolicyBeforeQuotaLockDB(t *testing.T) {
	a, _ := newAdminAPI(t)
	ctx := context.Background()
	db := a.store.Pool()
	user := seedRoleTestUser(t, a, "0x6a40000000000000000000000000000000000001", "USER", "APPROVED")
	token, err := a.generateUserToken(user)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.Exec(ctx, "DELETE FROM wants WHERE owner_user_id=$1", user.ID)
		require.NoError(t, err)
		_, err = db.Exec(ctx, "DELETE FROM catalogs WHERE owner_user_id=$1", user.ID)
		require.NoError(t, err)
		cleanupRoleTestUsers(t, a)
	})

	for _, input := range []struct {
		path, body string
		status     int
	}{
		{"/api/v2/users/me/wants", fmt.Sprintf(`{"name":"Lock order Want","description":"Fixture",
			"locationName":"Fixture","geoLat":27.48,"geoLng":89.64,"startsAt":%q,
			"markerIcon":"question","markerColor":"purple"}`, time.Now().UTC().Format(time.RFC3339)), http.StatusCreated},
		{"/api/v2/catalogs", `{"name":"Lock order Catalog","locationName":"Fixture","geoLat":27.48,"geoLng":89.64}`, http.StatusOK},
	} {
		t.Run(input.path, func(t *testing.T) {
			gate, err := db.Begin(ctx)
			require.NoError(t, err)
			defer gate.Rollback(ctx)
			_, err = gate.Exec(ctx, "SELECT pg_advisory_xact_lock(910485, 1)")
			require.NoError(t, err)
			response := make(chan int, 1)
			go func() {
				response <- roleHTTP(t, a, token, http.MethodPost, input.path, input.body).Code
			}()

			require.Eventually(t, func() bool {
				var waiting bool
				err := gate.QueryRow(ctx, `SELECT EXISTS (
					SELECT 1 FROM pg_locks WHERE locktype='advisory'
					  AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
					  AND classid=910485 AND objid=1 AND objsubid=2 AND NOT granted)`).Scan(&waiting)
				return err == nil && waiting
			}, 3*time.Second, 15*time.Millisecond, "the request must be waiting for the policy lock")
			var id uint64
			err = gate.QueryRow(ctx, "SELECT id FROM users WHERE id=$1 FOR UPDATE NOWAIT", user.ID).Scan(&id)
			require.NoError(t, err, "creation must not hold a quota lock before the policy lock")
			require.Equal(t, user.ID, id)
			require.NoError(t, gate.Commit(ctx))
			select {
			case status := <-response:
				require.Equal(t, input.status, status)
			case <-time.After(5 * time.Second):
				t.Fatal("create did not finish after the assignment transaction released its locks")
			}
		})
	}
}
