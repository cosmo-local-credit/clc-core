package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	"github.com/ethereum/go-ethereum/common"
	"github.com/grassrootseconomics/ethutils"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func TestVoucherHoldersOwnerBoundaryDB(t *testing.T) {
	a, superToken := newAdminAPI(t)
	require.Nil(t, a.safeProxy, "Holders must work without a Safe Transaction Service")
	a.chainID = 100
	ctx := t.Context()
	db := a.store.Pool()
	testOwner := seedRoleTestUser(t, a, randomAddress(t), "USER", "APPROVED")
	holder := seedRoleTestUser(t, a, randomAddress(t), "USER", "APPROVED")
	signer := seedRoleTestUser(t, a, randomAddress(t), "USER", "APPROVED")
	admin := seedRoleTestUser(t, a, randomAddress(t), "ADMIN", "APPROVED")
	regional := seedRoleTestUser(t, a, randomAddress(t), "REGIONAL_ADMIN", "APPROVED")
	t.Cleanup(func() { cleanupRoleTestUsers(t, a) })
	mint := func(user store.User) string {
		t.Helper()
		token, err := a.generateUserToken(user)
		require.NoError(t, err)
		return token
	}
	ownerToken, signerToken, holderToken := mint(testOwner), mint(signer), mint(holder)
	adminToken, regionalToken := mint(admin), mint(regional)

	voucher := common.HexToAddress(randomAddress(t))
	safeAddress := common.HexToAddress(randomAddress(t))
	external := common.HexToAddress(randomAddress(t))
	path := "/api/v2/vouchers/" + voucher.Hex() + "/holders"
	_, err := db.Exec(ctx, `INSERT INTO vouchers (chain_id,address,owner_address,name,symbol,display_symbol,decimals)
		VALUES (100,$1,$2,'Holder fixture','CHAIN','HOLDR',6)`, voucher.Hex(), testOwner.EthereumAddress)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.Exec(context.Background(), `DELETE FROM vouchers WHERE address=$1`, voucher.Hex())
		require.NoError(t, err)
	})
	username := "holder-" + strings.ToLower(holder.EthereumAddress[2:12])
	_, err = db.Exec(ctx, `UPDATE users SET username=$2 WHERE id=$1`, holder.ID, username)
	require.NoError(t, err)

	// Test the actual endpoint, named SQL and warehouse driver without
	// creating any live transfers or relying on indexed fixture addresses.
	schema := "holders_" + strings.ToLower(voucher.Hex()[2:16])
	quoted := pgx.Identifier{schema}.Sanitize()
	_, err = db.Exec(ctx, "CREATE SCHEMA "+quoted)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE")
		require.NoError(t, err)
	})
	dsn, err := url.Parse(os.Getenv("CORE_TEST_DSN"))
	require.NoError(t, err)
	params := dsn.Query()
	params.Set("search_path", schema)
	dsn.RawQuery = params.Encode()
	fed, err := store.NewFederationStore(store.FederationStoreOpts{
		Logg: a.logg, DSN: dsn.String(), QueriesFolderPath: "../../federated_queries.sql",
	})
	require.NoError(t, err)
	t.Cleanup(fed.Close)
	a.federationStore = fed
	_, err = fed.Pool().Exec(ctx, `
		CREATE TABLE tx(id BIGINT PRIMARY KEY, success BOOLEAN);
		CREATE TABLE token_transfer(id BIGINT PRIMARY KEY, tx_id BIGINT, contract_address TEXT,
			transfer_value NUMERIC, sender_address TEXT, recipient_address TEXT);
		INSERT INTO tx VALUES (1,true);
	`)
	require.NoError(t, err)
	_, err = fed.Pool().Exec(ctx, `
		INSERT INTO token_transfer VALUES
			(1, 1, $1, 1000, $2, $3), (2, 1, $1, 999, $2, $4), (3, 1, $1, 998, $2, $5)
	`, voucher.Hex(), (common.Address{}).Hex(), holder.EthereumAddress, testOwner.EthereumAddress, external.Hex())
	require.NoError(t, err)
	_, err = fed.Pool().Exec(ctx, `
		INSERT INTO token_transfer
		SELECT n+3,1,$1,n,$2,'0x'||lpad(to_hex(n),40,'0') FROM generate_series(1, 20) n
	`, voucher.Hex(), (common.Address{}).Hex())
	require.NoError(t, err)

	var mu sync.Mutex
	owner := common.HexToAddress(testOwner.EthereumAddress)
	safeSigner := common.HexToAddress(signer.EthereumAddress)
	failRead := false
	a.chainProvider = &ethutils.Provider{Client: retirementRPCClient(t, func(request retirementRPCRequest) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if failRead {
			return "", errors.New("RPC timeout")
		}
		switch request.Method {
		case "eth_chainId":
			return "0x64", nil
		case "eth_blockNumber":
			return "0x42", nil
		case "eth_getCode":
			if string(request.Params[0]) == fmt.Sprintf("%q", strings.ToLower(safeAddress.Hex())) {
				return "0x1234", nil
			}
			return "0x", nil
		case "eth_call":
			if string(request.Params[1]) != `"0x42"` {
				return "", errors.New("ownership and Safe calls must read the pinned block")
			}
			var call map[string]string
			if err := json.Unmarshal(request.Params[0], &call); err != nil {
				return "", err
			}
			input := call["input"]
			if input == "" {
				input = call["data"]
			}
			switch input {
			case "0x8da5cb5b": // owner()
				return fmt.Sprintf("0x%064x", owner.Bytes()), nil
			case "0x313ce567": // decimals()
				return fmt.Sprintf("0x%064x", 6), nil
			case "0xa0e67e2b": // getOwners()
				return fmt.Sprintf("0x%064x%064x%064x", 32, 1, safeSigner.Bytes()), nil
			case "0xe75235b8": // getThreshold()
				return fmt.Sprintf("0x%064x", 1), nil
			}
		}
		return "", fmt.Errorf("unexpected holder RPC method %s", request.Method)
	})}

	requestPage := func(token, suffix string, want int) voucherHolderPage {
		t.Helper()
		res := roleHTTP(t, a, token, http.MethodGet, path+suffix, "")
		require.Equal(t, want, res.Code, res.Body.String())
		if want == http.StatusServiceUnavailable {
			require.Equal(t, "2", res.Header().Get("Retry-After"))
		}
		if want != http.StatusOK {
			require.NotContains(t, res.Body.String(), "balanceRaw")
			return voucherHolderPage{}
		}
		require.Equal(t, "private, no-store", res.Header().Get("Cache-Control"))
		require.NotContains(t, res.Body.String(), "@example.invalid")
		var response struct {
			Result voucherHolderPage
		}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &response))
		return response.Result
	}

	requestPage("", "", http.StatusUnauthorized)
	requestPage(holderToken, "", http.StatusForbidden)
	requestPage(ownerToken, "?cursor=not-a-cursor", http.StatusBadRequest)
	missingPath := "/api/v2/vouchers/" + external.Hex() + "/holders"
	require.Equal(t, http.StatusNotFound, roleHTTP(t, a, adminToken, http.MethodGet, missingPath, "").Code)

	page := requestPage(ownerToken, "", http.StatusOK)
	require.Equal(t, "HOLDR", page.Symbol)
	require.Equal(t, 6, page.Decimals)
	require.Len(t, page.Items, 20)
	require.Equal(t, voucherHolderItem{Address: holder.EthereumAddress, BalanceRaw: "1000", DisplayName: &username,
		CanMessage: true, HasPublicProfile: true}, page.Items[0])
	require.False(t, page.Items[1].CanMessage, "owners cannot message themselves")
	require.Equal(t, voucherHolderItem{Address: external.Hex(), BalanceRaw: "998"}, page.Items[2])
	require.NotNil(t, page.NextCursor)
	cursor := "?" + url.Values{"cursor": {*page.NextCursor}}.Encode()
	require.Len(t, requestPage(ownerToken, cursor, http.StatusOK).Items, 3)
	_, err = fed.Pool().Exec(ctx, `INSERT INTO token_transfer VALUES (24,1,$1,10000,$2,$3)`,
		voucher.Hex(), (common.Address{}).Hex(), external.Hex())
	require.NoError(t, err)
	// The first page's raw cache is reused even if transfers arrive before
	// the next request. Enriched identities are not reused with those rows.
	require.Equal(t, page, requestPage(ownerToken, "", http.StatusOK))

	// Raw balance pages may be cached, but identity privacy changes take effect
	// even on an immediate repeat of the same private request.
	_, err = db.Exec(ctx, `UPDATE users SET public_profile_name=TRUE WHERE id=$1`, holder.ID)
	require.NoError(t, err)
	withName := requestPage(ownerToken, "", http.StatusOK)
	require.NotNil(t, withName.Items[0].DisplayName)
	require.Equal(t, roleTestMarker, *withName.Items[0].DisplayName)
	_, err = db.Exec(ctx, `UPDATE users SET public_profile_enabled=FALSE WHERE id=$1`, holder.ID)
	require.NoError(t, err)
	private := requestPage(ownerToken, "", http.StatusOK).Items[0]
	require.Nil(t, private.DisplayName)
	require.False(t, private.HasPublicProfile)
	require.True(t, private.CanMessage)
	_, err = db.Exec(ctx, `UPDATE users SET status='PENDING' WHERE id=$1`, testOwner.ID)
	require.NoError(t, err)
	requestPage(ownerToken, "", http.StatusForbidden)

	// The stored catalog owner has not changed. The live owner has, and the
	// immediately removed signer cannot retrieve a cached page either.
	_, err = db.Exec(ctx, `UPDATE users SET status='APPROVED' WHERE id=$1`, testOwner.ID)
	require.NoError(t, err)
	mu.Lock()
	owner = safeAddress
	mu.Unlock()
	requestPage(ownerToken, "", http.StatusForbidden)
	requestPage(signerToken, cursor, http.StatusBadRequest)
	requestPage(signerToken, "", http.StatusOK)
	mu.Lock()
	safeSigner = external
	mu.Unlock()
	requestPage(signerToken, "", http.StatusForbidden)

	mu.Lock()
	failRead = true
	mu.Unlock()
	requestPage(signerToken, "", http.StatusServiceUnavailable)

	info := func(token string, status int) *bool {
		t.Helper()
		res := roleHTTP(t, a, token, http.MethodGet, strings.TrimSuffix(path, "/holders")+"/info", "")
		require.Equal(t, status, res.Code, res.Body.String())
		if status != http.StatusOK {
			return nil
		}
		require.Equal(t, "private, no-store", res.Header().Get("Cache-Control"))
		var response struct {
			Result struct{ CanViewHolders *bool }
		}
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &response))
		return response.Result.CanViewHolders
	}
	capability := func(token string, allowed bool) {
		t.Helper()
		flag := info(token, http.StatusOK)
		require.NotNil(t, flag)
		require.Equal(t, allowed, *flag)
	}
	mutate := func(sql string, args ...any) {
		t.Helper()
		_, err := db.Exec(ctx, sql, args...)
		require.NoError(t, err)
	}
	makeRegion := func(west, east float64) int64 {
		t.Helper()
		var id int64
		require.NoError(t, db.QueryRow(ctx, `INSERT INTO marketplace_regions (name, boundary, active)
			VALUES ('zq-holder-scope', ST_Multi(ST_MakeEnvelope($1,27,$2,29,4326)), TRUE) RETURNING id`, west, east).Scan(&id))
		t.Cleanup(func() {
			_, err := db.Exec(context.Background(), `DELETE FROM marketplace_regions WHERE id=$1`, id)
			require.NoError(t, err)
		})
		return id
	}
	region := makeRegion(89, 91)
	makeRegion(91, 93)
	mutate(`INSERT INTO marketplace_region_assignments (region_id,user_id) VALUES ($1,$2)`, region, regional.ID)

	// A global role or a matching voucher pin does not depend on the chain
	// provider. A normal signed-in account receives no staff capability hint.
	require.Nil(t, info(holderToken, http.StatusOK))
	for _, token := range []string{adminToken, superToken} {
		capability(token, true)
		require.Len(t, requestPage(token, "", http.StatusOK).Items, 20)
	}
	// A voucher without projected decimals must not present guessed amounts.
	mutate(`UPDATE vouchers SET decimals=NULL WHERE address=$1`, voucher.Hex())
	requestPage(adminToken, "", http.StatusServiceUnavailable)
	mutate(`UPDATE vouchers SET decimals=6 WHERE address=$1`, voucher.Hex())
	mutate(`UPDATE vouchers SET geo_lat=28.125,geo_lng=90.25 WHERE address=$1`, voucher.Hex())
	capability(regionalToken, true)
	regionalPage := requestPage(regionalToken, "", http.StatusOK)
	require.NotNil(t, regionalPage.NextCursor)
	regionalCursor := "?" + url.Values{"cursor": {*regionalPage.NextCursor}}.Encode()
	require.Len(t, requestPage(regionalToken, regionalCursor, http.StatusOK).Items, 3)

	// The same wallet and cursor lose access when the voucher pin moves away.
	// A transient failure of the owner lookup should not break ordinary Info.
	mutate(`UPDATE vouchers SET geo_lat=28.125,geo_lng=92.25 WHERE address=$1`, voucher.Hex())
	capability(regionalToken, false)
	requestPage(regionalToken, regionalCursor, http.StatusServiceUnavailable)
	mu.Lock()
	failRead = false
	owner = common.HexToAddress(testOwner.EthereumAddress)
	mu.Unlock()
	mutate(`UPDATE vouchers SET decimals=NULL WHERE address=$1`, voucher.Hex())
	require.Equal(t, 6, requestPage(adminToken, "", http.StatusOK).Decimals)
	require.Equal(t, 6, requestPage(ownerToken, "", http.StatusOK).Decimals)
	mutate(`UPDATE vouchers SET decimals=6 WHERE address=$1`, voucher.Hex())
	capability(regionalToken, false)
	requestPage(regionalToken, regionalCursor, http.StatusForbidden)
	mutate(`UPDATE users SET geo_lat=28.125,geo_lng=90.25 WHERE id=$1`, testOwner.ID)
	capability(regionalToken, true)
	requestPage(regionalToken, regionalCursor, http.StatusOK)
	regionalResourcePath := "/api/v2/listing-resources/voucher/" + voucher.Hex()
	require.Equal(t, http.StatusNotFound, roleHTTP(t, a, regionalToken, http.MethodGet, regionalResourcePath, "").Code,
		"owner-location access must not grant listing management")

	// The catalog still points to the old owner in scope. Neither that profile
	// nor a removed signer can replace live on-chain ownership evidence.
	mu.Lock()
	owner = safeAddress
	mu.Unlock()
	capability(regionalToken, false)
	requestPage(regionalToken, regionalCursor, http.StatusForbidden)
	mutate(`UPDATE users SET geo_lat=28.125,geo_lng=90.25 WHERE id=$1`, signer.ID)
	mu.Lock()
	safeSigner = common.HexToAddress(signer.EthereumAddress)
	mu.Unlock()
	capability(regionalToken, true)
	requestPage(regionalToken, regionalCursor, http.StatusOK)

	// The signer location grants Holders only for an otherwise visible voucher.
	for _, status := range []string{"pending", "denied", "approved"} {
		active := status != "approved" // test the third case as a retired voucher
		mutate(`UPDATE vouchers SET listing_status=$1,active=$2 WHERE address=$3`, status, active, voucher.Hex())
		info(regionalToken, http.StatusNotFound)
		requestPage(regionalToken, regionalCursor, http.StatusForbidden)
		capability(adminToken, true)
	}
	mutate(`UPDATE vouchers SET active=TRUE,geo_lng=91 WHERE address=$1`, voucher.Hex())
	mutate(`UPDATE users SET geo_lng=91 WHERE id=$1`, signer.ID)
	capability(regionalToken, false) // both points now lie on a shared boundary
	requestPage(regionalToken, regionalCursor, http.StatusForbidden)
	mutate(`UPDATE users SET geo_lng=90.25 WHERE id=$1`, signer.ID)
	requestPage(regionalToken, regionalCursor, http.StatusOK)
	mu.Lock()
	safeSigner = external
	mu.Unlock()
	capability(regionalToken, false)
	requestPage(regionalToken, regionalCursor, http.StatusForbidden)

	mutate(`UPDATE vouchers SET active=FALSE,geo_lng=90.25 WHERE address=$1`, voucher.Hex())
	capability(regionalToken, true) // in-region staff can already view retired detail
	requestPage(regionalToken, regionalCursor, http.StatusOK)
	mutate(`UPDATE marketplace_regions SET active=FALSE WHERE id=$1`, region)
	requestPage(regionalToken, regionalCursor, http.StatusForbidden)
	mutate(`UPDATE marketplace_regions SET active=TRUE WHERE id=$1`, region)
	mutate(`DELETE FROM marketplace_region_assignments WHERE region_id=$1 AND user_id=$2`, region, regional.ID)
	requestPage(regionalToken, regionalCursor, http.StatusForbidden)
	setRoleDirectly(t, a, admin.ID, "USER")
	requestPage(adminToken, "", http.StatusForbidden)
}
