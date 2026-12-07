package store

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/tern/v2/migrate"
	"github.com/knadh/goyesql/v2"
)

type (
	Queries struct {
		ListRegionalRetired               string `query:"list-regional-retired"`
		VoucherListingOwner               string `query:"voucher-listing-owner"`
		SupersedeRegionalListing          string `query:"supersede-regional-listing"`
		RegionalPolicyShareLock           string `query:"regional-policy-share-lock"`
		RegionalMapOverlays               string `query:"regional-map-overlays"`
		GetRegionalResource               string `query:"get-regional-resource"`
		LockRegionalPool                  string `query:"lock-regional-pool"`
		LockRegionalVoucher               string `query:"lock-regional-voucher"`
		LockRegionalWant                  string `query:"lock-regional-want"`
		LockRegionalCatalog               string `query:"lock-regional-catalog"`
		LockRegionalPost                  string `query:"lock-regional-post"`
		RegionalListingCurrent            string `query:"regional-listing-current"`
		RegionalListingFeed               string `query:"regional-listing-feed"`
		RegionalListingPendingCount       string `query:"regional-listing-pending-count"`
		InsertRegionalListing             string `query:"insert-regional-listing"`
		AttachDeployedVoucherListing      string `query:"attach-deployed-voucher-listing"`
		SetVoucherListingStatus           string `query:"set-voucher-listing-status"`
		SetWantListingStatus              string `query:"set-want-listing-status"`
		SetCatalogListingStatus           string `query:"set-catalog-listing-status"`
		SetPostListingStatus              string `query:"set-post-listing-status"`
		CurrentRegionalEdit               string `query:"current-regional-edit"`
		CloseRegionalEdit                 string `query:"close-regional-edit"`
		InsertRegionalEdit                string `query:"insert-regional-edit"`
		DecideRegionalListing             string `query:"decide-regional-listing"`
		SetWantRegionalRetired            string `query:"set-want-regional-retired"`
		SetCatalogRegionalRetired         string `query:"set-catalog-regional-retired"`
		SetPostRegionalRetired            string `query:"set-post-regional-retired"`
		RecordRegionalRetirement          string `query:"record-regional-retirement"`
		RegionalCatalogMembers            string `query:"regional-catalog-members"`
		SetRegionTrustedAccount           string `query:"set-region-trusted-account"`
		SetRegionTrustedSafe              string `query:"set-region-trusted-safe"`
		RemoveRegionTrust                 string `query:"remove-region-trust"`
		BumpRegionRevision                string `query:"bump-region-revision"`
		RecordRegionTrustEvent            string `query:"record-region-trust-event"`
		PoolListingOwner                  string `query:"pool-listing-owner"`
		CurrentPoolEditVersion            string `query:"current-pool-edit-version"`
		CurrentPoolEditProposal           string `query:"current-pool-edit-proposal"`
		ClosePoolEdit                     string `query:"close-pool-edit"`
		InsertPoolEditReview              string `query:"insert-pool-edit-review"`
		DecidePoolEdit                    string `query:"decide-pool-edit"`
		UpdatePoolListingContacts         string `query:"update-pool-listing-contacts"`
		BumpPoolListingVisibility         string `query:"bump-pool-listing-visibility"`
		ListingPolicyRegions              string `query:"listing-policy-regions"`
		InsertListingReview               string `query:"insert-listing-review"`
		AttachDeployedPoolListing         string `query:"attach-deployed-pool-listing"`
		PoolListingCurrentReview          string `query:"pool-listing-current-review"`
		SupersedeListingReview            string `query:"supersede-listing-review"`
		AttachPoolListingReview           string `query:"attach-pool-listing-review"`
		PoolListingVisibilityRevision     string `query:"pool-listing-visibility-revision"`
		ListingActorRole                  string `query:"listing-actor-role"`
		PoolListingReviewCurrent          string `query:"pool-listing-review-current"`
		PoolListingReviewerAssigned       string `query:"pool-listing-reviewer-assigned"`
		PoolListingQueue                  string `query:"pool-listing-queue"`
		PoolListingOutcomes               string `query:"pool-listing-outcomes"`
		DecidePoolListing                 string `query:"decide-pool-listing"`
		ListUnavailablePoolOperations     string `query:"list-unavailable-pool-operations"`
		RegionalAuthorityLock             string `query:"regional-authority-lock"`
		RegionalAuthorityLockActor        string `query:"regional-authority-lock-actor"`
		RegionalAuthorityLockAssignee     string `query:"regional-authority-lock-assignee"`
		RegionalListRegions               string `query:"regional-list-regions"`
		RegionalCheckBoundary             string `query:"regional-check-boundary"`
		RegionalFindOverlap               string `query:"regional-find-overlap"`
		RegionalCoveringRegions           string `query:"regional-covering-regions"`
		RegionalLockRegion                string `query:"regional-lock-region"`
		RegionalInsertRegion              string `query:"regional-insert-region"`
		RegionalUpdateRegion              string `query:"regional-update-region"`
		RegionalClearAssignments          string `query:"regional-clear-assignments"`
		RegionalSetAssignments            string `query:"regional-set-assignments"`
		RegionalRemoveAssignment          string `query:"regional-remove-assignment"`
		RegionalSetRole                   string `query:"regional-set-role"`
		RegionalReturnUnassignedToUser    string `query:"regional-return-unassigned-to-user"`
		RegionalInsertEvent               string `query:"regional-insert-event"`
		CreateCuratedCatalog              string `query:"create-curated-catalog"`
		UpdateCuratedCatalog              string `query:"update-curated-catalog"`
		DeleteCuratedCatalog              string `query:"delete-curated-catalog"`
		LockCuratedCatalog                string `query:"lock-curated-catalog"`
		AddCuratedPool                    string `query:"add-curated-pool"`
		AddCuratedVoucher                 string `query:"add-curated-voucher"`
		RemoveCuratedPool                 string `query:"remove-curated-pool"`
		RemoveCuratedVoucher              string `query:"remove-curated-voucher"`
		CuratedPoolMembership             string `query:"curated-pool-membership"`
		CuratedVoucherMembership          string `query:"curated-voucher-membership"`
		VisibleCuratedPool                string `query:"visible-curated-pool"`
		VisibleCuratedVoucher             string `query:"visible-curated-voucher"`
		ListCuratedPools                  string `query:"list-curated-pools"`
		ListCuratedVouchers               string `query:"list-curated-vouchers"`
		GetCuratedCatalog                 string `query:"get-curated-catalog"`
		ListCuratedCatalogsGlobal         string `query:"list-curated-catalogs-global"`
		ListCuratedCatalogsNearby         string `query:"list-curated-catalogs-nearby"`
		ListCuratedCatalogTagFacetsGlobal string `query:"list-curated-catalog-tag-facets-global"`
		ListCuratedCatalogTagFacetsNearby string `query:"list-curated-catalog-tag-facets-nearby"`
		DeleteCuratedCatalogTags          string `query:"delete-curated-catalog-tags"`
		InsertCuratedCatalogTag           string `query:"insert-curated-catalog-tag"`

		InsertKeyPair                      string `query:"insert-keypair"`
		ActivateKeyPair                    string `query:"activate-keypair"`
		LoadMasterKey                      string `query:"load-master-key"`
		BootstrapMasterKey                 string `query:"bootstrap-master-key"`
		AcquireNonce                       string `query:"acquire-nonce"`
		InsertOTX                          string `query:"insert-otx"`
		GetOTXByTxHash                     string `query:"get-otx-by-tx-hash"`
		InsertDispatchTx                   string `query:"insert-dispatch-tx"`
		UpdateDispatchTxStatus             string `query:"update-dispatch-tx-status"`
		GetUnsettledOTXBySigner            string `query:"get-unsettled-otx-by-signer"`
		SetOTXReplaced                     string `query:"set-otx-replaced"`
		LockSigner                         string `query:"lock-signer"`
		CountUndispatchedBelowNonce        string `query:"count-undispatched-below-nonce"`
		GetPlatformContracts               string `query:"get-platform-contracts"`
		InsertDeployedToken                string `query:"insert-deployed-token"`
		ConfirmDeployedToken               string `query:"confirm-deployed-token"`
		FailDeployedToken                  string `query:"fail-deployed-token"`
		UpsertVoucherFromDeploy            string `query:"upsert-voucher-from-deploy"`
		ReleasePromotedVoucherDisplayClaim string `query:"release-promoted-voucher-display-claim"`
		InsertDeployedTokenTag             string `query:"insert-deployed-token-tag"`
		GetDeployedTokenByAddress          string `query:"get-deployed-token-by-address"`
		GetDeployedTokenByTrackingID       string `query:"get-deployed-token-by-tracking-id"`
		ListTakenVoucherSymbols            string `query:"list-taken-voucher-symbols"`
		ListTakenDisplaySymbols            string `query:"list-taken-display-symbols"`
		TryReserveNativeSymbol             string `query:"try-reserve-native-symbol"`
		ReserveDisplaySymbol               string `query:"reserve-display-symbol"`
		VoucherDisplayNameTaken            string `query:"voucher-display-name-taken"`
		ListTokenTags                      string `query:"list-token-tags"`
		FindTokenTag                       string `query:"find-token-tag"`
		InsertCustomTokenTag               string `query:"insert-custom-token-tag"`
		ListOfferingUnits                  string `query:"list-offering-units"`
		FindOfferingUnit                   string `query:"find-offering-unit"`
		InsertCustomOfferingUnit           string `query:"insert-custom-offering-unit"`
		ListUnitsOfAccount                 string `query:"list-units-of-account"`
		FindUnitOfAccount                  string `query:"find-unit-of-account"`
		InsertCustomUnitOfAccount          string `query:"insert-custom-unit-of-account"`
		ListTokenTagVocabulary             string `query:"list-token-tag-vocabulary"`
		ListOfferingUnitVocabulary         string `query:"list-offering-unit-vocabulary"`
		ListUnitOfAccountVocabulary        string `query:"list-unit-of-account-vocabulary"`
		LockTokenTag                       string `query:"lock-token-tag"`
		LockOfferingUnit                   string `query:"lock-offering-unit"`
		LockUnitOfAccount                  string `query:"lock-unit-of-account"`
		RenameTokenTag                     string `query:"rename-token-tag"`
		RenameCustomOfferingUnit           string `query:"rename-custom-offering-unit"`
		RenameCustomUnitOfAccount          string `query:"rename-custom-unit-of-account"`
		HasUnfinishedTagDeployment         string `query:"has-unfinished-tag-deployment"`
		HasUnfinishedUOADeployment         string `query:"has-unfinished-unit-of-account-deployment"`
		DeleteCustomTokenTag               string `query:"delete-custom-token-tag"`
		DeleteCustomOfferingUnit           string `query:"delete-custom-offering-unit"`
		DeleteUnusedCustomUOA              string `query:"delete-unused-custom-unit-of-account"`
		GetProtocolAddress                 string `query:"get-protocol-address"`
		SetProtocolAddress                 string `query:"set-protocol-address"`
		InsertDeployedPool                 string `query:"insert-deployed-pool"`
		ConfirmDeployedPool                string `query:"confirm-deployed-pool"`
		FailDeployedPool                   string `query:"fail-deployed-pool"`
		UpsertPoolFromDeploy               string `query:"upsert-pool-from-deploy"`
		GetDeployedPoolByAddress           string `query:"get-deployed-pool-by-address"`
		GetDeployedPoolByTrackingID        string `query:"get-deployed-pool-by-tracking-id"`
		ListTakenPoolSymbols               string `query:"list-taken-pool-symbols"`
		PoolDisplayNameTaken               string `query:"pool-display-name-taken"`
		InsertDeployedPoolTag              string `query:"insert-deployed-pool-tag"`
		LockPoolForProfileUpdate           string `query:"lock-pool-for-profile-update"`
		UpdatePoolProfile                  string `query:"update-pool-profile"`
		DeletePoolTags                     string `query:"delete-pool-tags"`
		InsertPoolTag                      string `query:"insert-pool-tag"`
		UpdateVoucherProfile               string `query:"update-voucher-profile"`
		UpdateVoucherDisplayName           string `query:"update-voucher-display-name"`
		SetVoucherActive                   string `query:"set-voucher-active"`
		RestoreVoucherActive               string `query:"restore-voucher-active"`
		DeleteVoucherTags                  string `query:"delete-voucher-tags"`
		InsertVoucherTag                   string `query:"insert-voucher-tag"`
		SetPoolTokenMembership             string `query:"set-pool-token-membership"`
		PoolTokenMembershipStates          string `query:"pool-token-membership-states"`
		PoolVoucherAdmission               string `query:"pool-voucher-admission"`
		SetPoolTokenLimit                  string `query:"set-pool-token-limit"`
		SetPoolTokenOracle                 string `query:"set-pool-token-oracle"`
		ClearPoolTokenOracle               string `query:"clear-pool-token-oracle"`
		SetPoolTokenPriceIndex             string `query:"set-pool-token-price-index"`
		LoadRouterPools                    string `query:"load-router-pools"`
		LoadRouterVouchers                 string `query:"load-router-vouchers"`
		LoadRouterEdges                    string `query:"load-router-edges"`
		UpsertPoolTokenLiquidity           string `query:"upsert-pool-token-liquidity"`
		UpsertPoolChainState               string `query:"upsert-pool-chain-state"`
		CorrectPoolPointers                string `query:"correct-pool-pointers"`
		SetPoolQuoterVerified              string `query:"set-pool-quoter-verified"`
		InsertRoutedSwap                   string `query:"insert-routed-swap"`
		InsertRoutedSwapHop                string `query:"insert-routed-swap-hop"`
		SettleRoutedSwapHop                string `query:"settle-routed-swap-hop"`
		GetRoutedSwap                      string `query:"get-routed-swap"`
		ListRoutedSwaps                    string `query:"list-routed-swaps"`
		ListRoutedSwapHops                 string `query:"list-routed-swap-hops"`
		GetOracleFeedByName                string `query:"get-oracle-feed-by-name"`
		ListOracleFeeds                    string `query:"list-oracle-feeds"`
		GetOTXByTrackingID                 string `query:"get-otx-by-tracking-id"`
		GetOTXByAccount                    string `query:"get-otx-by-account"`
		GetOTXByAccountNext                string `query:"get-otx-by-account-next"`
		GetOTXByAccountPrev                string `query:"get-otx-by-account-prev"`
		ListOTX                            string `query:"list-otx"`
		ListOTXNext                        string `query:"list-otx-next"`
		ListOTXPrev                        string `query:"list-otx-prev"`
		PeekNonce                          string `query:"peek-nonce"`
		CheckKeypair                       string `query:"check-keypair"`

		LockQuotaUser                  string `query:"lock-quota-user"`
		LockVoucherRestoreUsers        string `query:"lock-voucher-restore-users"`
		GetUserResourceUsage           string `query:"get-user-resource-usage"`
		GetVoucherOfferingQuota        string `query:"get-voucher-offering-quota"`
		GetVoucherOfferingQuotaByID    string `query:"get-voucher-offering-quota-by-id"`
		InsertUser                     string `query:"insert-user"`
		GetUserByAddress               string `query:"get-user-by-address"`
		GetUserByEmail                 string `query:"get-user-by-email"`
		IdentityAvailability           string `query:"identity-availability"`
		GetUserByID                    string `query:"get-user-by-id"`
		GetUserAccessByID              string `query:"get-user-access-by-id"`
		LockUserAddressRotation        string `query:"lock-user-address-rotation"`
		GetAddressRotationByOld        string `query:"get-address-rotation-by-old-address"`
		ListAddressRotationsByUser     string `query:"list-address-rotations-by-user"`
		LockUserForRotation            string `query:"lock-user-for-rotation"`
		CountInFlightUserDeployments   string `query:"count-in-flight-user-deployments"`
		RotateUserAddress              string `query:"rotate-user-address"`
		RewriteRotatedAddressRefs      string `query:"rewrite-rotated-address-references"`
		MoveRotatedWebAuthn            string `query:"move-rotated-webauthn-credentials"`
		ListMovedWebAuthn              string `query:"list-moved-webauthn-credentials"`
		InsertAddressRotation          string `query:"insert-address-rotation"`
		AddressIsRetired               string `query:"address-is-retired"`
		UpdateUserStatus               string `query:"update-user-status"`
		UpdateUserRole                 string `query:"update-user-role"`
		ApprovePendingUserByAddress    string `query:"approve-pending-user-by-address"`
		UpdateUserLimits               string `query:"update-user-limits"`
		UpdateUserProfile              string `query:"update-user-profile"`
		GetProfileVisibility           string `query:"get-profile-visibility"`
		UpdateProfileVisibility        string `query:"update-profile-visibility"`
		GetPublicProfile               string `query:"get-public-profile"`
		ListPublicProfileVouchers      string `query:"list-public-profile-vouchers"`
		ListPublicProfileOffers        string `query:"list-public-profile-offers"`
		ListPublicProfileWants         string `query:"list-public-profile-wants"`
		ListPublicProfilePools         string `query:"list-public-profile-pools"`
		ListPublicProfilePosts         string `query:"list-public-profile-posts"`
		ListPublicProfileCatalogs      string `query:"list-public-profile-catalogs"`
		ResolvePublicResourceProfiles  string `query:"resolve-public-resource-profiles"`
		GetWantForEdit                 string `query:"get-want-for-edit"`
		InsertUserShare                string `query:"insert-user-share"`
		GetUserShareByTxHash           string `query:"get-user-share-by-tx-hash"`
		ListUserShareTxHashes          string `query:"list-user-share-tx-hashes"`
		InsertTransferValuations       string `query:"insert-transfer-valuation-snapshots"`
		ListTransferValuations         string `query:"list-transfer-valuation-snapshots-by-tx-hashes"`
		AccountRelationshipCounts      string `query:"account-relationship-counts"`
		CountUserTokens                string `query:"count-user-tokens"`
		CountUserPools                 string `query:"count-user-pools"`
		InsertUserDeployment           string `query:"insert-user-deployment"`
		ListUserDeployments            string `query:"list-user-deployments"`
		GetUserDeploymentByTrackingID  string `query:"get-user-deployment-by-tracking-id"`
		ListAllDeployments             string `query:"list-all-deployments"`
		ListTokensByUser               string `query:"list-tokens-by-user"`
		ListTokensByUserNext           string `query:"list-tokens-by-user-next"`
		ListTokensByUserPrev           string `query:"list-tokens-by-user-prev"`
		ListOwnedVouchers              string `query:"list-owned-vouchers"`
		ListOwnedVouchersNext          string `query:"list-owned-vouchers-next"`
		ListOwnedVouchersPrev          string `query:"list-owned-vouchers-prev"`
		ListVouchersOwnedByAddress     string `query:"list-vouchers-owned-by-address"`
		ListVouchersOwnedByAddressNext string `query:"list-vouchers-owned-by-address-next"`
		ListVouchersOwnedByAddressPrev string `query:"list-vouchers-owned-by-address-prev"`
		ListPoolsByUser                string `query:"list-pools-by-user"`
		ListPoolsByUserNext            string `query:"list-pools-by-user-next"`
		ListPoolsByUserPrev            string `query:"list-pools-by-user-prev"`
		ListConfirmedPools             string `query:"list-confirmed-pools"`
		ListConfirmedPoolsNext         string `query:"list-confirmed-pools-next"`
		ListConfirmedPoolsPrev         string `query:"list-confirmed-pools-prev"`
		ListAllTokens                  string `query:"list-all-tokens"`
		ListAllPools                   string `query:"list-all-pools"`

		SetPlatformContracts  string `query:"set-platform-contracts"`
		ListPlatformContracts string `query:"list-platform-contracts"`
		InsertUpgradeMeta     string `query:"insert-upgrade-meta"`
		GetUpgradeMetaByOTXID string `query:"get-upgrade-meta-by-otx-id"`

		InsertRelayOperation string `query:"insert-relay-operation"`
		GetRelayOperation    string `query:"get-relay-operation"`

		InsertWebAuthnCredential         string `query:"insert-webauthn-credential"`
		RearmWebAuthnCredential          string `query:"rearm-webauthn-credential"`
		GetWebAuthnCredentialForUpdate   string `query:"get-webauthn-credential-for-update"`
		GetWebAuthnCredential            string `query:"get-webauthn-credential"`
		GetActiveWebAuthnCredential      string `query:"get-active-webauthn-credential"`
		ListWebAuthnCredentialsByAddress string `query:"list-webauthn-credentials-by-address"`
		SettleWebAuthnRegistration       string `query:"settle-webauthn-registration"`
		ListLegacyWebAuthnCredentials    string `query:"list-legacy-webauthn-credentials"`
		ResolveLegacyWebAuthnCredential  string `query:"resolve-legacy-webauthn-credential"`
		SetNonceIfHigher                 string `query:"set-nonce-if-higher"`

		VoucherHolderSubject           string `query:"voucher-holder-subject"`
		RegionalVoucherHolderAccess    string `query:"regional-voucher-holder-access"`
		ListVoucherHolderIdentities    string `query:"list-voucher-holder-identities"`
		VoucherHolderSignerProfiles    string `query:"voucher-holder-signer-profiles"`
		ListVoucherMetadataByAddresses string `query:"list-voucher-metadata-by-addresses"`

		ListPools                    string `query:"list-pools"`
		ListPoolsNext                string `query:"list-pools-next"`
		ListPoolsPrev                string `query:"list-pools-prev"`
		GetPoolByAddress             string `query:"get-pool-by-address"`
		CountAdminPoolVouchers       string `query:"count-admin-pool-vouchers"`
		ListPoolVouchers             string `query:"list-pool-vouchers"`
		ListPoolVouchersNext         string `query:"list-pool-vouchers-next"`
		ListPoolVouchersPrev         string `query:"list-pool-vouchers-prev"`
		ListOfferings                string `query:"list-offerings"`
		ListOfferingsNext            string `query:"list-offerings-next"`
		ListOfferingsPrev            string `query:"list-offerings-prev"`
		ListVoucherOfferings         string `query:"list-voucher-offerings"`
		ListVoucherOfferingsNext     string `query:"list-voucher-offerings-next"`
		ListVoucherOfferingsPrev     string `query:"list-voucher-offerings-prev"`
		ListPoolOfferings            string `query:"list-pool-offerings"`
		ListPoolOfferingsNext        string `query:"list-pool-offerings-next"`
		ListPoolOfferingsPrev        string `query:"list-pool-offerings-prev"`
		GetVoucherOffering           string `query:"get-voucher-offering"`
		GetOfferingForMutation       string `query:"get-offering-for-mutation"`
		LockVoucherForOfferingCreate string `query:"lock-voucher-for-offering-create"`
		LockOfferingVoucherOwner     string `query:"lock-offering-voucher-owner"`
		CreateOffering               string `query:"create-offering"`
		UpdateOffering               string `query:"update-offering"`
		DeleteOffering               string `query:"delete-offering"`
		DeleteOfferingTags           string `query:"delete-offering-tags"`
		InsertOfferingTag            string `query:"insert-offering-tag"`
		ListReports                  string `query:"list-reports"`
		ListReportsNext              string `query:"list-reports-next"`
		GetReport                    string `query:"get-report"`
		GetManagedReport             string `query:"get-managed-report"`
		CreateReport                 string `query:"create-report"`
		LockReportAuthor             string `query:"lock-report-author"`
		UpdateReport                 string `query:"update-report"`
		ApproveReport                string `query:"approve-report"`
		DeleteReport                 string `query:"delete-report"`
		DeleteReportTags             string `query:"delete-report-tags"`
		InsertReportTag              string `query:"insert-report-tag"`
		DeleteReportVouchers         string `query:"delete-report-vouchers"`
		InsertReportVoucher          string `query:"insert-report-voucher"`
		DeleteReportPools            string `query:"delete-report-pools"`
		InsertReportPool             string `query:"insert-report-pool"`
		DeleteReportImages           string `query:"delete-report-images"`
		InsertReportImage            string `query:"insert-report-image"`
		DeleteReportAttachments      string `query:"delete-report-attachments"`
		InsertReportAttachment       string `query:"insert-report-attachment"`

		// Bounded and unbounded market pages are separate statements so the
		// bbox predicate never hides behind a nullable OR, which would stop
		// Postgres from reliably choosing the GiST point index.
		ListMarketVouchers            string `query:"list-market-vouchers"`
		ListMarketVouchersNext        string `query:"list-market-vouchers-next"`
		ListMarketVouchersPrev        string `query:"list-market-vouchers-prev"`
		ListMarketVouchersBounded     string `query:"list-market-vouchers-bounded"`
		ListMarketVouchersNextBounded string `query:"list-market-vouchers-next-bounded"`
		ListMarketVouchersPrevBounded string `query:"list-market-vouchers-prev-bounded"`

		GetMarketVoucherByAddress string `query:"get-market-voucher-by-address"`
		AdminGetVoucherByAddress  string `query:"admin-get-voucher-by-address"`

		// Catalog search support. The filtered voucher and pool statements are
		// composed in Go from constant fragments (internal/store/catalog_search.go)
		// rather than enumerated here: one statement per combination of entity,
		// page direction, viewport, search, and tag mode would be an
		// unmaintainable set of near-identical queries.
		UnknownTokenTags           string `query:"unknown-token-tags"`
		SetCatalogStatementTimeout string `query:"set-catalog-statement-timeout"`
		ResolveVoucherRefs         string `query:"resolve-voucher-refs"`
		ResolvePoolRefs            string `query:"resolve-pool-refs"`
		CountVouchersOwnedBy       string `query:"count-vouchers-owned-by"`
		CountPoolsOwnedBy          string `query:"count-pools-owned-by"`

		// Facet vocabularies are parameterless and request-independent; the
		// named count statements vary with discovery scope and search filters.
		ListVoucherTagVocabulary    string `query:"list-voucher-tag-vocabulary"`
		ListPoolTagVocabulary       string `query:"list-pool-tag-vocabulary"`
		ListReportTagVocabulary     string `query:"list-report-tag-vocabulary"`
		ListOfferingTagVocabulary   string `query:"list-offering-tag-vocabulary"`
		ListOfferingsFilteredGlobal string `query:"list-offerings-filtered-global"`
		ListOfferingsFilteredSorted string `query:"list-offerings-filtered-sorted"`
		ListOfferingsFilteredNearby string `query:"list-offerings-filtered-nearby"`
		ListOfferingTagCountsGlobal string `query:"list-offering-tag-counts-global"`
		ListOfferingTagCountsNearby string `query:"list-offering-tag-counts-nearby"`
		ListMarketplace             string `query:"list-marketplace"`
		ListMarketMap               string `query:"list-market-map"`
		ListMarketMapDiscovery      string `query:"list-market-map-discovery"`
		ListWants                   string `query:"list-wants"`
		ListWantsNext               string `query:"list-wants-next"`
		ListWantsPrev               string `query:"list-wants-prev"`
		ListWantTagFacets           string `query:"list-want-tag-facets"`
		ListPoolWants               string `query:"list-pool-wants"`
		ListPoolWantsNext           string `query:"list-pool-wants-next"`
		ListPoolWantsPrev           string `query:"list-pool-wants-prev"`
		ListVoucherWants            string `query:"list-voucher-wants"`
		ListVoucherWantsNext        string `query:"list-voucher-wants-next"`
		ListVoucherWantsPrev        string `query:"list-voucher-wants-prev"`
		ListWantCreatorVouchers     string `query:"list-want-creator-vouchers"`
		ListWantCreatorVouchersNext string `query:"list-want-creator-vouchers-next"`
		ListWantCreatorVouchersPrev string `query:"list-want-creator-vouchers-prev"`
		ListWantCreatorPools        string `query:"list-want-creator-pools"`
		ListWantCreatorPoolsNext    string `query:"list-want-creator-pools-next"`
		ListWantCreatorPoolsPrev    string `query:"list-want-creator-pools-prev"`
		ListOwnedWants              string `query:"list-owned-wants"`
		GetWant                     string `query:"get-want"`
		LockWantOwner               string `query:"lock-want-owner"`
		CreateWant                  string `query:"create-want"`
		UpdateWant                  string `query:"update-want"`
		SetWantStatus               string `query:"set-want-status"`
		DeleteWant                  string `query:"delete-want"`
		DeleteWantTags              string `query:"delete-want-tags"`
		InsertWantTag               string `query:"insert-want-tag"`

		DashboardCatalogSnapshot string `query:"dashboard-catalog-snapshot"`
		DashboardCatalogSeries   string `query:"dashboard-catalog-series"`

		// Messaging (migration 074).
		MessagingApprovedUserByAddress         string `query:"messaging-approved-user-by-address"`
		MessagingUserByAddress                 string `query:"messaging-user-by-address"`
		MessagingResourceByID                  string `query:"messaging-resource-by-id"`
		MessagingVoucherByAddress              string `query:"messaging-voucher-by-address"`
		MessagingDeleteConversation            string `query:"messaging-delete-conversation"`
		MessagingClearedThrough                string `query:"messaging-cleared-through"`
		MessagingGetConversation               string `query:"messaging-get-conversation"`
		MessagingDirectConversationIDByPeer    string `query:"messaging-direct-conversation-id-by-peer"`
		MessagingListConversations             string `query:"messaging-list-conversations"`
		MessagingUnreadCounts                  string `query:"messaging-unread-counts"`
		MessagingMemberConversation            string `query:"messaging-member-conversation"`
		MessagingLockMemberConversation        string `query:"messaging-lock-member-conversation"`
		MessagingLockPair                      string `query:"messaging-lock-pair"`
		MessagingLockDirectPair                string `query:"messaging-lock-direct-pair"`
		MessagingAdminHelpdeskConversation     string `query:"messaging-admin-helpdesk-conversation"`
		MessagingAdminLockHelpdeskConversation string `query:"messaging-admin-lock-helpdesk-conversation"`
		MessagingInsertDirectConversation      string `query:"messaging-insert-direct-conversation"`
		MessagingRerequestDirectConversation   string `query:"messaging-rerequest-direct-conversation"`
		MessagingRespondDirectRequest          string `query:"messaging-respond-direct-request"`
		MessagingRevokeDirectConversation      string `query:"messaging-revoke-direct-conversation"`
		MessagingBlockedEitherWay              string `query:"messaging-blocked-either-way"`
		MessagingBlocks                        string `query:"messaging-blocks"`
		MessagingMessageByClientID             string `query:"messaging-message-by-client-id"`
		MessagingInsertMessage                 string `query:"messaging-insert-message"`
		MessagingTouchConversation             string `query:"messaging-touch-conversation"`
		MessagingReopenHelpdesk                string `query:"messaging-reopen-helpdesk"`
		MessagingMessagesBefore                string `query:"messaging-messages-before"`
		MessagingMessagesAfter                 string `query:"messaging-messages-after"`
		MessagingAdvanceReadMarker             string `query:"messaging-advance-read-marker"`
		MessagingMessageInConversation         string `query:"messaging-message-in-conversation"`
		MessagingInsertHelpdesk                string `query:"messaging-insert-helpdesk"`
		MessagingHelpdeskID                    string `query:"messaging-helpdesk-id"`
		MessagingListBlocks                    string `query:"messaging-list-blocks"`
		MessagingInsertBlock                   string `query:"messaging-insert-block"`
		MessagingDeleteBlock                   string `query:"messaging-delete-block"`
		MessagingConsumeRequestQuota           string `query:"messaging-consume-request-quota"`
		MessagingReportableMessage             string `query:"messaging-reportable-message"`
		MessagingInsertAbuseReport             string `query:"messaging-insert-abuse-report"`
		MessagingAdminListHelpdesk             string `query:"messaging-admin-list-helpdesk"`
		MessagingAdminGetHelpdesk              string `query:"messaging-admin-get-helpdesk"`
		MessagingAdminCounts                   string `query:"messaging-admin-counts"`
		MessagingAdminSetHelpdeskStatus        string `query:"messaging-admin-set-helpdesk-status"`
		MessagingAdminListAbuseReports         string `query:"messaging-admin-list-abuse-reports"`
		MessagingAdminGetAbuseReport           string `query:"messaging-admin-get-abuse-report"`
		MessagingAdminResolveAbuseReport       string `query:"messaging-admin-resolve-abuse-report"`

		PostContactTarget          string `query:"post-contact-target"`
		PostContactForRequester    string `query:"post-contact-for-requester"`
		PostContactInsert          string `query:"post-contact-insert"`
		PostContactAssignAuthor    string `query:"post-contact-assign-author"`
		PostContactList            string `query:"post-contact-list"`
		PostContactLockAuthor      string `query:"post-contact-lock-author"`
		PostContactLockDeliverable string `query:"post-contact-lock-deliverable"`
		PostContactConsentCurrent  string `query:"post-contact-consent-current"`
		PostContactSetStatus       string `query:"post-contact-set-status"`
	}

	PgOpts struct {
		Logg                 *slog.Logger
		DSN                  string
		MigrationsFolderPath string
		QueriesFolderPath    string
	}

	Pg struct {
		logg    *slog.Logger
		db      *pgxpool.Pool
		queries *Queries
	}
)

func NewPgStore(o PgOpts) (Store, error) {
	parsedConfig, err := pgxpool.ParseConfig(o.DSN)
	if err != nil {
		return nil, err
	}

	dbPool, err := pgxpool.NewWithConfig(context.Background(), parsedConfig)
	if err != nil {
		return nil, err
	}

	queries, err := loadQueries(o.QueriesFolderPath)
	if err != nil {
		return nil, err
	}

	if err := runMigrations(dbPool, o.MigrationsFolderPath); err != nil {
		return nil, err
	}
	o.Logg.Info("migrations ran successfully")

	return &Pg{
		logg:    o.Logg,
		db:      dbPool,
		queries: queries,
	}, nil
}

func (s *Pg) Bootstrap() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := s.db.Ping(ctx); err != nil {
		s.db.Close()
		return err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		} else {
			_ = tx.Commit(ctx)
		}
	}()

	return s.bootstrapMasterSigner(ctx, tx)
}

func (s *Pg) Pool() *pgxpool.Pool {
	return s.db
}

func loadQueries(queriesPath string) (*Queries, error) {
	parsedQueries, err := goyesql.ParseFile(queriesPath)
	if err != nil {
		return nil, err
	}

	loadedQueries := &Queries{}

	if err := goyesql.ScanToStruct(loadedQueries, parsedQueries, nil); err != nil {
		return nil, fmt.Errorf("failed to scan queries: %w", err)
	}

	return loadedQueries, nil
}

func runMigrations(dbPool *pgxpool.Pool, migrationsPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	conn, err := dbPool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()

	migrator, err := migrate.NewMigrator(ctx, conn.Conn(), "schema_version")
	if err != nil {
		return err
	}

	if err := migrator.LoadMigrations(os.DirFS(migrationsPath)); err != nil {
		return err
	}

	if err := migrator.Migrate(ctx); err != nil {
		return err
	}

	return nil
}
