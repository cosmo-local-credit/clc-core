package api

import (
	"time"
)

type (
	OKResponse struct {
		Ok          bool           `json:"ok"`
		Description string         `json:"description"`
		Result      map[string]any `json:"result"`
	}

	ErrResponse struct {
		Ok          bool   `json:"ok"`
		Description string `json:"description"`
		ErrCode     string `json:"code"`
		// Result carries machine-readable detail for the few errors a client
		// acts on, e.g. the tracking id of an already-pending registration.
		Result map[string]any `json:"result,omitempty"`
	}

	DeployPoolRequest struct {
		ListingPolicyVersion string `json:"listingPolicyVersion,omitempty" validate:"omitempty,len=64"`
		// max mirrors pools_display_name_valid (migration 032): a name that
		// deploys must also be settable as a display_name override later.
		Name     string `json:"name" validate:"required,max=80"`
		Symbol   string `json:"symbol" validate:"required"`
		Decimals string `json:"decimals" validate:"required"`
		Owner    string `json:"owner" validate:"required,eth_addr_checksum"`
		// Required: the worker has no default. An omitted type took the
		// oracle/relative branch, found no implementation to deploy against
		// and failed the job, which with MaxAttempts 1 is not retried.
		QuoterType    string `json:"quoterType" validate:"required,oneof=decimal oracle relative"`
		FeesDecoupled bool   `json:"feesDecoupled"`
		// Where decoupled fees are paid. Defaults to the owner, which is what every
		// deploy did before the field existed; meaningful only with FeesDecoupled,
		// since coupled fees stay in the pool's own liquidity.
		FeeAddress       string   `json:"feeAddress,omitempty" validate:"omitempty,eth_addr_checksum"`
		FeePolicyDefault string   `json:"feePolicyDefault" validate:"required"`
		BaseCurrency     string   `json:"baseCurrency,omitempty" validate:"omitempty,eth_addr_checksum"`
		UnitOfAccount    string   `json:"unitOfAccount" validate:"required,max=32"`
		Description      string   `json:"description,omitempty"`
		Website          string   `json:"website,omitempty" validate:"omitempty,url"`
		Email            string   `json:"email,omitempty" validate:"omitempty,email"`
		Phone            string   `json:"phone,omitempty"`
		Terms            string   `json:"terms,omitempty" validate:"omitempty,max=5000"`
		LocationName     string   `json:"locationName,omitempty"`
		GeoLat           *float64 `json:"geoLat,omitempty" validate:"omitempty,min=-90,max=90"`
		GeoLng           *float64 `json:"geoLng,omitempty" validate:"omitempty,min=-180,max=180"`
		// http_url, not url: the latter accepts ftp:, data: and javascript:, and a
		// deploy is validated long before the catalog's HTTP-only constraint sees
		// the value — by which point the transaction has been signed and its nonce
		// spent, with MaxAttempts 1 and no retry.
		ImageURL  string   `json:"imageUrl,omitempty"  validate:"omitempty,http_url"`
		BannerURL string   `json:"bannerUrl,omitempty" validate:"omitempty,http_url"`
		Tags      []string `json:"tags,omitempty"`
	}

	DeployTokenRequest struct {
		ListingPolicyVersion string  `json:"listingPolicyVersion,omitempty" validate:"omitempty,len=64,hexadecimal"`
		DisplaySymbol        *string `json:"displaySymbol,omitempty"`
		// max mirrors vouchers_display_name_valid (migration 030), for the reason
		// DeployPoolRequest gives above.
		Name            string `json:"name" validate:"required,max=120"`
		Symbol          string `json:"symbol" validate:"required"`
		Decimals        string `json:"decimals" validate:"required"`
		Owner           string `json:"owner" validate:"required,eth_addr_checksum"`
		ExpiryTimestamp string `json:"expiryTimestamp,omitempty" validate:"omitempty"`
		Description     string `json:"description,omitempty"`
		Website         string `json:"website,omitempty" validate:"omitempty,url"`
		Email           string `json:"email,omitempty" validate:"omitempty,email"`
		Phone           string `json:"phone,omitempty"`
		// Terms is either a link to the publisher's terms or the terms themselves,
		// written as Markdown. The column is TEXT with no format constraint, so the
		// only rule is a size cap; clients tell the two apart by whether the value
		// parses as an http(s) URL.
		Terms        string   `json:"terms,omitempty" validate:"omitempty,max=5000"`
		VoucherUoa   string   `json:"voucherUoa,omitempty" validate:"omitempty,max=32"`
		VoucherValue *float64 `json:"voucherValue,omitempty" validate:"omitempty,gte=0"`
		LocationName string   `json:"locationName,omitempty"`
		GeoLat       *float64 `json:"geoLat,omitempty" validate:"omitempty,min=-90,max=90"`
		GeoLng       *float64 `json:"geoLng,omitempty" validate:"omitempty,min=-180,max=180"`
		// Off-chain catalog metadata, carried through the deploy so a voucher
		// created with an icon still has one once its address exists. Never
		// written on-chain.
		//
		// http_url rather than url, for the reason DeployPoolRequest gives above:
		// deployed_tokens_image_urls_http would otherwise reject the metadata in the
		// worker, after the deploy transaction is already signed and broadcast.
		IconURL   string   `json:"iconUrl,omitempty"   validate:"omitempty,http_url"`
		BannerURL string   `json:"bannerUrl,omitempty" validate:"omitempty,http_url"`
		Tags      []string `json:"tags,omitempty"`
		// The map marker's glyph and colour, from MarkerIcons and MarkerColors.
		// Empty means automatic. Checked here because the worker's foreign key
		// would only reject a bad value after the deploy is signed.
		MarkerIcon  string `json:"markerIcon,omitempty"  validate:"omitempty,oneof=basket hand-coin coupon food farm tools health education"`
		MarkerColor string `json:"markerColor,omitempty" validate:"omitempty,oneof=blue purple orange pink cyan brown"`
	}

	RegisterVersionRequest struct {
		Version               string `json:"version" validate:"required"`
		ContractType          string `json:"contractType" validate:"required,oneof=ERC20 ERC20_DEMURRAGE SWAPPOOL TOKEN_UNIQUE_SYMBOL_INDEX LIMITER FEE_POLICY ORACLE_QUOTER RELATIVE_QUOTER"`
		ImplementationAddress string `json:"implementationAddress" validate:"required,eth_addr_checksum"`
	}

	UpgradeTokenRequest struct {
		Address string `json:"address" validate:"required,eth_addr_checksum"`
	}

	UpgradePoolRequest struct {
		Address string `json:"address" validate:"required,eth_addr_checksum"`
	}

	TrackOTXRequest struct {
		TrackingID string `param:"trackingId" validate:"required,uuid"`
	}

	CursorPaginationRequest struct {
		PerPage uint64 `query:"perPage"`
		Next    bool   `query:"next"`
		Cursor  uint64 `query:"cursor"`
	}

	OTXByAccountRequest struct {
		Address string `param:"address" validate:"required,eth_addr_checksum"`
		PerPage uint64 `query:"perPage"`
		Next    bool   `query:"next"`
		Cursor  uint64 `query:"cursor"`
	}

	AccountAddressParam struct {
		Address string `param:"address" validate:"required,eth_addr_checksum"`
	}

	PretiumTriggerOnrampRequest struct {
		Address     string  `json:"address" validate:"required,eth_addr_checksum"`
		PhoneNumber string  `json:"phoneNumber,omitempty"`
		Asset       string  `json:"asset" validate:"required,oneof=USDT USDC cUSD"`
		Amount      float64 `json:"amount" validate:"required,gte=20,lte=250000"`
	}

	PretiumLinkRequest struct {
		PublicKey   string `json:"publicKey" validate:"required,eth_addr_checksum"`
		PhoneNumber string `json:"phoneNumber" validate:"required"`
	}

	PhoneNumberParam struct {
		PhoneNumber string `param:"phoneNumber" validate:"required"`
	}

	// Auth request/response types

	SignupRequest struct {
		Message   string `json:"message" validate:"required"`
		Signature string `json:"signature" validate:"required"`
		Name      string `json:"name" validate:"required"`
		Email     string `json:"email" validate:"omitempty,email"`
	}

	SigninRequest struct {
		Message   string `json:"message" validate:"required"`
		Signature string `json:"signature" validate:"required"`
	}

	// Admin request types

	UpdateUserStatusRequest struct {
		// Status is derived from the route; no request body is required.
	}

	UpdateUserRoleRequest struct {
		Role string `json:"role" validate:"required,oneof=ADMIN USER"`
	}

	UpdateUserLimitsRequest struct {
		MaxPools    *int `json:"maxPools" validate:"omitempty,gte=0,lte=2147483647"`
		MaxTokens   *int `json:"maxTokens" validate:"omitempty,gte=0,lte=2147483647"`
		MaxCatalogs *int `json:"maxCatalogs" validate:"omitempty,gte=0,lte=2147483647"`
		MaxOffers   *int `json:"maxOffers" validate:"omitempty,gte=0,lte=2147483647"`
		MaxWants    *int `json:"maxWants" validate:"omitempty,gte=0,lte=2147483647"`
	}

	// EthAddressParam is a path-parameter type for Ethereum addresses.
	// Address normalisation (lowercasing / checksum) is handled in the handler
	// layer, so checksum validation is intentionally omitted here.
	EthAddressParam struct {
		Address string `param:"address" validate:"required"`
	}

	TxHashParam struct {
		TxHash string `param:"txHash" validate:"required,len=66,startswith=0x,hexadecimal"`
	}

	// Relayer (EIP-7702 / Calibur) types.

	RelayerEOANonceParam struct {
		Address string `param:"address" validate:"required,eth_addr_checksum"`
	}

	CaliburNonceParam struct {
		Address string `param:"address" validate:"required,eth_addr_checksum"`
		KeyHash string `param:"keyHash" validate:"omitempty,len=66,startswith=0x,hexadecimal"`
	}

	EIP7702Authorization struct {
		ChainID         string `json:"chainId"         validate:"required,numeric"`
		ContractAddress string `json:"contractAddress" validate:"required,eth_addr_checksum"`
		Nonce           string `json:"nonce"           validate:"required,numeric"`
		YParity         uint8  `json:"yParity"         validate:"oneof=0 1"`
		R               string `json:"r"               validate:"required,len=66,startswith=0x"`
		S               string `json:"s"               validate:"required,len=66,startswith=0x"`
	}

	DelegateRequest struct {
		EphemeralAddress string               `json:"ephemeralAddress" validate:"required,eth_addr_checksum"`
		Authorization    EIP7702Authorization `json:"authorization"    validate:"required"`
	}

	CaliburCall struct {
		To    string `json:"to"    validate:"required,eth_addr_checksum"`
		Value string `json:"value" validate:"required,numeric"`
		Data  string `json:"data"  validate:"required,startswith=0x"`
	}

	CaliburBatchedCall struct {
		Calls           []CaliburCall `json:"calls"           validate:"required,min=1,max=16,dive"`
		RevertOnFailure bool          `json:"revertOnFailure"`
	}

	CaliburSignedBatch struct {
		BatchedCall CaliburBatchedCall `json:"batchedCall" validate:"required"`
		Nonce       string             `json:"nonce"       validate:"required,numeric"`
		KeyHash     string             `json:"keyHash"     validate:"required,len=66,startswith=0x,hexadecimal"`
		Executor    string             `json:"executor"    validate:"required,eth_addr_checksum"`
		Deadline    string             `json:"deadline"    validate:"required,numeric"`
	}

	CreateSendShareRequest struct {
		TxHash     string `param:"txHash" validate:"required,len=66,startswith=0x,hexadecimal"`
		Permission int    `json:"permission" validate:"gte=0,lte=7"`
		Note       string `json:"note,omitempty" validate:"omitempty,max=500"`
	}

	RelayRequest struct {
		// OperationID makes the submission idempotent: resending the identical
		// request under the same id returns the original tracking id instead of
		// queueing a second job, and reusing the id for any other request is a
		// 409. Optional; without it every submission queues a job.
		OperationID   string                `json:"operationId,omitempty" validate:"omitempty,uuid"`
		UserAddress   string                `json:"userAddress"   validate:"required,eth_addr_checksum"`
		SignedBatch   CaliburSignedBatch    `json:"signedBatch"   validate:"required"`
		Signature     string                `json:"signature"     validate:"required,startswith=0x"`
		SignatureType string                `json:"signatureType" validate:"required,oneof=secp256k1 webauthn"`
		Authorization *EIP7702Authorization `json:"authorization,omitempty" validate:"omitempty"`
		// Registration-time fields (passed alongside the first secp256k1-signed
		// relay so the backend can persist the WebAuthn credential mapping).
		CredentialID string `json:"credentialId,omitempty" validate:"omitempty"`
		PublicKeyX   string `json:"publicKeyX,omitempty"   validate:"omitempty,numeric"`
		PublicKeyY   string `json:"publicKeyY,omitempty"   validate:"omitempty,numeric"`
	}

	// RelayPreviewRequest asks the relayer to resolve the Calibur nonce and
	// compute the EIP-712 digest for a batch, so the dapp can sign exactly
	// what the relayer will submit. No signature is involved.
	RelayPreviewRequest struct {
		UserAddress string             `json:"userAddress" validate:"required,eth_addr_checksum"`
		BatchedCall CaliburBatchedCall `json:"batchedCall" validate:"required"`
		KeyHash     string             `json:"keyHash"     validate:"omitempty,len=66,startswith=0x,hexadecimal"`
		Executor    string             `json:"executor"    validate:"required,eth_addr_checksum"`
		Deadline    string             `json:"deadline"    validate:"required,numeric"`
	}

	// CreditQuoteHop names one hop of a route to quote.
	CreditQuoteHop struct {
		Pool     string `json:"pool"     validate:"required,eth_addr"`
		TokenIn  string `json:"tokenIn"  validate:"required,eth_addr"`
		TokenOut string `json:"tokenOut" validate:"required,eth_addr"`
	}

	// CreditQuoteRequest asks for an authoritative quote and the batch to sign.
	// keyHash empty or zero is the root (Sign-in Card) key.
	CreditQuoteRequest struct {
		Route     []CreditQuoteHop `json:"route"     validate:"required,min=1,max=5,dive"`
		Mode      string           `json:"mode"      validate:"required,oneof=exactInput exactOutput"`
		Amount    string           `json:"amount"    validate:"required,numeric,max=78"`
		Recipient *string          `json:"recipient" validate:"omitempty,eth_addr"`
		KeyHash   string           `json:"keyHash"   validate:"omitempty,len=66,startswith=0x,hexadecimal"`
	}

	WebAuthnRecoverRequest struct {
		CredentialID      string `json:"credentialId"      validate:"required"`
		AuthenticatorData string `json:"authenticatorData" validate:"required"`
		ClientDataJSON    string `json:"clientDataJSON"    validate:"required"`
		Signature         string `json:"signature"         validate:"required"`
	}

	// KeyRotationSIWEProof is a SIWE message whose statement names the
	// rotation ("Replace sign-in card <old> with <new>") and its signature.
	KeyRotationSIWEProof struct {
		Message   string `json:"message"   validate:"required"`
		Signature string `json:"signature" validate:"required"`
	}

	// KeyRotationOldProof proves control of the address being replaced: a
	// passkey assertion when the account has an active passkey, otherwise a
	// SIWE signature by the old card. Exactly one is set. A passkey signs
	// util.KeyRotationPasskeyChallenge(statement, Nonce), with Nonce from
	// POST /auth/nonce, never an issued sign-in challenge.
	KeyRotationOldProof struct {
		SIWE     *KeyRotationSIWEProof   `json:"siwe,omitempty"`
		WebAuthn *WebAuthnRecoverRequest `json:"webauthn,omitempty"`
		Nonce    string                  `json:"nonce,omitempty"`
	}

	// KeyRotationRequest moves the caller's account to the new card's address.
	KeyRotationRequest struct {
		Old KeyRotationOldProof  `json:"old"`
		New KeyRotationSIWEProof `json:"new"`
	}

	// AdminKeyRotationRequest moves another account to a new card without
	// proof from the old one. Only the new card signs.
	AdminKeyRotationRequest struct {
		New KeyRotationSIWEProof `json:"new"`
	}

	// SIWEVerifyRequest is the unified sign-in / sign-up request.
	// Both flows share the same endpoint; the server upserts the user.
	SIWEVerifyRequest struct {
		Message   string `json:"message"   validate:"required"`
		Signature string `json:"signature" validate:"required"`
	}

	// UpdatePoolProfileRequest carries a pool's editable off-chain record.
	//
	// Every ordinary metadata field is optional in the JSON but assigned
	// unconditionally by the handler, so a caller sends the whole record and
	// omitting one clears it. Contacts preserve on omission and require an entry
	// in ClearContactFields to clear. DisplayName and the images also preserve on
	// omission.
	// Nothing here mirrors SwapPool: name, symbol, decimals and the dependency
	// addresses all come from the chain and are not editable.
	UpdatePoolProfileRequest struct {
		ListingEditVersion   string `json:"listingEditVersion,omitempty" validate:"omitempty,numeric,max=19"`
		ListingPolicyVersion string `json:"listingPolicyVersion,omitempty" validate:"omitempty,len=64"`
		// DisplayName is an off-chain override for the deployed SwapPool name.
		// Omitted preserves the existing override; an empty string clears it and
		// makes catalog reads fall back to the immutable contract name.
		DisplayName   *string  `json:"displayName,omitempty"  validate:"omitempty,max=80"`
		Description   *string  `json:"description,omitempty"   validate:"omitempty,max=500"`
		UnitOfAccount *string  `json:"unitOfAccount,omitempty" validate:"omitempty,max=32"`
		Email         *string  `json:"email,omitempty"         validate:"omitempty,email|eq="`
		Website       *string  `json:"website,omitempty"       validate:"omitempty,url|eq="`
		Phone         *string  `json:"phone,omitempty"`
		Terms         *string  `json:"terms,omitempty"         validate:"omitempty,max=5000"`
		LocationName  *string  `json:"locationName,omitempty"  validate:"omitempty,max=200"`
		GeoLat        *float64 `json:"geoLat,omitempty"        validate:"omitempty,min=-90,max=90"`
		GeoLng        *float64 `json:"geoLng,omitempty"        validate:"omitempty,min=-180,max=180"`
		// Like DisplayName, these two preserve on omission rather than clearing:
		// update-pool-profile COALESCEs them so a client that does
		// not send images cannot blank a pool's images. Send "" to clear one.
		// `http_url|eq=`: an http(s) URL to set, "" to clear. The alternation is
		// required because omitempty does not skip a pointer to an empty string.
		ImageURL  *string  `json:"imageUrl,omitempty"  validate:"omitempty,http_url|eq="`
		BannerURL *string  `json:"bannerUrl,omitempty" validate:"omitempty,http_url|eq="`
		Tags      []string `json:"tags,omitempty"`
		// ClearContactFields explicitly authorizes clearing an existing contact.
		// Older assign-all clients omit contact fields, so their absence alone must
		// never erase a value that is already stored.
		ClearContactFields []string `json:"clearContactFields,omitempty" validate:"omitempty,dive,oneof=email phone website"`
	}

	// UpdateVoucherProfileRequest carries a voucher's editable off-chain record.
	//
	// Assign-all, exactly as UpdatePoolProfileRequest: every field is optional in
	// the JSON and written unconditionally by the handler, so a caller sends the
	// whole record and omitting a field clears it. Contacts preserve on omission
	// and require ClearContactFields to clear. Except for DisplayName,
	// nothing here mirrors the deployed ERC20 — contract name, symbol, decimals
	// and the owner all come from the chain and are not editable. Terms is a link
	// or the terms themselves as Markdown, as on DeployTokenRequest.
	UpdateVoucherProfileRequest struct {
		ListingEditVersion string  `json:"listingEditVersion,omitempty"`
		DisplaySymbol      *string `json:"displaySymbol,omitempty"`
		// DisplayName is an off-chain override for the deployed ERC20 name.
		// Omitted preserves the existing override; an empty string clears it and
		// makes catalog reads fall back to the immutable contract name.
		DisplayName  *string  `json:"displayName,omitempty"  validate:"omitempty,max=120"`
		Description  *string  `json:"description,omitempty"  validate:"omitempty,max=500"`
		VoucherUoa   *string  `json:"voucherUoa,omitempty"   validate:"omitempty,max=32"`
		VoucherValue *float64 `json:"voucherValue,omitempty" validate:"omitempty,gte=0"`
		Email        *string  `json:"email,omitempty"        validate:"omitempty,email|eq="`
		Website      *string  `json:"website,omitempty"      validate:"omitempty,url|eq="`
		Phone        *string  `json:"phone,omitempty"`
		Terms        *string  `json:"terms,omitempty"        validate:"omitempty,max=5000"`
		LocationName *string  `json:"locationName,omitempty" validate:"omitempty,max=200"`
		GeoLat       *float64 `json:"geoLat,omitempty"       validate:"omitempty,min=-90,max=90"`
		GeoLng       *float64 `json:"geoLng,omitempty"       validate:"omitempty,min=-180,max=180"`
		// These two preserve on omission rather than clearing, for the reason
		// UpdatePoolProfileRequest gives: update-voucher-profile COALESCEs them so
		// a client that sends no image fields cannot blank a voucher's images.
		// Send "" to clear one. `http_url|eq=` because omitempty does not skip a
		// pointer to an empty string, and vouchers_image_urls_http would reject
		// anything that is not http(s) at the database — after the request had
		// already been accepted.
		IconURL   *string  `json:"iconUrl,omitempty"   validate:"omitempty,http_url|eq="`
		BannerURL *string  `json:"bannerUrl,omitempty" validate:"omitempty,http_url|eq="`
		Tags      []string `json:"tags,omitempty"`
		// The map marker, preserved on omission like the images so an older
		// client cannot reset it. "" returns that half to automatic.
		MarkerIcon  *string `json:"markerIcon,omitempty"  validate:"omitempty,oneof=basket hand-coin coupon food farm tools health education|eq="`
		MarkerColor *string `json:"markerColor,omitempty" validate:"omitempty,oneof=blue purple orange pink cyan brown|eq="`
		// ClearContactFields explicitly authorizes clearing an existing contact.
		// Older assign-all clients omit contact fields, so their absence alone must
		// never erase a value that is already stored.
		ClearContactFields []string `json:"clearContactFields,omitempty" validate:"omitempty,dive,oneof=email phone website"`
	}

	// UpdateVoucherDisplayNameRequest is the narrow owner-facing mutation for a
	// voucher's public label. Contract name, symbol, decimals and ownership stay
	// outside it because they are chain facts.
	UpdateVoucherDisplayNameRequest struct {
		ListingEditVersion string `json:"listingEditVersion,omitempty"`
		DisplayName        string `json:"displayName" validate:"required,max=120"`
	}

	// ProfileVisibility is assign-all when present on a profile update. Personal
	// contact and precise location choices are served only to authenticated
	// readers; resource sections contain already-public catalog data.
	ProfileVisibility struct {
		Enabled           bool `json:"enabled"`
		Avatar            bool `json:"avatar"`
		Name              bool `json:"name"`
		Bio               bool `json:"bio"`
		Website           bool `json:"website"`
		Email             bool `json:"email"`
		Phone             bool `json:"phone"`
		Country           bool `json:"country"`
		LocationName      bool `json:"locationName"`
		PreciseLocation   bool `json:"preciseLocation"`
		PreferredCurrency bool `json:"preferredCurrency"`
		Vouchers          bool `json:"vouchers"`
		Offers            bool `json:"offers"`
		Wants             bool `json:"wants"`
		Pools             bool `json:"pools"`
		Posts             bool `json:"posts"`
		Catalogs          bool `json:"catalogs"`
		// Legacy compatibility field; accepted from older clients, ignored, and returned false.
		Activity bool `json:"activity"`
	}

	// UpdateProfileRequest carries optional profile fields. Omitted location
	// values preserve stored data; ClearLocation explicitly removes the pin, and
	// ClearAvatar does the same for the profile image.
	UpdateProfileRequest struct {
		Username *string `json:"username,omitempty"`
		Name     string  `json:"name"          validate:"omitempty,max=80"`
		Email    string  `json:"email"         validate:"omitempty,email"`
		Phone    string  `json:"phone"`
		Country  string  `json:"country"       validate:"omitempty,len=2"`
		// Profile preferences are pointers because clients predating them must be
		// able to update their contact details without clearing them. Website's
		// explicit empty-string alternative clears a saved value; `omitempty` does
		// not skip a pointer to an empty string.
		PreferredCurrency *string  `json:"preferredCurrency,omitempty" validate:"omitempty,max=32"`
		Bio               *string  `json:"bio,omitempty"               validate:"omitempty,max=500"`
		Website           *string  `json:"website,omitempty"           validate:"omitempty,http_url|eq="`
		LocationName      *string  `json:"locationName,omitempty" validate:"omitempty,max=200"`
		GeoLat            *float64 `json:"geoLat,omitempty"       validate:"omitempty,min=-90,max=90"`
		GeoLng            *float64 `json:"geoLng,omitempty"       validate:"omitempty,min=-180,max=180"`
		ClearLocation     bool     `json:"clearLocation,omitempty"`
		// http_url, never url: the latter accepts ftp:, data: and javascript:,
		// which users_avatar_url_http would then reject at the database — after
		// the request had already been accepted.
		AvatarURL      *string            `json:"avatarUrl,omitempty" validate:"omitempty,http_url"`
		ClearAvatar    bool               `json:"clearAvatar,omitempty"`
		VisibilityOnly bool               `json:"visibilityOnly,omitempty"`
		PublicProfile  *ProfileVisibility `json:"publicProfile,omitempty"`
	}

	// ReportVoucherRefRequest names a voucher by its stable public identity.
	// Database ids are intentionally absent: imports can remap them between
	// environments, while (chainId, address) survives a catalog transfer.
	ReportVoucherRefRequest struct {
		ChainID int64  `json:"chainId" validate:"required,gt=0"`
		Address string `json:"address" validate:"required"`
	}

	ReportPoolRefRequest struct {
		ChainID int64  `json:"chainId" validate:"required,gt=0"`
		Address string `json:"address" validate:"required"`
	}

	ReportImageRequest struct {
		URL       string  `json:"url"                 validate:"required"`
		Width     *int32  `json:"width,omitempty"     validate:"omitempty,gt=0"`
		Height    *int32  `json:"height,omitempty"    validate:"omitempty,gt=0"`
		MaxWidth  *int32  `json:"maxWidth,omitempty"  validate:"omitempty,gt=0"`
		MaxHeight *int32  `json:"maxHeight,omitempty" validate:"omitempty,gt=0"`
		ByteSize  *int64  `json:"byteSize,omitempty"  validate:"omitempty,gt=0"`
		Caption   *string `json:"caption,omitempty"   validate:"omitempty,max=500"`
	}

	ReportAttachmentRequest struct {
		Kind     string  `json:"kind"               validate:"required,oneof=FILE EMBED"`
		URL      string  `json:"url"                validate:"required"`
		Filename *string `json:"filename,omitempty" validate:"omitempty,max=255"`
		ByteSize *int64  `json:"byteSize,omitempty" validate:"omitempty,gt=0"`
	}

	// ReportWriteRequest is an assign-all post write. PUT replaces every
	// editable scalar and every relation, so an omitted optional field clears it
	// and an omitted collection becomes an empty set. Vouchers and pools are
	// independently optional, but at least one of those two collections must be
	// non-empty.
	ReportWriteRequest struct {
		ListingEditVersion string                    `json:"listingEditVersion,omitempty"`
		Title              string                    `json:"title"       validate:"required,max=200"`
		Body               string                    `json:"body"        validate:"max=500000"`
		Description        string                    `json:"description" validate:"max=10000"`
		ImageURL           *string                   `json:"imageUrl,omitempty"`
		GeoLat             *float64                  `json:"geoLat,omitempty"   validate:"omitempty,min=-90,max=90"`
		GeoLng             *float64                  `json:"geoLng,omitempty"   validate:"omitempty,min=-180,max=180"`
		PeriodFrom         *time.Time                `json:"periodFrom,omitempty"`
		PeriodTo           *time.Time                `json:"periodTo,omitempty"`
		HostName           *string                   `json:"hostName,omitempty"     validate:"omitempty,max=200"`
		Participants       *string                   `json:"participants,omitempty" validate:"omitempty,max=100"`
		TimeTaken          *string                   `json:"timeTaken,omitempty"    validate:"omitempty,max=100"`
		MarkerIcon         string                    `json:"markerIcon,omitempty"   validate:"omitempty,oneof=post event announcement"`
		MarkerColor        string                    `json:"markerColor,omitempty"  validate:"omitempty,oneof=blue purple orange pink cyan brown"`
		Tags               []string                  `json:"tags"        validate:"max=12,dive,required,max=100"`
		Vouchers           []ReportVoucherRefRequest `json:"vouchers"    validate:"max=12,dive"`
		Pools              []ReportPoolRefRequest    `json:"pools"       validate:"max=12,dive"`
		Images             []ReportImageRequest      `json:"images"      validate:"max=50,dive"`
		Attachments        []ReportAttachmentRequest `json:"attachments" validate:"max=20,dive"`
	}

	// OfferingWriteRequest is the body of POST and assign-all PUT on an
	// offering.
	//
	// The wire keeps the vocabulary the read path has always used --
	// commodityName, price -- so the item read, the mutation
	// read-back and the existing list projection are one representation. A
	// cleaner app-facing naming belongs to the shared TypeScript client, not to
	// a second server shape a previous PWA bundle would not recognise.
	//
	// Absent on purpose: voucherId and sellerAddress. The voucher comes from the
	// route and the seller is server-selected from the locked voucher owner, so
	// there is no field here for a caller to try.
	//
	// Use priceInUnitOfAccount with voucherUoa, or legacy price in vouchers.
	// Prices are strings because PostgreSQL NUMERIC holds decimals a float64
	// silently rounds. The regexp admits plain decimal text only -- no exponent,
	// no thousands separator, no sign -- and the handler rejects zero, which the
	// pattern cannot express.
	OfferingWriteRequest struct {
		CommodityName        string  `json:"commodityName" validate:"required,max=120"`
		Description          string  `json:"description"   validate:"required,max=2000"`
		Unit                 string  `json:"unit"          validate:"required,max=32"`
		Price                string  `json:"price,omitempty" validate:"omitempty,max=64"`
		PriceInUnitOfAccount string  `json:"priceInUnitOfAccount,omitempty" validate:"omitempty,max=64"`
		VoucherUOA           string  `json:"voucherUoa,omitempty" validate:"omitempty,max=32"`
		ImageURL             *string `json:"imageUrl,omitempty"`
		// nil preserves tags on update for older clients; a present empty array
		// explicitly clears them.
		Tags *[]string `json:"tags,omitempty" validate:"omitempty,max=12"`
	}
)

var (
	// BuiltInOfferingUnits is the initial set seeded by the database.
	//
	// Writes may also introduce a custom value. This slice stays exported for
	// callers that need to distinguish translated built-in labels from custom text.
	BuiltInOfferingUnits = []string{
		"kg",
		"g",
		"litre",
		"item",
		"hour",
		"day",
		"bag",
		"unit",
		"bundle",
		"piece",
		"dozen",
		"serving",
		"trip",
		"session",
		"metre",
	}

	// OfferingUnits remains as a compatibility alias for clients that only need
	// the seeded values. It is not the validation boundary for offering writes.
	OfferingUnits = BuiltInOfferingUnits

	// MarkerIcons and MarkerColors are the map marker glyphs and colours a voucher
	// may carry, seeded by migrations 043 and 045. Clients draw each one, so the
	// set is closed: the request validators list the same values.
	MarkerIcons  = []string{"basket", "hand-coin", "coupon", "food", "farm", "tools", "health", "education"}
	MarkerColors = []string{"blue", "purple", "orange", "pink", "cyan", "brown"}
)

const (
	ErrCodeInternalServerError = "E01"
	ErrCodeInvalidJSON         = "E02"
	ErrCodeNotFound            = "E03"
	ErrCodeValidationFailed    = "E04"
	ErrCodeMethodNotAllowed    = "E05"
	ErrJWTAuth                 = "E06"
	ErrNoRecordFound           = "E07"
	ErrCodePayloadTooLarge     = "E08"
	ErrCodeRequestTimeout      = "E09"
	ErrCodeForbidden           = "E10"
	ErrCodeLimitExceeded       = "E11"

	ErrCodeRelayerDisabled            = "E12"
	ErrCodeAuthorizationRequired      = "E13"
	ErrCodeRelayerExecutorMismatch    = "E14"
	ErrCodeWebAuthnVerificationFailed = "E15"
	ErrCodeConflict                   = "E16"
	ErrCodeEmailConflict              = "E17"
	ErrCodePhoneConflict              = "E18"
	ErrCodeShareUnavailable           = "E19"
	// ErrCodeAddressRetired: the sign-in card's address was replaced by a key
	// rotation and can never sign in or register again (HTTP 410).
	ErrCodeAddressRetired = "E20"
	// ErrCodePasskeyMoved: the passkey belongs to a rotated account and waits
	// for the new card to re-register it on the new wallet (HTTP 409).
	ErrCodePasskeyMoved = "E21"
	// ErrCodeTrackingFailed: the job behind this tracking ID was discarded or
	// cancelled, so no OTX will ever be written for it and polling cannot
	// succeed (HTTP 410). The description carries the job's own error.
	ErrCodeTrackingFailed = "E22"
	// ErrCodeAccountRetired: the account is retired and its session is limited
	// to recovery actions (HTTP 403).
	ErrCodeAccountRetired = "E23"
	// ErrCodeRouteUnavailable: the route cannot carry the request; result.reason
	// names the constraint and result.hop the hop (HTTP 409).
	ErrCodeRouteUnavailable = "E24"
	// ErrCodeQuoteMismatch: the chain disagreed with the local quote arithmetic
	// at the pinned block; the pool drops out of discovery (HTTP 409).
	ErrCodeQuoteMismatch = "E25"
	// ErrCodeSimulationFailed: the batch reverts in simulation; result carries
	// the decoded revert (HTTP 409).
	ErrCodeSimulationFailed = "E26"
	// ErrCodeRouterUnavailable: the graph or the RPC cannot be used right now;
	// retry. Never an empty result (HTTP 503).
	ErrCodeRouterUnavailable = "E27"
	// ErrCodeCursorStale: the route listing changed between pages; restart from
	// the first page (HTTP 409).
	ErrCodeCursorStale = "E28"
	// ErrCodeSafeQuotaExhausted: the upstream Safe account's monthly request
	// quota is exhausted (HTTP 429).
	ErrCodeSafeQuotaExhausted = "E29"
)
