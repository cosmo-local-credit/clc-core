package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/cosmo-local-credit/clc-core/internal/safe"
	"github.com/cosmo-local-credit/clc-core/internal/store"
	"github.com/ethereum/go-ethereum/common"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestRegionalPoolListingReviewDB(t *testing.T) {
	a, super := newAdminAPI(t)
	a.chainID = 42220
	ctx := context.Background()
	db := a.store.Pool()
	const regionName = "zq-listing-review"
	const poolAddress = "0x6210000000000000000000000000000000000001"
	owner := seedRoleTestUser(t, a, "0x6200000000000000000000000000000000000003", "USER", "APPROVED")
	regional := seedRoleTestUser(t, a, "0x6200000000000000000000000000000000000004", "USER", "APPROVED")
	global := seedRoleTestUser(t, a, "0x6200000000000000000000000000000000000002", "ADMIN", "APPROVED")
	tracking := uuid.NewString()
	var poolID, keyID, catalogID, reportID uint64
	t.Cleanup(func() {
		queries := []struct {
			sql string
			arg any
		}{
			{`DELETE FROM reports WHERE id = $1`, reportID},
			{`DELETE FROM catalogs WHERE id = $1`, catalogID},
			{`DELETE FROM deployed_pools WHERE pool_id = $1`, poolID},
			{`DELETE FROM pools WHERE lower(address) = lower($1)`, poolAddress},
			{`DELETE FROM regional_listing_reviews WHERE (kind='pool' AND resource_id = $1)`, poolID},
			{`DELETE FROM regional_listing_reviews WHERE tracking_id = $1::UUID`, tracking},
			{`DELETE FROM otx WHERE tracking_id = $1::UUID`, tracking},
			{`DELETE FROM noncestore WHERE keystore_id = $1`, keyID},
			{`DELETE FROM keystore WHERE id = $1`, keyID},
			{`DELETE FROM marketplace_region_trust_events WHERE region_id IN (SELECT id FROM marketplace_regions WHERE name=$1)`, regionName},
			{`DELETE FROM marketplace_region_events WHERE region_id IN (SELECT id FROM marketplace_regions WHERE name=$1)`, regionName},
			{`DELETE FROM marketplace_regions WHERE name=$1`, regionName},
		}
		for _, q := range queries {
			_, err := db.Exec(ctx, q.sql, q.arg)
			require.NoError(t, err)
		}
		cleanupRoleTestUsers(t, a)
	})
	token := func(user store.User) string {
		t.Helper()
		value, err := a.generateUserToken(user)
		require.NoError(t, err)
		return value
	}
	ownerToken := token(owner)
	adminToken := token(global)
	regionalToken := token(regional)
	type listingResult struct {
		Region           store.MarketplaceRegion `json:"region"`
		Preview          store.ListingPreview    `json:"preview"`
		Review           store.ListingReview     `json:"review"`
		Reviews          []store.ListingReview   `json:"reviews"`
		CanDecide        bool                    `json:"canDecide"`
		CanResubmit      bool                    `json:"canResubmit"`
		CanDiscard       bool                    `json:"canDiscard"`
		Proposed         *store.PoolEditProposal `json:"proposed"`
		SubmittedVersion string                  `json:"submittedEditVersion"`
	}
	request := func(auth, method, path, body string, status int) listingResult {
		t.Helper()
		res := roleHTTP(t, a, auth, method, "/api/v2"+path, body)
		require.Equal(t, status, res.Code, "%s %s %s", method, path, res.Body.String())
		var envelope struct {
			Result listingResult `json:"result"`
		}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &envelope))
		return envelope.Result
	}
	const location = `{"geoLat":27.4698,"geoLng":89.6391}`
	initial := request(ownerToken, http.MethodPost, "/regions/listing-preview", location, 200).Preview
	require.Equal(t, store.ListingAutomatic, initial.Policy)
	region := request(adminToken, http.MethodPost, "/admin/regions", fmt.Sprintf(
		`{"name":%q,"active":true,"countryCode":"BTN","listingPolicies":{"pool":"requiresApproval"}}`, regionName), 201).Region
	require.Empty(t, region.AssignedAdmins)
	require.True(t, region.PoolApproval)
	require.Equal(t, store.ListingAutomatic, region.ListingPolicies[store.ListingPost])
	preview := request(ownerToken, http.MethodPost, "/regions/listing-preview", location, 200).Preview
	require.Equal(t, store.ListingRequiresApproval, preview.Policy)
	require.NotEqual(t, initial.PolicyVersion, preview.PolicyVersion)
	require.Equal(t, regionName, preview.RegionName)
	// A pre-policy preview cannot consume a name, quota slot, or River job.
	legacy := fmt.Sprintf(`{"name":"Not submitted","symbol":"ZQOLD","decimals":"6","owner":%q,
		"quoterType":"relative","feePolicyDefault":"0","unitOfAccount":"KES",
		"geoLat":27.4698,"geoLng":89.6391,"listingPolicyVersion":%q}`, owner.EthereumAddress, initial.PolicyVersion)
	rejected := roleHTTP(t, a, ownerToken, http.MethodPost, "/api/v2/contracts/pool", legacy)
	require.Equal(t, http.StatusConflict, rejected.Code, rejected.Body.String())
	require.Contains(t, rejected.Body.String(), "LISTING_POLICY_CHANGED")
	require.Contains(t, rejected.Body.String(), preview.PolicyVersion)

	require.Equal(t, store.ListingAutomatic, request(ownerToken, http.MethodPost, "/regions/listing-preview", `{"geoLat":0,"geoLng":0}`, 200).Preview.Policy)

	// The deployment worker publishes using this transaction. A review must
	// already exist before the catalog row is visible to a second connection.
	tx, err := db.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	require.NoError(t, a.store.RecordPoolDeploymentReview(ctx, tx, tracking, owner.ID, store.ListingPreview{
		Policy: store.ListingRequiresApproval, RegionName: regionName,
		RegionID: parseRegionTestID(t, region.ID),
	}))
	request(adminToken, http.MethodGet, "/listing-reviews", "", 200)
	var otxID uint64
	require.NoError(t, tx.QueryRow(ctx, `
		INSERT INTO keystore(public_key, private_key) VALUES ('0x' || lpad(md5($1::TEXT), 40, '0'), 'listing-review-test-key') RETURNING id
	`, "0x"+tracking).Scan(&keyID))
	require.NoError(t, tx.QueryRow(ctx, `
		INSERT INTO otx(tracking_id, otx_type, signer_account, raw_tx, tx_hash, nonce)
		VALUES ($1::UUID, 'POOL_PROXY_DEPLOY', $3, '0x00', $2, 0) RETURNING id
	`, tracking, "0x"+tracking, keyID).Scan(&otxID))
	var platformID uint64
	require.NoError(t, tx.QueryRow(ctx, `SELECT id FROM platform_contracts WHERE chain_id=42220 AND contract_type='SWAPPOOL'`).Scan(&platformID))
	lat, lng := 27.4698, 89.6391
	wallet := owner.EthereumAddress
	deployedID, err := a.store.InsertDeployedPool(ctx, tx, store.DeployedPool{
		OTXID: otxID, PlatformContractID: platformID, Name: "Fixture Bhutan Pool", Symbol: "ZQREV",
		Decimals: 6, TokenRegistryAddress: wallet, LimiterAddress: wallet, FeePolicyAddress: wallet,
		QuoterAddress: wallet, ProtocolFeeControllerAddress: wallet, Admin: wallet, GeoLat: &lat, GeoLng: &lng,
	})
	require.NoError(t, err)
	_, err = a.store.ConfirmDeployedPool(ctx, tx, otxID, poolAddress)
	require.NoError(t, err)
	poolID, err = a.store.UpsertPoolFromDeploy(ctx, tx, deployedID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))

	path := "/pools/" + poolAddress
	detail := path + "/listing-review"
	request("", http.MethodGet, path, "", 404)
	request("", http.MethodGet, detail, "", 401)
	request(regionalToken, http.MethodGet, path+"/info", "", 404)
	request(ownerToken, http.MethodGet, path+"/info", "", 200)
	pending := request(ownerToken, http.MethodGet, detail, "", 200)
	require.Equal(t, store.ListingPending, pending.Review.Status)
	require.False(t, pending.CanDecide)
	require.Len(t, request(adminToken, http.MethodGet, "/listing-reviews", "", 200).Reviews, 1)
	require.Len(t, request(super, http.MethodGet, "/listing-reviews", "", 200).Reviews, 1)
	require.Empty(t, request(regionalToken, http.MethodGet, "/listing-reviews", "", 200).Reviews)
	guardTx, err := db.Begin(ctx)
	require.NoError(t, err)
	require.ErrorIs(t, a.store.CheckPoolOperationsAllowed(ctx, guardTx, a.chainID, []string{poolAddress}), store.ErrUnlistedPool)
	require.NoError(t, guardTx.Rollback(ctx))

	mapCall := func() string {
		return roleHTTP(t, a, "", http.MethodGet, "/api/v2/market-map?bbox=89.6,27.4,89.7,27.6&kinds=pool&zoom=18", "").Body.String()
	}
	require.NotContains(t, mapCall(), "Fixture Bhutan Pool")
	approve := func(version string) string { return fmt.Sprintf(`{"version":%q,"status":"approved"}`, version) }
	request(ownerToken, http.MethodPost, detail+"/decision", approve(pending.Review.ID), 404)
	request(adminToken, http.MethodPost, detail+"/decision", fmt.Sprintf(`{"version":%q,"status":"denied"}`, pending.Review.ID), 400)
	request(adminToken, http.MethodPost, detail+"/decision",
		fmt.Sprintf(`{"version":%q,"status":"denied","reason":"Please clarify the terms"}`, pending.Review.ID), 200)
	request("", http.MethodGet, path, "", 404)
	denied := request(ownerToken, http.MethodGet, detail, "", 200)
	require.True(t, denied.CanResubmit)
	require.Equal(t, "Please clarify the terms", *denied.Review.DenialReason)
	require.Len(t, request(ownerToken, http.MethodGet, "/listing-reviews?view=outcomes", "", 200).Reviews, 1)

	request(ownerToken, http.MethodPost, detail+"/resubmit",
		fmt.Sprintf(`{"version":%q,"policyVersion":%q}`, denied.Review.ID, preview.PolicyVersion), 200)
	assignment := "/admin/regions/" + region.ID + "/assignments/" + regional.EthereumAddress
	request(adminToken, http.MethodPut, assignment, `{"assigned":true}`, 200)
	// Use a fresh Regional Admin token for the test, then keep it after revocation.
	regional.Role = string(store.UserRoleRegionalAdmin)
	regionalToken = token(regional)
	require.Len(t, request(regionalToken, http.MethodGet, "/listing-reviews", "", 200).Reviews, 1)
	review := request(regionalToken, http.MethodGet, detail, "", 200)
	require.True(t, review.CanDecide)
	request(adminToken, http.MethodPut, assignment, `{"assigned":false}`, 200)
	request(regionalToken, http.MethodGet, detail, "", 404)
	request(regionalToken, http.MethodPost, detail+"/decision", approve(review.Review.ID), 404)
	request(adminToken, http.MethodPost, detail+"/decision", approve(pending.Review.ID), 409)
	codes := make(chan int, 2)
	for _, reviewer := range []string{adminToken, super} {
		go func() {
			res := roleHTTP(t, a, reviewer, http.MethodPost, "/api/v2"+detail+"/decision", approve(review.Review.ID))
			codes <- res.Code
		}()
	}
	require.ElementsMatch(t, []int{200, 409}, []int{<-codes, <-codes})
	request("", http.MethodGet, path, "", 200)
	require.Contains(t, mapCall(), "Fixture Bhutan Pool")
	require.Empty(t, request(adminToken, http.MethodGet, "/listing-reviews", "", 200).Reviews)
	require.Len(t, request(ownerToken, http.MethodGet, "/listing-reviews?view=outcomes", "", 200).Reviews, 2)

	// Associations remain visible while an edit is reviewed. The exact same
	// warmed map query must use the published pin, then reflect approval.
	require.NoError(t, db.QueryRow(ctx, `
		INSERT INTO catalogs (owner_user_id,name,location_name,geo_lat,geo_lng)
		VALUES ($1,'Listing fixtures','Thimphu',$2,$3) RETURNING id
	`, owner.ID, lat, lng).Scan(&catalogID))
	_, err = db.Exec(ctx, `INSERT INTO catalog_pools (catalog_id,pool_id) VALUES ($1,$2)`, catalogID, poolID)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow(ctx, `
		INSERT INTO reports (title,description,status,author_address,geo_lat,geo_lng)
		VALUES ('Listing test Post','Related to the fixture Pool','APPROVED',$1,$2,$3) RETURNING id
	`, wallet, lat, lng).Scan(&reportID))
	_, err = db.Exec(ctx, `INSERT INTO report_pools (report_id,pool_id) VALUES ($1,$2)`, reportID, poolID)
	require.NoError(t, err)

	previewEdit := func(who, pin string) store.ListingPreview {
		t.Helper()
		return request(who, http.MethodPost, "/regions/listing-preview", fmt.Sprintf(`{%s,"poolAddress":%q}`, pin, poolAddress), 200).Preview
	}
	editBody := func(name, pin string, preview store.ListingPreview) string {
		return fmt.Sprintf(`{"displayName":%q,"description":"New private terms","terms":"Private draft",
			"locationName":"New label","imageUrl":"https://example.test/new-logo.png",%s,
			"listingPolicyVersion":%q,"listingEditVersion":%q}`, name, pin, preview.PolicyVersion, preview.EditVersion)
	}
	const bhutanPin = `"geoLat":27.4698,"geoLng":89.6391`
	inherited := previewEdit(ownerToken, bhutanPin)
	require.Equal(t, store.ListingRequiresApproval, inherited.Policy)
	require.Equal(t, store.ListingInherit, region.ListingEditPolicies[store.ListingPool])
	request(ownerToken, http.MethodPut, path+"/profile", editBody("First proposal", bhutanPin, initial), 409)
	public := func() string {
		t.Helper()
		res := roleHTTP(t, a, "", http.MethodGet, "/api/v2"+path, "")
		require.Equal(t, http.StatusOK, res.Code)
		require.NotContains(t, res.Body.String(), "listingEditVersion")
		return res.Body.String()
	}
	require.Contains(t, public(), "Fixture Bhutan Pool")
	revision, err := a.store.PoolListingVisibilityRevision(ctx)
	require.NoError(t, err)
	submitted := request(ownerToken, http.MethodPut, path+"/profile", editBody("First proposal", bhutanPin, inherited), 200)
	require.NotEmpty(t, submitted.SubmittedVersion)
	edited := request(ownerToken, http.MethodGet, detail, "", 200)
	require.Equal(t, submitted.SubmittedVersion, edited.Review.ID)
	require.Equal(t, store.ListingEdit, edited.Review.Action)
	require.Equal(t, store.ListingPending, edited.Review.Status)
	require.Equal(t, "First proposal", *edited.Proposed.Name)
	require.True(t, edited.CanDiscard)
	require.NotContains(t, public(), "First proposal")
	require.Contains(t, mapCall(), "Fixture Bhutan Pool")
	same, err := a.store.PoolListingVisibilityRevision(ctx)
	require.NoError(t, err)
	require.Equal(t, revision, same)
	probe, err := db.Begin(ctx)
	require.NoError(t, err)
	require.NoError(t, a.store.CheckPoolOperationsAllowed(ctx, probe, a.chainID, []string{poolAddress}))
	require.NoError(t, probe.Rollback(ctx))
	request(adminToken, http.MethodPut, assignment, `{"assigned":true}`, 200)
	require.True(t, request(regionalToken, http.MethodGet, detail, "", 200).CanDecide)
	info := roleHTTP(t, a, ownerToken, http.MethodGet, "/api/v2"+path+"/info", "")
	require.Contains(t, info.Body.String(), `"listingEditVersion":"`+edited.Review.ID+`"`)
	require.NotContains(t, info.Body.String(), "Private draft")
	info = roleHTTP(t, a, token(seedRoleTestUser(t, a, "0x6200000000000000000000000000000000000005", "USER", "APPROVED")), http.MethodGet, "/api/v2"+path+"/info", "")
	require.NotContains(t, info.Body.String(), "listingEditVersion")

	request(regionalToken, http.MethodPost, detail+"/decision", fmt.Sprintf(`{"version":%q,"status":"denied","reason":"Clarify the proposed edit"}`, edited.Review.ID), 200)
	require.NotContains(t, public(), "Private draft")
	require.Contains(t, *request(ownerToken, http.MethodGet, detail, "", 200).Review.DenialReason, "Clarify")
	outside := previewEdit(ownerToken, `"geoLat":0,"geoLng":0`)
	require.Equal(t, store.ListingRequiresApproval, outside.Policy, "existing draft cannot bypass review by moving")
	request(ownerToken, http.MethodPut, path+"/profile", editBody("Moved draft", `"geoLat":0,"geoLng":0`, outside), 200)
	request(regionalToken, http.MethodGet, detail, "", 404)
	moved := request(adminToken, http.MethodGet, detail, "", 200)
	require.True(t, moved.CanDecide)
	require.NotEqual(t, edited.Review.ID, moved.Review.ID)
	request(adminToken, http.MethodPost, detail+"/decision", approve(edited.Review.ID), 409)

	// Owner changes fail closed. A global admin cannot approve the previous
	// owner's draft, and a stale discard cannot erase a newer draft.
	_, err = db.Exec(ctx, `UPDATE pools SET owner_address=$2 WHERE id=$1`, poolID, global.EthereumAddress)
	require.NoError(t, err)
	request(adminToken, http.MethodPost, detail+"/decision", approve(moved.Review.ID), 409)
	request(adminToken, http.MethodPost, detail+"/discard", fmt.Sprintf(`{"version":%q}`, edited.Review.ID), 409)
	request(adminToken, http.MethodPost, detail+"/discard", fmt.Sprintf(`{"version":%q}`, moved.Review.ID), 200)
	_, err = db.Exec(ctx, `UPDATE pools SET owner_address=$2 WHERE id=$1`, poolID, wallet)
	require.NoError(t, err)
	require.Contains(t, public(), "Fixture Bhutan Pool")

	// Approval uses the reviewed version, not contacts changed afterward.
	published := request(ownerToken, http.MethodPut, path+"/profile",
		editBody("Published update", bhutanPin, previewEdit(ownerToken, bhutanPin)), 200)
	_, err = db.Exec(ctx, `UPDATE pools SET email='new@example.test', fee_ppm=42000 WHERE id=$1`, poolID)
	require.NoError(t, err)
	request(regionalToken, http.MethodPost, detail+"/decision", approve(published.SubmittedVersion), 200)
	require.Contains(t, public(), "Published update")
	require.Contains(t, mapCall(), "Published update")
	require.NotContains(t, public(), "new@example.test")
	require.Contains(t, roleHTTP(t, a, ownerToken, http.MethodGet, "/api/v2"+path+"/info", "").Body.String(), "new@example.test")
	var fee float64
	require.NoError(t, db.QueryRow(ctx, `SELECT fee_ppm FROM pools WHERE id=$1`, poolID).Scan(&fee))
	require.Equal(t, 42000.0, fee)

	trustPath := "/admin/regions/" + region.ID + "/trusted-accounts"
	grantBody := fmt.Sprintf(`{"kind":"account","address":%q}`, wallet)
	request(regionalToken, http.MethodPost, trustPath, grantBody, 403)
	withGrant := request(adminToken, http.MethodPost, trustPath, grantBody, 200).Region
	require.Len(t, withGrant.TrustedAccounts, 1)
	require.NotContains(t, roleHTTP(t, a, regionalToken, http.MethodGet, "/api/v2/regions/me", "").Body.String(), "trustedAccounts")
	trusted := previewEdit(ownerToken, bhutanPin)
	require.Equal(t, store.ListingAutomatic, trusted.Policy)
	require.Equal(t, store.ListingRequiresApproval, previewEdit(adminToken, bhutanPin).Policy)
	request(ownerToken, http.MethodPut, path+"/profile", editBody("Trusted owner update", bhutanPin, trusted), 200)
	require.Contains(t, public(), "Trusted owner update")
	request(adminToken, http.MethodDelete, trustPath+"/"+withGrant.TrustedAccounts[0].ID, "", 200)
	request(ownerToken, http.MethodPut, path+"/profile", editBody("Old trust must not publish", bhutanPin, trusted), 409)
	require.NotContains(t, public(), "Old trust must not publish")
	var trustEvents []string
	require.NoError(t, db.QueryRow(ctx, `SELECT array_agg(event ORDER BY id) FROM marketplace_region_trust_events WHERE region_id=$1::TEXT::BIGINT`, region.ID).Scan(&trustEvents))
	require.Equal(t, []string{"granted", "used", "revoked"}, trustEvents)
	// Same-region edits follow the override. Entering from an ungoverned
	// location also applies the destination's create rule.
	regionPolicy := "/admin/regions/" + region.ID
	regionUpdate := func(rev int64, newPolicy, editPolicy string) store.MarketplaceRegion {
		t.Helper()
		return request(adminToken, http.MethodPut, regionPolicy, fmt.Sprintf(
			`{"name":%q,"active":true,"countryCode":"BTN","revision":%d,
			"listingPolicies":{"pool":%q},"listingEditPolicies":{"pool":%q}}`,
			regionName, rev, newPolicy, editPolicy), 200).Region
	}
	var currentRevision int64
	require.NoError(t, db.QueryRow(ctx, `SELECT revision FROM marketplace_regions WHERE id=$1::TEXT::BIGINT`, region.ID).Scan(&currentRevision))
	currentRegion := regionUpdate(currentRevision, "requiresApproval", "automatic")
	require.Equal(t, store.ListingAutomatic, previewEdit(ownerToken, bhutanPin).Policy)
	editOutside := previewEdit(ownerToken, `"geoLat":0,"geoLng":0`)
	request(ownerToken, http.MethodPut, path+"/profile", editBody("Outside", `"geoLat":0,"geoLng":0`, editOutside), 200)
	require.Equal(t, store.ListingRequiresApproval, previewEdit(ownerToken, bhutanPin).Policy)
	regionUpdate(currentRegion.Revision, "automatic", "requiresApproval")
	require.Equal(t, store.ListingRequiresApproval, previewEdit(ownerToken, bhutanPin).Policy)
	const safeAddress = "0x6200000000000000000000000000000000000009"
	_, err = db.Exec(ctx, `UPDATE pools SET owner_address=$2 WHERE id=$1`, poolID, safeAddress)
	require.NoError(t, err)
	// Seed the normal confirmed signer projection so ordinary editor access
	// stays available when only the fresh trust verification fails.
	signerTx, err := db.Begin(ctx)
	require.NoError(t, err)
	defer signerTx.Rollback(ctx)
	_, err = a.store.ReplaceSafeSigners(ctx, signerTx, a.chainID, safeAddress,
		[]string{wallet, global.EthereumAddress}, 2, 100, 0)
	require.NoError(t, err)
	require.NoError(t, signerTx.Commit(ctx))

	reader := &listingTrustTestReader{state: &safe.State{
		Owners:    []common.Address{common.HexToAddress(wallet), common.HexToAddress(global.EthereumAddress)},
		Threshold: 2,
	}}
	a.safeReader = reader
	t.Cleanup(func() {
		_, err := db.Exec(ctx, `DELETE FROM safe_state WHERE safe_address=$1`, safeAddress)
		require.NoError(t, err)
	})
	request(adminToken, http.MethodPost, trustPath, grantBody, 200)
	require.Equal(t, store.ListingAutomatic, previewEdit(ownerToken, bhutanPin).Policy)
	require.Equal(t, store.ListingRequiresApproval, previewEdit(adminToken, bhutanPin).Policy,
		"the untrusted signer cannot inherit a trusted signer's grant")
	withSafe := request(super, http.MethodPost, trustPath, fmt.Sprintf(`{"kind":"safe","address":%q}`, safeAddress), 200).Region
	require.Len(t, withSafe.TrustedAccounts, 2)
	require.Equal(t, store.ListingAutomatic, previewEdit(adminToken, bhutanPin).Policy)
	goodSafePreview := previewEdit(ownerToken, bhutanPin)
	reader.err = errors.New("test RPC unavailable")
	require.Equal(t, store.ListingRequiresApproval, previewEdit(ownerToken, bhutanPin).Policy)
	request(ownerToken, http.MethodPut, path+"/profile", editBody("Stale Safe proof", bhutanPin, goodSafePreview), 409)
	require.NotContains(t, public(), "Stale Safe proof")
	reader.err = nil
	reader.state = &safe.State{Owners: []common.Address{common.HexToAddress(global.EthereumAddress)}, Threshold: 1}
	require.Equal(t, store.ListingRequiresApproval, previewEdit(ownerToken, bhutanPin).Policy,
		"a projected former signer cannot use a grant")
	require.Equal(t, store.ListingAutomatic, previewEdit(adminToken, bhutanPin).Policy)

	request(adminToken, http.MethodPut, assignment, `{"assigned":false}`, 200)
}

func parseRegionTestID(t *testing.T, value string) *int64 {
	t.Helper()
	var id int64
	_, err := fmt.Sscan(value, &id)
	require.NoError(t, err)
	return &id
}

type (
	listingTrustTestReader struct {
		state *safe.State
		err   error
	}
)

func (r *listingTrustTestReader) ReadSafeLatest(context.Context, common.Address) (*safe.State, uint64, error) {
	return r.state, 100, r.err
}
