package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/cosmo-local-credit/clc-core/internal/store"
	"github.com/cosmo-local-credit/clc-core/internal/worker"
	apiresp "github.com/cosmo-local-credit/clc-core/pkg/api"
	"github.com/ethereum/go-ethereum/common"
	"github.com/google/uuid"
	"github.com/grassrootseconomics/ethutils"
	"github.com/labstack/echo/v5"
	"github.com/riverqueue/river"
)

func (a *API) deployPoolHandler(c *echo.Context) error {
	req := apiresp.DeployPoolRequest{}

	if err := c.Bind(&req); err != nil {
		return handleBindError(c, err)
	}

	// Normalize before validating so the length cap counts the name that is
	// actually deployed, and so the uniqueness probe below compares the same
	// bytes the SwapPool constructor receives. Padding must not smuggle a
	// duplicate past the check.
	req.Name = store.NormalizeCatalogTerm(req.Name)

	if err := c.Validate(req); err != nil {
		return a.handleValidateError(c, err)
	}

	if req.Name == "" {
		return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok:          false,
			ErrCode:     apiresp.ErrCodeValidationFailed,
			Description: "Validation failed: name must not be blank",
		})
	}

	if req.QuoterType == "" {
		req.QuoterType = "relative"
	}

	if req.QuoterType == "oracle" {
		if req.BaseCurrency == "" {
			return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
				Ok:          false,
				ErrCode:     apiresp.ErrCodeValidationFailed,
				Description: "Validation failed: baseCurrency is required when quoterType is oracle",
			})
		}
		if !common.IsHexAddress(req.BaseCurrency) {
			return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
				Ok:          false,
				ErrCode:     apiresp.ErrCodeValidationFailed,
				Description: "Validation failed: baseCurrency must be a valid hex address",
			})
		}
		if common.HexToAddress(req.BaseCurrency) == ethutils.ZeroAddress {
			return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
				Ok:          false,
				ErrCode:     apiresp.ErrCodeValidationFailed,
				Description: "Validation failed: baseCurrency must not be the zero address",
			})
		}
	}

	feePercent, feeParseErr := strconv.ParseFloat(req.FeePolicyDefault, 64)
	if feeParseErr != nil || feePercent < 0 || feePercent > 100 {
		return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok:          false,
			ErrCode:     apiresp.ErrCodeValidationFailed,
			Description: "feePolicyDefault must be a number between 0 and 100",
		})
	}

	// feeAddress is deliberately not tied to feesDecoupled. SwapPool credits
	// fees[token] and settles withdraw() to feeAddress in both modes; decoupling
	// only reserves the accrued balance from withdrawable liquidity. Refusing a
	// recipient on a coupled pool left its fees going to whoever deployed it,
	// with no way for the client to say otherwise.
	if req.FeeAddress != "" && feePercent == 0 {
		return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok:          false,
			ErrCode:     apiresp.ErrCodeValidationFailed,
			Description: "feeAddress requires a non-zero feePolicyDefault",
		})
	}

	callerType, _ := c.Get("callerType").(string)
	callerUserID, _ := c.Get("callerUserID").(uint64)

	ctx := c.Request().Context()

	identity := a.poolListingIdentity(c, req.Owner, req.GeoLat, req.GeoLng)
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := a.store.LockListingPolicy(ctx, tx); err != nil {
		return err
	}
	preview, err := a.store.PreviewPoolListingFor(ctx, tx, req.GeoLat, req.GeoLng, identity, nil)
	if errors.Is(err, store.ErrListingPin) {
		return invalidRegionRequest(c, err.Error())
	}
	if err != nil {
		return err
	}
	if !listingPreviewMatches(preview, req.ListingPolicyVersion) {
		return listingPreviewConflict(c, preview)
	}

	// Give an early conflict response; the atomic reservation below also
	// protects against concurrent requests claiming the same recipient name.
	nameTaken, err := a.store.PoolDisplayNameTaken(ctx, tx, req.Name, nil)
	if err != nil {
		return handlePostgresError(c, err)
	}
	if nameTaken {
		return handleConflictError(c, "a pool with this name already exists")
	}

	tags, handled, err := a.ensureTokenTags(c, tx, req.Tags)
	if handled || err != nil {
		return err
	}
	req.Tags = tags
	unitOfAccount, handled, err := a.ensureUnitOfAccount(c, tx, req.UnitOfAccount)
	if handled || err != nil {
		return err
	}
	if req.QuoterType == "oracle" && unitOfAccount.IsCustom {
		return vocabularyValidationError(c, "custom units of account cannot use oracle pricing")
	}
	req.UnitOfAccount = unitOfAccount.Value

	// Service tokens and administrators retain their deployment exemption.
	if callerType == "user" {
		callerRole, _ := c.Get("callerRole").(string)
		if !store.IsAdministrativeRole(callerRole) {
			if err := a.store.CheckUserResourceLimit(ctx, tx, callerUserID, "pools"); err != nil {
				return handleResourceLimitError(c, err)
			}
		}
	}

	swapPoolPC, err := a.store.GetPlatformContracts(ctx, tx, a.chainID, "SWAPPOOL")
	if err != nil {
		return handlePostgresError(c, err)
	}

	tokenIndexPC, err := a.store.GetPlatformContracts(ctx, tx, a.chainID, "TOKEN_UNIQUE_SYMBOL_INDEX")
	if err != nil {
		return handlePostgresError(c, err)
	}

	limiterPC, err := a.store.GetPlatformContracts(ctx, tx, a.chainID, "LIMITER")
	if err != nil {
		return handlePostgresError(c, err)
	}

	feePolicyPC, err := a.store.GetPlatformContracts(ctx, tx, a.chainID, "FEE_POLICY")
	if err != nil {
		return handlePostgresError(c, err)
	}

	protocolFeeController, err := a.store.GetProtocolAddress(ctx, tx, "protocol_fee_controller")
	if err != nil {
		return handlePostgresError(c, err)
	}

	decimalQuoterAddr, err := a.store.GetProtocolAddress(ctx, tx, "decimal_quoter")
	if err != nil {
		return handlePostgresError(c, err)
	}

	trackingID := uuid.NewString()
	if err := a.store.ReserveDeploymentIdentity(ctx, tx, trackingID, "pool", req.Name, req.Symbol); err != nil {
		return handlePostgresError(c, err)
	}

	args := worker.DeployPoolArgs{
		TrackingID:                 trackingID,
		PoolName:                   req.Name,
		PoolSymbol:                 req.Symbol,
		PoolDecimals:               req.Decimals,
		Owner:                      req.Owner,
		QuoterType:                 req.QuoterType,
		FeesDecoupled:              req.FeesDecoupled,
		FeeAddress:                 req.FeeAddress,
		FeePolicyDefaultFee:        req.FeePolicyDefault,
		BaseCurrency:               req.BaseCurrency,
		UnitOfAccount:              req.UnitOfAccount,
		FactoryAddress:             swapPoolPC.FactoryAddress,
		SwapPoolImplAddress:        swapPoolPC.ImplementationAddress,
		TokenIndexImplAddress:      tokenIndexPC.ImplementationAddress,
		LimiterImplAddress:         limiterPC.ImplementationAddress,
		FeePolicyImplAddress:       feePolicyPC.ImplementationAddress,
		DecimalQuoterAddress:       decimalQuoterAddr,
		ProtocolFeeController:      protocolFeeController,
		SwapPoolPlatformContractID: swapPoolPC.ID,
		Description:                req.Description,
		Website:                    req.Website,
		Email:                      req.Email,
		Phone:                      req.Phone,
		Terms:                      req.Terms,
		LocationName:               req.LocationName,
		GeoLat:                     req.GeoLat,
		GeoLng:                     req.GeoLng,
		ImageURL:                   req.ImageURL,
		BannerURL:                  req.BannerURL,
		Tags:                       req.Tags,
	}

	switch req.QuoterType {
	case "oracle":
		quoterPC, err := a.store.GetPlatformContracts(ctx, tx, a.chainID, "ORACLE_QUOTER")
		if err != nil {
			return handlePostgresError(c, err)
		}
		args.QuoterImplAddress = quoterPC.ImplementationAddress
	case "relative":
		quoterPC, err := a.store.GetPlatformContracts(ctx, tx, a.chainID, "RELATIVE_QUOTER")
		if err != nil {
			return handlePostgresError(c, err)
		}
		args.QuoterImplAddress = quoterPC.ImplementationAddress
	}

	listingStatus := store.ListingApproved
	if preview.Policy == store.ListingRequiresApproval {
		if err := a.store.RecordPoolDeploymentReview(ctx, tx, trackingID, callerUserID, preview); err != nil {
			return err
		}
		listingStatus = store.ListingPending
	}
	if handled, err := a.recordPoolListingTrust(c, tx, identity.Actor, preview, trackingID); handled || err != nil {
		return err
	}
	_, err = a.queueClient.InsertTx(ctx, tx, args, &river.InsertOpts{MaxAttempts: 1})
	if err != nil {
		return handlePostgresError(c, err)
	}

	// Record the deployment against the user so they can track it and so quota is enforced.
	if callerType == "user" {
		if err := a.store.InsertUserDeployment(ctx, tx, store.UserDeployment{
			UserID:       callerUserID,
			TrackingID:   trackingID,
			ResourceType: "POOL",
		}); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return handlePostgresError(c, err)
	}

	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok:          true,
		Description: "Pool deploy request accepted",
		Result: map[string]any{
			"trackingId":    trackingID,
			"listingStatus": listingStatus,
		},
	})
}

func (a *API) deployTokenHandler(c *echo.Context) error {
	req := apiresp.DeployTokenRequest{}

	if err := c.Bind(&req); err != nil {
		return handleBindError(c, err)
	}

	// See deployPoolHandler: normalized before validation so the cap and the
	// uniqueness probe both see the name the ERC20 constructor will receive.
	req.Name = store.NormalizeCatalogTerm(req.Name)

	if err := c.Validate(req); err != nil {
		return a.handleValidateError(c, err)
	}

	if req.Name == "" {
		return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok:          false,
			ErrCode:     apiresp.ErrCodeValidationFailed,
			Description: "Validation failed: name must not be blank",
		})
	}

	displaySymbol, valid := normalizeDisplaySymbol(req.DisplaySymbol)
	if !valid {
		return invalidDisplaySymbol(c)
	}
	preferredNative := req.Symbol
	if displaySymbol != nil {
		preferredNative = *displaySymbol
	} else {
		normalized, valid := store.NormalizeVoucherDisplaySymbol(req.Symbol)
		if !valid {
			return invalidDisplaySymbol(c)
		}
		// Preserve the old request's exact contract ticker while explicitly
		// persisting its equivalent CLC label.
		displaySymbol = &normalized
	}

	callerType, _ := c.Get("callerType").(string)
	callerUserID, _ := c.Get("callerUserID").(uint64)

	ctx := c.Request().Context()
	identity := a.regionalListingIdentity(c, store.ListingVoucher, req.Owner, req.GeoLat, req.GeoLng)

	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := a.store.LockListingPolicy(ctx, tx); err != nil {
		return err
	}
	preview, err := a.store.PreviewResourceListingFor(ctx, tx, store.ListingVoucher, req.GeoLat, req.GeoLng, identity, nil)
	if err != nil {
		return regionalResourceError(c, err)
	}
	if req.ListingPolicyVersion != "" && preview.PolicyVersion != req.ListingPolicyVersion {
		return listingPreviewConflict(c, preview)
	}

	// Preserve the existing voucher label check. Only recipient names and
	// voucher/pool symbols participate in the shared atomic claims.
	nameTaken, err := a.store.VoucherDisplayNameTaken(ctx, tx, req.Name, nil)
	if err != nil {
		return handlePostgresError(c, err)
	}
	if nameTaken {
		return handleConflictError(c, "a voucher with this name already exists")
	}

	tags, handled, err := a.ensureTokenTags(c, tx, req.Tags)
	if handled || err != nil {
		return err
	}
	req.Tags = tags
	if strings.TrimSpace(req.VoucherUoa) != "" {
		unitOfAccount, handled, err := a.ensureUnitOfAccount(c, tx, req.VoucherUoa)
		if handled || err != nil {
			return err
		}
		req.VoucherUoa = unitOfAccount.Value
	}

	// Service tokens and administrators retain their deployment exemption.
	if callerType == "user" {
		callerRole, _ := c.Get("callerRole").(string)
		if !store.IsAdministrativeRole(callerRole) {
			if err := a.store.CheckUserResourceLimit(ctx, tx, callerUserID, "vouchers"); err != nil {
				return handleResourceLimitError(c, err)
			}
		}
	}

	pc, err := a.store.GetPlatformContracts(ctx, tx, a.chainID, "ERC20")
	if err != nil {
		return handlePostgresError(c, err)
	}

	trackingID := uuid.NewString()
	status := store.ListingApproved
	if preview.Policy == store.ListingRequiresApproval {
		if err := a.store.RecordVoucherDeploymentReview(ctx, tx, trackingID, callerUserID, preview); err != nil {
			return err
		}
		status = store.ListingPending
	}
	if handled, err := a.recordPoolListingTrust(c, tx, identity.Actor, preview, trackingID); handled || err != nil {
		return err
	}
	native, err := a.store.ReserveVoucherDeploymentSymbols(ctx, tx, trackingID, preferredNative, *displaySymbol, req.DisplaySymbol != nil)
	if err != nil {
		return handlePostgresError(c, err)
	}

	_, err = a.queueClient.InsertTx(ctx, tx, worker.DeployTokenArgs{
		TrackingID:            trackingID,
		Name:                  req.Name,
		Symbol:                native,
		DisplaySymbol:         displaySymbol,
		Decimals:              req.Decimals,
		Owner:                 req.Owner,
		ExpiryTimestamp:       req.ExpiryTimestamp,
		FactoryAddress:        pc.FactoryAddress,
		ImplementationAddress: pc.ImplementationAddress,
		PlatformContractID:    pc.ID,
		Description:           req.Description,
		Website:               req.Website,
		Email:                 req.Email,
		Phone:                 req.Phone,
		Terms:                 req.Terms,
		VoucherUoa:            req.VoucherUoa,
		VoucherValue:          req.VoucherValue,
		LocationName:          req.LocationName,
		GeoLat:                req.GeoLat,
		GeoLng:                req.GeoLng,
		IconURL:               req.IconURL,
		BannerURL:             req.BannerURL,
		MarkerIcon:            req.MarkerIcon,
		MarkerColor:           req.MarkerColor,
		Tags:                  req.Tags,
	}, &river.InsertOpts{MaxAttempts: 1})
	if err != nil {
		return handlePostgresError(c, err)
	}

	// Record the deployment against the user so they can track it and so quota is enforced.
	if callerType == "user" {
		if err := a.store.InsertUserDeployment(ctx, tx, store.UserDeployment{
			UserID:       callerUserID,
			TrackingID:   trackingID,
			ResourceType: "TOKEN",
		}); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return handlePostgresError(c, err)
	}

	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok:          true,
		Description: "Token deploy request accepted",
		Result: map[string]any{
			"trackingId":    trackingID,
			"listingStatus": status,
		},
	})
}

func (a *API) tokenTagsHandler(c *echo.Context) error {
	ctx := c.Request().Context()

	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	tags, err := a.store.ListTokenTags(ctx, tx)
	if err != nil {
		return handlePostgresError(c, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return handlePostgresError(c, err)
	}

	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok:          true,
		Description: "Available token tags",
		Result: map[string]any{
			"tags": tags,
		},
	})
}

func (a *API) oracleFeedsHandler(c *echo.Context) error {
	chainID, err := parseOracleFeedChainID(c.QueryParam("chainId"), a.chainID)
	if err != nil {
		return c.JSON(http.StatusBadRequest, apiresp.ErrResponse{
			Ok:          false,
			ErrCode:     apiresp.ErrCodeValidationFailed,
			Description: "chainId must be a positive integer",
		})
	}

	ctx := c.Request().Context()
	tx, err := a.store.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	feeds, err := a.store.ListOracleFeeds(ctx, tx, chainID)
	if err != nil {
		return handlePostgresError(c, err)
	}

	if err := tx.Commit(ctx); err != nil {
		return handlePostgresError(c, err)
	}

	return c.JSON(http.StatusOK, apiresp.OKResponse{
		Ok:          true,
		Description: "Available oracle feeds",
		Result: map[string]any{
			"feeds": feeds,
		},
	})
}

func parseOracleFeedChainID(raw string, fallback int64) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		if fallback <= 0 {
			return 0, fmt.Errorf("invalid fallback chain id %d", fallback)
		}
		return fallback, nil
	}

	chainID, err := strconv.ParseInt(value, 10, 64)
	if err != nil || chainID <= 0 {
		return 0, fmt.Errorf("invalid chain id %q", raw)
	}
	return chainID, nil
}
