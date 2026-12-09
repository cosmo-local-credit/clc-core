package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/cosmo-local-credit/clc-core/internal/safe"
	"github.com/cosmo-local-credit/clc-core/internal/store"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/labstack/echo/v5"
	"github.com/lmittmann/w3/module/eth"
)

const (
	voucherHolderPageSize        = 20
	voucherHolderCacheTTL        = 30 * time.Second
	voucherHolderCacheBytes      = 8 << 20
	voucherHolderConcurrentReads = 4
	voucherHolderQueryTimeout    = 4 * time.Second
)

var (
	errVoucherHolderAccessDenied = errors.New("you do not have access to these voucher holders")
	errVoucherHolderCapacity     = errors.New("voucher holder query capacity is full")
)

type (
	voucherHolderCursor struct {
		Snapshot int64  `json:"s"`
		Balance  string `json:"b"`
		Address  string `json:"a"`
		Scope    string `json:"q"`
	}

	voucherHolderItem struct {
		Address                 string                  `json:"address"`
		BalanceRaw              string                  `json:"balanceRaw"`
		HolderKind              store.VoucherHolderKind `json:"holderKind"`
		DisplayName             *string                 `json:"displayName"`
		CanMessage              bool                    `json:"canMessage"`
		HasPublicProfile        bool                    `json:"hasPublicProfile"`
		HasPublicSignerProfiles bool                    `json:"hasPublicSignerProfiles,omitempty"`
	}

	voucherHolderPage struct {
		Symbol     string              `json:"symbol"`
		Decimals   int                 `json:"decimals"`
		Items      []voucherHolderItem `json:"items"`
		NextCursor *string             `json:"nextCursor"`
	}
)

func parseVoucherHolderCursor(raw, scope string) (*voucherHolderCursor, error) {
	if raw == "" {
		return nil, nil
	}
	invalid := errors.New("invalid voucher holder cursor")
	if len(raw) > 512 {
		return nil, invalid
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, invalid
	}
	var cursor voucherHolderCursor
	if err := json.Unmarshal(data, &cursor); err != nil || cursor.Scope != scope ||
		cursor.Snapshot <= 0 || !common.IsHexAddress(cursor.Address) || common.HexToAddress(cursor.Address) == (common.Address{}) {
		return nil, invalid
	}
	balance, ok := new(big.Int).SetString(cursor.Balance, 10)
	if !ok || balance.Sign() <= 0 || balance.BitLen() > 256 || balance.String() != cursor.Balance {
		return nil, invalid
	}
	cursor.Address = strings.ToLower(common.HexToAddress(cursor.Address).Hex())
	return &cursor, nil
}

func hasActiveVoucherHolderSession(c *echo.Context) bool {
	_, address, _ := getUserClaims(c)
	status, _ := c.Get("callerStatus").(string)
	return status == "APPROVED" && callerLifecycle(c) == store.LifecycleActive &&
		common.IsHexAddress(address) && common.HexToAddress(address) != (common.Address{})
}

func (a *API) voucherHolderChainHead(ctx context.Context) (*big.Int, error) {
	if a.chainProvider == nil || a.chainProvider.Client == nil || a.chainID <= 0 {
		return nil, errors.New("voucher ownership verification is unavailable")
	}
	var chainID uint64
	var head *big.Int
	if err := a.chainProvider.Client.CallCtx(ctx, eth.ChainID().Returns(&chainID), eth.BlockNumber().Returns(&head)); err != nil {
		return nil, err
	}
	if chainID != uint64(a.chainID) || head == nil || !head.IsUint64() {
		return nil, errors.New("voucher ownership provider is unavailable for this chain")
	}
	return head, nil
}

// Both the private capability and each holder page use this check. The
// session middleware has already revalidated the caller's role. When scope
// depends on controllers, resolve them at one chain head without a database
// transaction, then batch the current location and assignment checks.
func (a *API) authorizeVoucherHolders(ctx context.Context, address string, actor store.RegionActor, role string) (*big.Int, error) {
	if store.IsAdministrativeRole(role) {
		return nil, nil
	}
	regional := store.IsRegionalAdminRole(role)
	if regional {
		matched, err := a.store.RegionalVoucherHolderAccess(ctx, actor, a.chainID, address, nil)
		if err != nil || matched {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, safeReadTimeout)
	defer cancel()
	head, err := a.voucherHolderChainHead(ctx)
	if err != nil {
		return nil, err
	}
	var owner common.Address
	if err := a.chainProvider.Client.CallCtx(ctx, eth.CallFunc(common.HexToAddress(address), retirementOwnerFunc).AtBlock(head).Returns(&owner)); err != nil {
		return nil, err
	}
	if owner == (common.Address{}) {
		return nil, errVoucherHolderAccessDenied
	}
	viewer := common.HexToAddress(actor.Address)
	if owner == viewer {
		return head, nil
	}

	state, err := safe.NewReader(a.chainProvider).ReadSafe(ctx, owner, head.Uint64())
	if err != nil && !errors.Is(err, safe.ErrNotSafe) {
		return nil, err
	}
	var signers []common.Address
	if state != nil && state.Threshold > 0 {
		signers = state.Owners
		if slices.Contains(signers, viewer) {
			return head, nil
		}
	}
	if regional {
		controllers := make([]string, 0, len(signers)+1)
		controllers = append(controllers, strings.ToLower(owner.Hex()))
		for _, signer := range signers {
			controllers = append(controllers, strings.ToLower(signer.Hex()))
		}
		matched, err := a.store.RegionalVoucherHolderAccess(ctx, actor, a.chainID, address, controllers)
		if err != nil || matched {
			return head, err
		}
	}
	return nil, errVoucherHolderAccessDenied
}

func (a *API) voucherHolderDecimals(ctx context.Context, subject store.VoucherHolderSubject, head *big.Int) (int, error) {
	if subject.Decimals != nil {
		if *subject.Decimals < 0 || *subject.Decimals > 255 {
			return 0, errors.New("invalid voucher decimals")
		}
		return *subject.Decimals, nil
	}
	ctx, cancel := context.WithTimeout(ctx, safeReadTimeout)
	defer cancel()
	if head == nil {
		var err error
		head, err = a.voucherHolderChainHead(ctx)
		if err != nil {
			return 0, err
		}
	}
	var decimals uint8
	err := a.chainProvider.Client.CallCtx(ctx, eth.CallFunc(common.HexToAddress(subject.Address), retirementDecimalsFunc).AtBlock(head).Returns(&decimals))
	return int(decimals), err
}

func (a *API) loadVoucherHolderBalances(ctx context.Context, address string, cursor *voucherHolderCursor) ([]store.FederationVoucherHolder, error) {
	if a.federationStore == nil {
		return nil, errors.New("the indexer is unavailable")
	}
	key := fmt.Sprintf("%d:%s", a.chainID, address)
	var snapshot *int64
	var afterBalance *string
	var afterAddress string
	if cursor != nil {
		snapshot, afterBalance, afterAddress = &cursor.Snapshot, &cursor.Balance, cursor.Address
		key += fmt.Sprintf(":%d:%s:%s", cursor.Snapshot, cursor.Balance, cursor.Address)
	}
	result := a.voucherHolderLoads.DoChan(key, func() (any, error) {
		if cached, ok := a.voucherHolderCache.get(key); ok {
			return cached, nil
		}
		select {
		case a.voucherHolderSlots <- struct{}{}:
			defer func() { <-a.voucherHolderSlots }()
		default:
			return nil, errVoucherHolderCapacity
		}
		// The shared load has its own budget. A user leaving the page must not
		// cancel a balance result another authorized viewer is waiting for.
		loadCtx, cancel := context.WithTimeout(context.Background(), voucherHolderQueryTimeout)
		defer cancel()
		rows, err := a.federationStore.ListVoucherHolderBalances(loadCtx, address, snapshot, afterBalance, afterAddress, voucherHolderPageSize+1)
		if err != nil {
			return nil, err
		}
		a.voucherHolderCache.set(key, rows)
		return rows, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case loaded := <-result:
		if loaded.Err != nil {
			return nil, loaded.Err
		}
		rows, ok := loaded.Val.([]store.FederationVoucherHolder)
		if !ok {
			return nil, errors.New("invalid cached voucher holder page")
		}
		return rows, nil
	}
}

func voucherHoldersUnavailable(c *echo.Context, description string) error {
	c.Response().Header().Set("Retry-After", "2")
	return c.JSON(http.StatusServiceUnavailable, apiresp.ErrResponse{
		Ok: false, ErrCode: apiresp.ErrCodeInternalServerError, Description: description,
	})
}

func (a *API) voucherHolderReadAddress(c *echo.Context) (string, bool, error) {
	setPrivateNoStore(c)
	if !hasActiveVoucherHolderSession(c) {
		return "", true, handleForbiddenError(c, "an active approved account is required")
	}
	address, handled, err := adminUserAddress(c)
	if handled || err != nil {
		return "", handled, err
	}
	if a.chainID <= 0 {
		return "", true, voucherHoldersUnavailable(c, "Could not verify voucher ownership. Please retry.")
	}
	return address, false, nil
}

func (a *API) voucherHolderReadSubject(c *echo.Context, address string) (*store.VoucherHolderSubject, *big.Int, error) {
	ctx := c.Request().Context()
	subject, err := a.store.GetVoucherHolderSubject(ctx, address, a.chainID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, voucherProfileNotFoundError(c)
	}
	if err != nil {
		return nil, nil, handlePostgresError(c, err)
	}
	_, _, role := getUserClaims(c)
	head, err := a.authorizeVoucherHolders(ctx, subject.Address, regionActor(c), role)
	if errors.Is(err, errVoucherHolderAccessDenied) {
		return nil, nil, handleForbiddenError(c, err.Error())
	}
	if err != nil {
		return nil, nil, voucherHoldersUnavailable(c, "Could not verify access to voucher holders. Please retry.")
	}
	return &subject, head, nil
}

func (a *API) voucherHoldersHandler(c *echo.Context) error {
	address, handled, err := a.voucherHolderReadAddress(c)
	if handled || err != nil {
		return err
	}
	_, callerAddress, _ := getUserClaims(c)
	scopeHash := sha256.Sum256(fmt.Appendf(nil, "%d:%s:%s", a.chainID, strings.ToLower(address), strings.ToLower(callerAddress)))
	scope := hex.EncodeToString(scopeHash[:16])
	cursor, err := parseVoucherHolderCursor(c.QueryParam("cursor"), scope)
	if err != nil {
		return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok: false, ErrCode: apiresp.ErrCodeValidationFailed, Description: err.Error(),
		})
	}
	ctx := c.Request().Context()
	subject, head, err := a.voucherHolderReadSubject(c, address)
	if subject == nil || err != nil {
		return err
	}
	decimals, err := a.voucherHolderDecimals(ctx, *subject, head)
	if err != nil {
		return voucherHoldersUnavailable(c, "Could not read voucher decimals. Please retry.")
	}

	rows, err := a.loadVoucherHolderBalances(ctx, common.HexToAddress(subject.Address).Hex(), cursor)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !errors.Is(err, errVoucherHolderCapacity) {
			a.logg.ErrorContext(ctx, "read voucher holder balances", "voucher", address, "err", err)
		}
		return voucherHoldersUnavailable(c, "Could not load voucher holders. Please retry.")
	}
	page := voucherHolderPage{
		Symbol: subject.Symbol, Decimals: decimals, Items: make([]voucherHolderItem, 0, min(len(rows), voucherHolderPageSize)),
	}
	if len(rows) > voucherHolderPageSize {
		rows = rows[:voucherHolderPageSize]
		last := rows[len(rows)-1]
		data, err := json.Marshal(voucherHolderCursor{Snapshot: last.Snapshot, Balance: last.BalanceRaw, Address: last.Address, Scope: scope})
		if err != nil {
			return err
		}
		next := base64.RawURLEncoding.EncodeToString(data)
		page.NextCursor = &next
	}
	if len(rows) > 0 {
		addresses := make([]string, 0, len(rows))
		for _, row := range rows {
			addresses = append(addresses, row.Address)
		}
		identities, err := a.store.ListVoucherHolderIdentities(ctx, addresses, a.chainID, callerAddress)
		if err != nil {
			return handlePostgresError(c, err)
		}
		byAddress := make(map[string]store.VoucherHolderIdentity, len(identities))
		for _, identity := range identities {
			byAddress[identity.Address] = identity
		}
		for _, row := range rows {
			identity, found := byAddress[row.Address]
			if !found {
				identity.Kind = store.VoucherHolderAddress
			}
			page.Items = append(page.Items, voucherHolderItem{
				Address:                 common.HexToAddress(row.Address).Hex(),
				BalanceRaw:              row.BalanceRaw,
				HolderKind:              identity.Kind,
				DisplayName:             identity.DisplayName,
				HasPublicProfile:        identity.HasPublicProfile,
				CanMessage:              identity.CanMessage,
				HasPublicSignerProfiles: identity.HasPublicSignerProfiles,
			})
		}
	}
	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok: true, Description: "Indexed voucher holders",
		Result: map[string]any{"symbol": page.Symbol, "decimals": page.Decimals, "items": page.Items, "nextCursor": page.NextCursor},
	})
}

func voucherHolderNotFound(c *echo.Context) error {
	return c.JSON(http.StatusNotFound, apiresp.ErrResponse{
		Ok: false, ErrCode: apiresp.ErrCodeNotFound, Description: "Voucher holder not found",
	})
}

func (a *API) voucherHolderSignerProfilesHandler(c *echo.Context) error {
	address, handled, err := a.voucherHolderReadAddress(c)
	if handled || err != nil {
		return err
	}
	safeAddress := c.Param("safeAddress")
	if !common.IsHexAddress(safeAddress) || common.HexToAddress(safeAddress) == (common.Address{}) {
		return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok: false, ErrCode: apiresp.ErrCodeValidationFailed, Description: "Invalid multisig address",
		})
	}
	subject, _, err := a.voucherHolderReadSubject(c, address)
	if subject == nil || err != nil {
		return err
	}
	ctx := c.Request().Context()
	profiles, err := a.store.VoucherHolderSignerProfiles(ctx, a.chainID, safeAddress)
	if errors.Is(err, pgx.ErrNoRows) {
		return voucherHolderNotFound(c)
	}
	if err != nil {
		return handlePostgresError(c, err)
	}
	if a.federationStore == nil {
		return voucherHoldersUnavailable(c, "Could not verify the voucher holder. Please retry.")
	}
	select {
	case a.voucherHolderSlots <- struct{}{}:
		defer func() { <-a.voucherHolderSlots }()
	default:
		return voucherHoldersUnavailable(c, "Could not verify the voucher holder. Please retry.")
	}
	readCtx, cancel := context.WithTimeout(ctx, voucherHolderQueryTimeout)
	defer cancel()
	positive, err := a.federationStore.VoucherHolderHasBalance(readCtx, common.HexToAddress(subject.Address).Hex(), safeAddress)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		a.logg.ErrorContext(ctx, "verify multisig voucher holder", "voucher", address, "err", err)
		return voucherHoldersUnavailable(c, "Could not verify the voucher holder. Please retry.")
	}
	if !positive {
		return voucherHolderNotFound(c)
	}
	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok: true, Description: "Voucher holder signer profiles", Result: map[string]any{"profiles": profiles},
	})
}
