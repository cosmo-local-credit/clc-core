package migrations

import (
	"os"
	"strings"
	"testing"

	"github.com/jackc/tern/v2/migrate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBaselineMigrationExists(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)

	found := false
	for _, e := range entries {
		if e.Name() == "001_init.sql" {
			found = true
			break
		}
	}
	assert.True(t, found, "expected a 001_init.sql baseline migration in migrations/")
}

func TestMigrationFiles(t *testing.T) {
	entries, err := os.ReadDir(".")
	require.NoError(t, err)

	var sqlFiles []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			sqlFiles = append(sqlFiles, e.Name())
		}
	}

	assert.Contains(t, sqlFiles, "001_init.sql")
	assert.Contains(t, sqlFiles, "002_unify_deploy_registry.sql")
	assert.Contains(t, sqlFiles, "003_constraint_hardening.sql")
	assert.Contains(t, sqlFiles, "004_timestamptz.sql")
	assert.Contains(t, sqlFiles, "005_rename_protocol_addresses.sql")
	assert.Contains(t, sqlFiles, "006_network_catalog.sql")
	assert.Contains(t, sqlFiles, "007_pool_token_oracle_feeds.sql")
	assert.Contains(t, sqlFiles, "008_market_voucher_indexes.sql")
	assert.Contains(t, sqlFiles, "009_report_feed_index.sql")
	assert.Contains(t, sqlFiles, "010_report_body_normalization.sql")
	assert.Contains(t, sqlFiles, "011_catalog_search_indexes.sql")
	assert.Contains(t, sqlFiles, "012_report_search_indexes.sql")
	assert.Contains(t, sqlFiles, "013_voucher_relationship_filter_indexes.sql")
	assert.Contains(t, sqlFiles, "014_user_geo.sql")
	assert.Contains(t, sqlFiles, "015_deploy_catalog_promotion.sql")
	assert.Contains(t, sqlFiles, "016_deploy_terms.sql")
	assert.Contains(t, sqlFiles, "017_send_message_shares.sql")
	assert.Contains(t, sqlFiles, "018_admin_user_search_indexes.sql")
	assert.Contains(t, sqlFiles, "019_account_relationship_indexes.sql")
	assert.Contains(t, sqlFiles, "020_admin_otx_indexes.sql")
	assert.Contains(t, sqlFiles, "021_pool_quoter_type.sql")
	assert.Contains(t, sqlFiles, "022_image_urls.sql")
	assert.Contains(t, sqlFiles, "023_offering_crud.sql")
	assert.Contains(t, sqlFiles, "024_oracle_feed_chains.sql")
	assert.Contains(t, sqlFiles, "025_report_management_indexes.sql")
	assert.Contains(t, sqlFiles, "026_dispatch_verdict_statuses.sql")
	assert.Contains(t, sqlFiles, "027_gnosis_platform_contracts.sql")
	assert.Contains(t, sqlFiles, "028_otx_tracking_id_index.sql")
	assert.Contains(t, sqlFiles, "029_user_profile_preferences.sql")
	assert.Contains(t, sqlFiles, "030_voucher_display_name.sql")
	assert.Contains(t, sqlFiles, "031_pool_deploy_unit_of_account.sql")
	assert.Contains(t, sqlFiles, "032_pool_display_name.sql")
	assert.Contains(t, sqlFiles, "033_pool_owner_index.sql")
	assert.Contains(t, sqlFiles, "034_symbol_occupancy_indexes.sql")
	assert.Contains(t, sqlFiles, "035_pool_deploy_fee_settings.sql")
	assert.Contains(t, sqlFiles, "036_custom_vocabulary.sql")
	assert.Contains(t, sqlFiles, "037_deploy_name_occupancy_indexes.sql")
	assert.Contains(t, sqlFiles, "038_webauthn_credential_state.sql")
	assert.Contains(t, sqlFiles, "039_voucher_reviews.sql")
	assert.Contains(t, sqlFiles, "067_pool_reviews.sql")
	assert.Contains(t, sqlFiles, "068_admin_username_search_index.sql")
	assert.Contains(t, sqlFiles, "069_key_rotation.sql")
	assert.Contains(t, sqlFiles, "070_reserved_noop.sql")
	assert.Contains(t, sqlFiles, "071_reserved_noop.sql")
	assert.Contains(t, sqlFiles, "072_reserved_noop.sql")
	assert.Contains(t, sqlFiles, "073_drop_recovery_objects.sql")
	assert.Contains(t, sqlFiles, "074_messaging.sql")
	assert.Contains(t, sqlFiles, "075_account_retirement.sql")
	assert.Contains(t, sqlFiles, "076_report_timing_index.sql")
	assert.Contains(t, sqlFiles, "077_oracle_feed_metadata.sql")
	assert.Contains(t, sqlFiles, "078_gnosis_usd_feed.sql")
	assert.Contains(t, sqlFiles, "079_router_state.sql")
	assert.Contains(t, sqlFiles, "080_routed_swaps.sql")
	assert.Contains(t, sqlFiles, "081_message_resource_context.sql")
	assert.Contains(t, sqlFiles, "082_safe_approval_milestones.sql")
	assert.Contains(t, sqlFiles, "083_post_contact_requests.sql")
	assert.Contains(t, sqlFiles, "084_conversation_deletions.sql")
	assert.Contains(t, sqlFiles, "085_public_profiles.sql")
	assert.Contains(t, sqlFiles, "086_regional_authority.sql")
	assert.Contains(t, sqlFiles, "087_voucher_display_symbols.sql")
	assert.Contains(t, sqlFiles, "088_restore_regional_authority.sql")
	assert.Contains(t, sqlFiles, "089_regional_listing_approval.sql")
	assert.Contains(t, sqlFiles, "090_regional_resource_moderation.sql")
	assert.Contains(t, sqlFiles, "091_regional_public_read_views.sql")
	assert.Contains(t, sqlFiles, "092_optional_account_contacts.sql")
	assert.Contains(t, sqlFiles, "093_offering_price_text.sql")
	assert.Contains(t, sqlFiles, "094_voucher_terms_history.sql")
	assert.Contains(t, sqlFiles, "095_pool_terms_history.sql")
	assert.Contains(t, sqlFiles, "040_editable_vocabulary.sql")
	assert.Contains(t, sqlFiles, "041_recipient_identities.sql")
	assert.Contains(t, sqlFiles, "042_recipient_lookup_indexes.sql")
	assert.Contains(t, sqlFiles, "043_voucher_marker_style.sql")
	assert.Contains(t, sqlFiles, "044_pool_geo_index.sql")
	assert.Contains(t, sqlFiles, "045_education_marker_icon.sql")
	assert.Contains(t, sqlFiles, "046_protocol_fee_controller.sql")
	assert.Contains(t, sqlFiles, "047_user_catalogs.sql")
	assert.Contains(t, sqlFiles, "048_catalog_descriptions.sql")
	assert.Contains(t, sqlFiles, "049_transfer_valuation_snapshots.sql")
	assert.Contains(t, sqlFiles, "050_catalog_tags.sql")
	assert.Contains(t, sqlFiles, "053_relay_operations.sql")
	assert.Contains(t, sqlFiles, "054_catalog_ownership.sql")
	assert.Contains(t, sqlFiles, "055_remove_offering_classification.sql")
	assert.Contains(t, sqlFiles, "056_unit_of_account_vocabulary.sql")
	assert.Contains(t, sqlFiles, "057_wants.sql")
	assert.Contains(t, sqlFiles, "058_report_pools.sql")
	assert.Contains(t, sqlFiles, "059_viewport_spatial_indexes.sql")
	assert.Contains(t, sqlFiles, "060_report_marker_style.sql")
	assert.Contains(t, sqlFiles, "061_retirement_requests.sql")
	assert.Contains(t, sqlFiles, "064_admin_role.sql")
	assert.Contains(t, sqlFiles, "065_admin_role_index.sql")
	assert.Contains(t, sqlFiles, "066_optional_want_contact.sql")
	for _, name := range sqlFiles {
		assert.True(t,
			name == "001_init.sql" ||
				name == "002_unify_deploy_registry.sql" ||
				name == "003_constraint_hardening.sql" ||
				name == "004_timestamptz.sql" ||
				name == "005_rename_protocol_addresses.sql" ||
				name == "006_network_catalog.sql" ||
				name == "007_pool_token_oracle_feeds.sql" ||
				name == "008_market_voucher_indexes.sql" ||
				name == "009_report_feed_index.sql" ||
				name == "010_report_body_normalization.sql" ||
				name == "011_catalog_search_indexes.sql" ||
				name == "012_report_search_indexes.sql" ||
				name == "013_voucher_relationship_filter_indexes.sql" ||
				name == "014_user_geo.sql" ||
				name == "015_deploy_catalog_promotion.sql" ||
				name == "016_deploy_terms.sql" ||
				name == "017_send_message_shares.sql" ||
				name == "018_admin_user_search_indexes.sql" ||
				name == "019_account_relationship_indexes.sql" ||
				name == "020_admin_otx_indexes.sql" ||
				name == "021_pool_quoter_type.sql" ||
				name == "022_image_urls.sql" ||
				name == "023_offering_crud.sql" ||
				name == "024_oracle_feed_chains.sql" ||
				name == "025_report_management_indexes.sql" ||
				name == "026_dispatch_verdict_statuses.sql" ||
				name == "027_gnosis_platform_contracts.sql" ||
				name == "028_otx_tracking_id_index.sql" ||
				name == "029_user_profile_preferences.sql" ||
				name == "030_voucher_display_name.sql" ||
				name == "031_pool_deploy_unit_of_account.sql" ||
				name == "032_pool_display_name.sql" ||
				name == "033_pool_owner_index.sql" ||
				name == "034_symbol_occupancy_indexes.sql" ||
				name == "035_pool_deploy_fee_settings.sql" ||
				name == "036_custom_vocabulary.sql" ||
				name == "037_deploy_name_occupancy_indexes.sql" ||
				name == "038_webauthn_credential_state.sql" ||
				name == "039_voucher_reviews.sql" ||
				name == "040_editable_vocabulary.sql" ||
				name == "041_recipient_identities.sql" ||
				name == "042_recipient_lookup_indexes.sql" ||
				name == "043_voucher_marker_style.sql" ||
				name == "044_pool_geo_index.sql" ||
				name == "045_education_marker_icon.sql" ||
				name == "046_protocol_fee_controller.sql" ||
				name == "047_user_catalogs.sql" ||
				name == "048_catalog_descriptions.sql" ||
				name == "049_transfer_valuation_snapshots.sql" ||
				name == "050_catalog_tags.sql" ||
				name == "051_user_resource_limits.sql" ||
				name == "052_unicode_usernames.sql" ||
				name == "053_relay_operations.sql" ||
				name == "054_catalog_ownership.sql" ||
				name == "055_remove_offering_classification.sql" ||
				name == "056_unit_of_account_vocabulary.sql" ||
				name == "057_wants.sql" ||
				name == "058_report_pools.sql" ||
				name == "059_viewport_spatial_indexes.sql" ||
				name == "060_report_marker_style.sql" ||
				name == "061_retirement_requests.sql" ||
				name == "062_safe_signers.sql" ||
				name == "063_safe_execute_otx.sql" ||
				name == "064_admin_role.sql" ||
				name == "065_admin_role_index.sql" ||
				name == "066_optional_want_contact.sql" ||
				name == "067_pool_reviews.sql" ||
				name == "068_admin_username_search_index.sql" ||
				name == "069_key_rotation.sql" ||
				name == "070_reserved_noop.sql" ||
				name == "071_reserved_noop.sql" ||
				name == "072_reserved_noop.sql" ||
				name == "073_drop_recovery_objects.sql" ||
				name == "074_messaging.sql" ||
				name == "075_account_retirement.sql" ||
				name == "076_report_timing_index.sql" ||
				name == "077_oracle_feed_metadata.sql" ||
				name == "078_gnosis_usd_feed.sql" ||
				name == "079_router_state.sql" ||
				name == "080_routed_swaps.sql" ||
				name == "081_message_resource_context.sql" ||
				name == "082_safe_approval_milestones.sql" ||
				name == "083_post_contact_requests.sql" ||
				name == "084_conversation_deletions.sql" ||
				name == "085_public_profiles.sql" ||
				name == "086_regional_authority.sql" ||
				name == "087_voucher_display_symbols.sql" ||
				name == "088_restore_regional_authority.sql" ||
				name == "089_regional_listing_approval.sql" ||
				name == "090_regional_resource_moderation.sql" ||
				name == "091_regional_public_read_views.sql" ||
				name == "092_optional_account_contacts.sql" ||
				name == "093_offering_price_text.sql" ||
				name == "094_voucher_terms_history.sql" ||
				name == "095_pool_terms_history.sql",
			"unexpected migration file %s", name,
		)
	}
}

func TestMigrationSequenceLoads(t *testing.T) {
	files, err := migrate.FindMigrations(os.DirFS("."))
	require.NoError(t, err)
	assert.Equal(t, []string{
		"001_init.sql",
		"002_unify_deploy_registry.sql",
		"003_constraint_hardening.sql",
		"004_timestamptz.sql",
		"005_rename_protocol_addresses.sql",
		"006_network_catalog.sql",
		"007_pool_token_oracle_feeds.sql",
		"008_market_voucher_indexes.sql",
		"009_report_feed_index.sql",
		"010_report_body_normalization.sql",
		"011_catalog_search_indexes.sql",
		"012_report_search_indexes.sql",
		"013_voucher_relationship_filter_indexes.sql",
		"014_user_geo.sql",
		"015_deploy_catalog_promotion.sql",
		"016_deploy_terms.sql",
		"017_send_message_shares.sql",
		"018_admin_user_search_indexes.sql",
		"019_account_relationship_indexes.sql",
		"020_admin_otx_indexes.sql",
		"021_pool_quoter_type.sql",
		"022_image_urls.sql",
		"023_offering_crud.sql",
		"024_oracle_feed_chains.sql",
		"025_report_management_indexes.sql",
		"026_dispatch_verdict_statuses.sql",
		"027_gnosis_platform_contracts.sql",
		"028_otx_tracking_id_index.sql",
		"029_user_profile_preferences.sql",
		"030_voucher_display_name.sql",
		"031_pool_deploy_unit_of_account.sql",
		"032_pool_display_name.sql",
		"033_pool_owner_index.sql",
		"034_symbol_occupancy_indexes.sql",
		"035_pool_deploy_fee_settings.sql",
		"036_custom_vocabulary.sql",
		"037_deploy_name_occupancy_indexes.sql",
		"038_webauthn_credential_state.sql",
		"039_voucher_reviews.sql",
		"040_editable_vocabulary.sql",
		"041_recipient_identities.sql",
		"042_recipient_lookup_indexes.sql",
		"043_voucher_marker_style.sql",
		"044_pool_geo_index.sql",
		"045_education_marker_icon.sql",
		"046_protocol_fee_controller.sql",
		"047_user_catalogs.sql",
		"048_catalog_descriptions.sql",
		"049_transfer_valuation_snapshots.sql",
		"050_catalog_tags.sql",
		"051_user_resource_limits.sql",
		"052_unicode_usernames.sql",
		"053_relay_operations.sql",
		"054_catalog_ownership.sql",
		"055_remove_offering_classification.sql",
		"056_unit_of_account_vocabulary.sql",
		"057_wants.sql",
		"058_report_pools.sql",
		"059_viewport_spatial_indexes.sql",
		"060_report_marker_style.sql",
		"061_retirement_requests.sql",
		"062_safe_signers.sql",
		"063_safe_execute_otx.sql",
		"064_admin_role.sql",
		"065_admin_role_index.sql",
		"066_optional_want_contact.sql",
		"067_pool_reviews.sql",
		"068_admin_username_search_index.sql",
		"069_key_rotation.sql",
		"070_reserved_noop.sql",
		"071_reserved_noop.sql",
		"072_reserved_noop.sql",
		"073_drop_recovery_objects.sql",
		"074_messaging.sql",
		"075_account_retirement.sql",
		"076_report_timing_index.sql",
		"077_oracle_feed_metadata.sql",
		"078_gnosis_usd_feed.sql",
		"079_router_state.sql",
		"080_routed_swaps.sql",
		"081_message_resource_context.sql",
		"082_safe_approval_milestones.sql",
		"083_post_contact_requests.sql",
		"084_conversation_deletions.sql",
		"085_public_profiles.sql",
		"086_regional_authority.sql",
		"087_voucher_display_symbols.sql",
		"088_restore_regional_authority.sql",
		"089_regional_listing_approval.sql",
		"090_regional_resource_moderation.sql",
		"091_regional_public_read_views.sql",
		"092_optional_account_contacts.sql",
		"093_offering_price_text.sql",
		"094_voucher_terms_history.sql",
		"095_pool_terms_history.sql",
	}, files)
}

func TestPublicProfileMigrationKeepsPersonalFieldsOptIn(t *testing.T) {
	content, err := os.ReadFile("085_public_profiles.sql")
	require.NoError(t, err)
	up, _, found := strings.Cut(string(content), "---- create above / drop below ----")
	require.True(t, found)
	assert.Contains(t, up, "public_profile_enabled BOOLEAN NOT NULL DEFAULT TRUE")
	assert.Contains(t, up, "public_profile_avatar BOOLEAN NOT NULL DEFAULT TRUE")
	assert.Contains(t, up, "public_profile_vouchers BOOLEAN NOT NULL DEFAULT TRUE")
	assert.Contains(t, up, "public_profile_posts BOOLEAN NOT NULL DEFAULT FALSE")
	for _, field := range []string{"name", "bio", "website", "email", "phone", "country", "location_name", "precise_location", "preferred_currency", "activity"} {
		assert.Contains(t, up, "public_profile_"+field+" BOOLEAN NOT NULL DEFAULT FALSE")
	}
}

func TestMessageResourceContextMigration(t *testing.T) {
	content, err := os.ReadFile("081_message_resource_context.sql")
	require.NoError(t, err)
	up, down, found := strings.Cut(string(content), "---- create above / drop below ----")
	require.True(t, found)
	assert.Contains(t, up, "ADD COLUMN resource_context JSONB")
	assert.Contains(t, up, "jsonb_typeof(resource_context) = 'object'")
	assert.Contains(t, up, "NULLIF(BTRIM(body), '') IS NOT NULL")
	assert.Contains(t, up, "resource_context IS NOT NULL")
	assert.Contains(t, down, "DROP COLUMN resource_context")
}

func TestRouterStateMigration(t *testing.T) {
	content, err := os.ReadFile("079_router_state.sql")
	require.NoError(t, err)
	up, down, found := strings.Cut(string(content), "---- create above / drop below ----")
	require.True(t, found)

	// NULL is "never heard"; 0 is parity on chain, so it must stay storable.
	assert.Contains(t, up, "ADD COLUMN IF NOT EXISTS price_index NUMERIC")
	assert.Contains(t, up, "CHECK (price_index IS NULL OR price_index >= 0)")
	for _, field := range []string{"allowed", "limit", "price", "oracle"} {
		assert.Contains(t, up, "ADD COLUMN IF NOT EXISTS "+field+"_block BIGINT")
		assert.Contains(t, up, "ADD COLUMN IF NOT EXISTS "+field+"_log_index INT")
		assert.Contains(t, down, "DROP COLUMN IF EXISTS "+field+"_block")
	}
	assert.Contains(t, up, "CREATE TABLE IF NOT EXISTS pool_token_liquidity")
	assert.Contains(t, up, "CREATE TABLE IF NOT EXISTS pool_chain_state")
	assert.Contains(t, up, "quoter_verified        BOOLEAN     NOT NULL DEFAULT FALSE")
	assert.Contains(t, down, "DROP TABLE IF EXISTS pool_chain_state")
	assert.Contains(t, down, "DROP TABLE IF EXISTS pool_token_liquidity")
	assert.NotContains(t, up, "CREATE EXTENSION")
}

func TestRoutedSwapsMigration(t *testing.T) {
	content, err := os.ReadFile("080_routed_swaps.sql")
	require.NoError(t, err)
	up, down, found := strings.Cut(string(content), "---- create above / drop below ----")
	require.True(t, found)

	assert.Contains(t, up, "CREATE TABLE IF NOT EXISTS routed_swaps")
	assert.Contains(t, up, "tracking_id    UUID        PRIMARY KEY")
	assert.Contains(t, up, "CREATE TABLE IF NOT EXISTS routed_swap_hops")
	assert.Contains(t, up, "REFERENCES routed_swaps(tracking_id) ON DELETE CASCADE")
	assert.Contains(t, up, "PRIMARY KEY (tracking_id, hop_index)")
	assert.Contains(t, down, "DROP TABLE IF EXISTS routed_swap_hops")
	assert.Contains(t, down, "DROP TABLE IF EXISTS routed_swaps")
}

func TestKeyRotationMigration(t *testing.T) {
	content, err := os.ReadFile("069_key_rotation.sql")
	require.NoError(t, err)
	up, _, _ := strings.Cut(string(content), "---- create above / drop below ----")
	// Retirement is case-insensitive like every other address lookup.
	assert.Contains(t, up, "ON address_rotations (lower(old_address))")
	// The trigger must guard inserts and address moves alike, and serialize with
	// RotateUserAddress through the same advisory key.
	assert.Contains(t, up, "BEFORE INSERT OR UPDATE OF blockchain_address ON users")
	assert.Contains(t, up, "hashtextextended('user-address:' || lower(NEW.blockchain_address), 0)")
	assert.Contains(t, up, "CONSTRAINT = 'users_address_retired'")
	assert.Contains(t, up, "'unverified', 'moved'")
	assert.Contains(t, up, "ADD COLUMN carried BOOLEAN NOT NULL DEFAULT false")
}

func TestAdminUsernameSearchIndexMigration(t *testing.T) {
	content, err := os.ReadFile("068_admin_username_search_index.sql")
	require.NoError(t, err)

	s := string(content)
	// The indexed expression must be the one userSearchPredicate emits.
	assert.Contains(t, s, "ON users USING gin (lower(username) gin_trgm_ops)")
	// A partial index would hide pending and rejected accounts from search.
	assert.NotContains(t, strings.Split(s, "---- create above / drop below ----")[0], "WHERE")
	assert.Contains(t, s, "ANALYZE users;")
	assert.Contains(t, s, "DROP INDEX IF EXISTS users_username_trgm_idx;")
}

func TestOptionalWantContactMigration(t *testing.T) {
	content, err := os.ReadFile("066_optional_want_contact.sql")
	require.NoError(t, err)
	s := string(content)
	assert.Contains(t, s, "DROP CONSTRAINT IF EXISTS wants_has_contact")
	assert.NotContains(t, strings.Split(s, "---- create above / drop below ----")[0], "DROP CONSTRAINT wants_contact_permissions_known")
	assert.NotContains(t, strings.Split(s, "---- create above / drop below ----")[0], "DROP CONSTRAINT wants_contact_text_length")
}

func TestAdminRoleMigrationsStayInSeparateTransactions(t *testing.T) {
	role, err := os.ReadFile("064_admin_role.sql")
	require.NoError(t, err)
	index, err := os.ReadFile("065_admin_role_index.sql")
	require.NoError(t, err)
	assert.Contains(t, string(role), "ADD VALUE 'ADMIN'")
	assert.NotContains(t, string(role), "CREATE INDEX")
	assert.Contains(t, string(index), "users_role_id_idx")
	assert.Contains(t, string(index), "(id DESC)")
	assert.Contains(t, string(index), "WHERE role IN ('ADMIN', 'SUPERADMIN')")
}

func TestUnitOfAccountVocabularyMigration(t *testing.T) {
	content, err := os.ReadFile("056_unit_of_account_vocabulary.sql")
	require.NoError(t, err)
	s := string(content)
	assert.Contains(t, s, "CREATE TABLE unit_of_account")
	assert.Contains(t, s, "ALTER TABLE users ALTER COLUMN preferred_currency TYPE TEXT")
	assert.Contains(t, s, "HOUR")
	assert.Equal(t, 5, strings.Count(s, "REFERENCES unit_of_account(value) ON UPDATE CASCADE"))
	assert.Contains(t, s, "char_length(voucher_uoa) <= 32")
	assert.NotContains(t, s, "UPDATE transfer_valuation_snapshots SET")
}

func TestCatalogTagsMigration(t *testing.T) {
	content, err := os.ReadFile("050_catalog_tags.sql")
	require.NoError(t, err)
	s := string(content)
	assert.Contains(t, s, "CREATE TABLE catalog_tags")
	assert.Contains(t, s, "tag_value TEXT NOT NULL REFERENCES token_tag(value)")
	assert.Contains(t, s, "ON UPDATE CASCADE")
	assert.Contains(t, s, "PRIMARY KEY (catalog_id, tag_value)")
}

func TestTransferValuationSnapshotsMigration(t *testing.T) {
	content, err := os.ReadFile("049_transfer_valuation_snapshots.sql")
	require.NoError(t, err)
	s := string(content)
	assert.Contains(t, s, "tracking_id       UUID NOT NULL")
	assert.Contains(t, s, "PRIMARY KEY (tracking_id, token_address)")
	assert.Contains(t, s, "voucher_value     NUMERIC NOT NULL")
	assert.NotContains(t, s, "token_amount_raw")
	assert.NotContains(t, s, "uoa_value")
}

func TestCatalogDescriptionMigration(t *testing.T) {
	content, err := os.ReadFile("048_catalog_descriptions.sql")
	require.NoError(t, err)
	s := string(content)
	assert.Contains(t, s, "ADD COLUMN description TEXT")
	assert.Contains(t, s, "char_length(description) BETWEEN 1 AND 500")
	assert.Contains(t, s, "catalogs_name_trgm_idx")
	assert.Contains(t, s, "catalogs_location_trgm_idx")
	assert.Contains(t, s, "catalogs_description_trgm_idx")
}

func TestPoolGeoIndexMigration(t *testing.T) {
	content, err := os.ReadFile("044_pool_geo_index.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "CREATE INDEX IF NOT EXISTS pools_geo_gist_idx")
	assert.Contains(t, s, "USING gist (point(geo_lng, geo_lat))")
	assert.NotContains(t, s, "CREATE EXTENSION")
}

func TestVoucherMarkerStyleMigration(t *testing.T) {
	content, err := os.ReadFile("043_voucher_marker_style.sql")
	require.NoError(t, err)

	s := string(content)
	// Lookup tables, so a new glyph or colour is an INSERT.
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS voucher_marker_icon")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS voucher_marker_color")
	assert.Equal(t, 2, strings.Count(s, "ON CONFLICT (value) DO NOTHING"))
	// Both ends of the promotion carry the choice.
	for _, table := range []string{"vouchers", "deployed_tokens"} {
		assert.Contains(t, s, "ALTER TABLE "+table+"\n    ADD COLUMN IF NOT EXISTS marker_icon TEXT;")
		assert.Contains(t, s, "ALTER TABLE "+table+"\n    ADD COLUMN IF NOT EXISTS marker_color TEXT;")
		assert.Contains(t, s, "CONSTRAINT "+table+"_marker_icon_fk")
		assert.Contains(t, s, "CONSTRAINT "+table+"_marker_color_fk")
	}
	// Re-running must be a no-op.
	assert.Equal(t, 4, strings.Count(s, "DROP CONSTRAINT IF EXISTS"))
	assert.Equal(t, 4, strings.Count(s, "ADD CONSTRAINT"))
	// NULL means automatic: nothing is defaulted or backfilled, and a rename
	// must not silently rewrite a value clients key their drawing on.
	assert.NotContains(t, s, "NOT NULL")
	assert.NotContains(t, s, "DEFAULT")
	assert.NotContains(t, s, "UPDATE vouchers")
	assert.NotContains(t, s, "ON UPDATE CASCADE")
}

func TestWebAuthnCredentialStateMigration(t *testing.T) {
	content, err := os.ReadFile("038_webauthn_credential_state.sql")
	require.NoError(t, err)

	s := string(content)
	// Existing rows must land in 'legacy', never 'active': they were written
	// before registration was proven, and sign-in trusts only active rows.
	assert.Contains(t, s, "state       TEXT        NOT NULL DEFAULT 'legacy'")
	assert.Contains(t, s, "ALTER COLUMN state DROP DEFAULT")
	assert.NotContains(t, s, "DEFAULT 'active'")
	assert.Contains(t, s, "CHECK (state IN ('pending', 'active', 'failed', 'legacy', 'unverified'))")
	assert.Contains(t, s, "webauthn_credentials_tracking_id_idx")
}

func TestDeployNameOccupancyIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("037_deploy_name_occupancy_indexes.sql")
	require.NoError(t, err)

	s := string(content)
	for _, want := range []string{
		"vouchers_normalized_name_idx",
		"pools_normalized_name_idx",
		"deployed_tokens_open_normalized_name_idx",
		"deployed_pools_open_normalized_name_idx",
	} {
		assert.Contains(t, s, want)
	}

	// The indexed expression has to stay byte-identical to the predicate in
	// voucher-display-name-taken / pool-display-name-taken, or the planner
	// silently falls back to a sequential scan over the whole catalog.
	assert.Equal(t, 2, strings.Count(s,
		`lower(regexp_replace(btrim(COALESCE(display_name, name)), '\s+', ' ', 'g'))`))
	assert.Equal(t, 2, strings.Count(s,
		`lower(regexp_replace(btrim(name), '\s+', ' ', 'g'))`))

	assert.Equal(t, 2, strings.Count(s, "WHERE status IN ('PENDING', 'CONFIRMED')"))
	assert.Equal(t, 4, strings.Count(s, "CREATE INDEX IF NOT EXISTS"))
	assert.NotContains(t, s, "CREATE UNIQUE INDEX")
	assert.NotContains(t, s, "CREATE INDEX CONCURRENTLY")
}

func TestSymbolOccupancyIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("034_symbol_occupancy_indexes.sql")
	require.NoError(t, err)

	s := string(content)
	for _, want := range []string{
		"vouchers_symbol_upper_idx",
		"ON vouchers (upper(symbol))",
		"pools_symbol_upper_idx",
		"ON pools (upper(symbol))",
		"deployed_tokens_open_symbol_upper_idx",
		"ON deployed_tokens (upper(symbol))",
		"deployed_pools_open_symbol_upper_idx",
		"ON deployed_pools (upper(symbol))",
	} {
		assert.Contains(t, s, want)
	}
	assert.Equal(t, 2, strings.Count(s, "WHERE status IN ('PENDING', 'CONFIRMED')"))
	assert.Equal(t, 4, strings.Count(s, "CREATE INDEX IF NOT EXISTS"))
	assert.NotContains(t, s, "CREATE UNIQUE INDEX")
	assert.NotContains(t, s, "CREATE INDEX CONCURRENTLY")
}

func TestPoolDisplayNameMigration(t *testing.T) {
	content, err := os.ReadFile("032_pool_display_name.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS display_name TEXT")
	assert.Contains(t, s, "pools_display_name_valid")
	assert.Contains(t, s, "display_name = btrim(display_name)")
	assert.Contains(t, s, "char_length(display_name) BETWEEN 1 AND 80")
	assert.Contains(t, s, "pools_display_name_trgm_idx")
	assert.Contains(t, s, "lower(COALESCE(display_name, name)) gin_trgm_ops")
}

func TestPoolDeployUnitOfAccountMigration(t *testing.T) {
	content, err := os.ReadFile("031_pool_deploy_unit_of_account.sql")
	require.NoError(t, err)

	assert.Contains(t, string(content), "ADD COLUMN IF NOT EXISTS unit_of_account TEXT")
}

func TestVoucherDisplayNameMigration(t *testing.T) {
	content, err := os.ReadFile("030_voucher_display_name.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS display_name TEXT")
	assert.Contains(t, s, "vouchers_display_name_valid")
	assert.Contains(t, s, "display_name = btrim(display_name)")
	assert.Contains(t, s, "char_length(display_name) BETWEEN 1 AND 120")
	assert.Contains(t, s, "DROP INDEX IF EXISTS vouchers_active_name_trgm_idx")
	assert.Contains(t, s, "vouchers_active_display_name_trgm_idx")
	assert.Contains(t, s, "lower(COALESCE(display_name, name)) gin_trgm_ops")
	assert.Contains(t, s, "WHERE active")
}

func TestOracleFeedChainsMigration(t *testing.T) {
	content, err := os.ReadFile("024_oracle_feed_chains.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS chain_id BIGINT")
	assert.Contains(t, s, "SET chain_id = 42220")
	assert.Contains(t, s, "UNIQUE (chain_id, name)")
	assert.Contains(t, s, "oracle_feeds_chain_address_idx")
	assert.Contains(t, s, "0x9a48d9b0AF457eF040281A9Af3867bc65522Fecd")
	assert.Contains(t, s, "0x0826492a24b1dBd1d8fcB4701b38C557CE685e9D")
	assert.Contains(t, s, "0x3D207061Dbe8E2473527611BFecB87Ff12b28dDa")
}

func TestOracleFeedMetadataMigration(t *testing.T) {
	content, err := os.ReadFile("077_oracle_feed_metadata.sql")
	require.NoError(t, err)
	up, down, found := strings.Cut(string(content), "---- create above / drop below ----")
	require.True(t, found)

	assert.Contains(t, up, "ADD COLUMN IF NOT EXISTS description TEXT")
	assert.Contains(t, up, "ADD COLUMN IF NOT EXISTS decimals SMALLINT")
	assert.Contains(t, up, "ADD COLUMN IF NOT EXISTS max_staleness_seconds INT")
	// Gnosis EUR / USD, with a margin over its 24 h heartbeat.
	assert.Contains(t, up, "(100, 'EUR', '0xab70BCB260073d036d1660201e9d5405F5829b7a', 'EUR / USD', 8, 93600)")
	assert.Contains(t, up, "ON CONFLICT (chain_id, name) DO UPDATE")
	assert.Contains(t, up, "ADD COLUMN IF NOT EXISTS oracle_address TEXT")
	assert.Contains(t, up, "oracle_address ~ '^0x[0-9a-fA-F]{40}$'")
	// Existing mappings keep their aggregator.
	assert.Contains(t, up, "SET oracle_address = f.address")
	assert.Contains(t, down, "DROP COLUMN IF EXISTS oracle_address")
}

func TestGnosisUSDFeedMigration(t *testing.T) {
	content, err := os.ReadFile("078_gnosis_usd_feed.sql")
	require.NoError(t, err)
	up, down, found := strings.Cut(string(content), "---- create above / drop below ----")
	require.True(t, found)

	// Chainlink USDC / USD stands in for USD, with a margin over its 24 h heartbeat.
	assert.Contains(t, up, "(100, 'USD', '0x26C31ac71010aF62E6B486D1132E266D6298857D', 'USDC / USD', 8, 93600)")
	assert.Contains(t, up, "ON CONFLICT (chain_id, name) DO UPDATE")
	// Tokens already mapped to the aggregator pick up the new row.
	assert.Contains(t, up, "SET oracle_feed_id = f.id")
	assert.Contains(t, down, "DELETE FROM oracle_feeds WHERE chain_id = 100 AND name = 'USD'")
}

func TestSendMessageSharesMigration(t *testing.T) {
	content, err := os.ReadFile("017_send_message_shares.sql")
	require.NoError(t, err)

	s := string(content)
	assert.NotContains(t, s, "ALTER TABLE users")
	assert.NotContains(t, s, "tracking_id")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS user_shares")
	assert.Contains(t, s, "tx_hash            TEXT NOT NULL")
	assert.Contains(t, s, "owner_user_id      INT NOT NULL REFERENCES users(id)")
	assert.Contains(t, s, "authorized_user_id INT NOT NULL REFERENCES users(id)")
	assert.Contains(t, s, "(share_permission & 7) = share_permission")
	assert.Contains(t, s, "share_permission <> 0 OR NULLIF(BTRIM(extra_note), '') IS NOT NULL")
	assert.Contains(t, s, "CHAR_LENGTH(extra_note) <= 500")
	assert.Contains(t, s, "user_shares_tx_hash_lower_unique")
	assert.Contains(t, s, "update_user_shares_timestamp")
}

func TestDeployTermsMigration(t *testing.T) {
	content, err := os.ReadFile("016_deploy_terms.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "ALTER TABLE deployed_tokens")
	assert.Contains(t, s, "ALTER TABLE deployed_pools")
	assert.Equal(t, 2, strings.Count(s, "ADD COLUMN IF NOT EXISTS terms TEXT"))
}

func TestPoolQuoterTypeMigration(t *testing.T) {
	content, err := os.ReadFile("021_pool_quoter_type.sql")
	require.NoError(t, err)

	s := string(content)
	// Both ends of the promotion: the deploy row records it, the catalog row
	// serves it. Recording it on only one of the two would leave the API unable
	// to report what the deploy already knew.
	assert.Contains(t, s, "ALTER TABLE deployed_pools")
	assert.Contains(t, s, "ALTER TABLE pools")
	assert.Equal(t, 2, strings.Count(s, "ADD COLUMN IF NOT EXISTS quoter_type TEXT"))
	// The same closed set the request validator enforces (pkg/api,
	// oneof=decimal oracle relative), so a direct write cannot store a value the
	// API would have rejected.
	assert.Equal(t, 2, strings.Count(s, "IN ('decimal', 'oracle', 'relative')"))
	// Re-running must be a no-op: the columns are guarded, and each constraint is
	// dropped before it is added.
	assert.Equal(t, 2, strings.Count(s, "DROP CONSTRAINT IF EXISTS"))
	// Nullable and unbackfilled — NULL means unknown, not decimal.
	assert.NotContains(t, s, "NOT NULL")
	assert.NotContains(t, s, "DEFAULT")
	assert.NotContains(t, s, "UPDATE pools")
}

func TestPoolQuoterTypeInBaseline(t *testing.T) {
	// The usual fold: a fresh database gets the column from the baseline, and the
	// ALTER above is the no-op catch-up for existing ones.
	baseline, err := os.ReadFile("001_init.sql")
	require.NoError(t, err)
	catalog, err := os.ReadFile("006_network_catalog.sql")
	require.NoError(t, err)

	assert.Contains(t, string(baseline), "quoter_type                     TEXT,")
	assert.Contains(t, string(baseline), "deployed_pools_quoter_type_valid")
	assert.Contains(t, string(baseline), "pools_quoter_type_valid")
	// 006 defines pools too, so the fold has to land in both files.
	assert.Contains(t, string(catalog), "pools_quoter_type_valid")
}

func TestMarketVoucherIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("008_market_voucher_indexes.sql")
	require.NoError(t, err)

	s := string(content)
	// Turns the per-page lateral kind lookup into an index-only scan.
	assert.Contains(t, s, "offerings_available_voucher_type_idx")
	assert.Contains(t, s, "ON offerings (voucher_id, commodity_type)")
	assert.Contains(t, s, "WHERE available")
	// Core PostgreSQL GiST point_ops — PostGIS is deliberately not required.
	assert.Contains(t, s, "vouchers_geo_gist_idx")
	assert.Contains(t, s, "USING gist (point(geo_lng, geo_lat))")
	assert.Contains(t, s, "WHERE active AND geo_lat IS NOT NULL")
	// No PostGIS dependency: no extension, no geometry/geography types.
	assert.NotContains(t, s, "CREATE EXTENSION")
	assert.NotContains(t, s, "geography(")
	assert.NotContains(t, s, "geometry(")
	assert.NotContains(t, s, "gist_geometry_ops")
	// Re-running the migration must be a no-op.
	assert.Equal(t, 2, strings.Count(s, "CREATE INDEX IF NOT EXISTS"))
	// The primary key already drives the unbounded descending page scan.
	assert.NotContains(t, s, "ON vouchers (id")
}

func TestAdminUserSearchIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("018_admin_user_search_indexes.sql")
	require.NoError(t, err)

	s := string(content)
	// Trigram, not B-tree: a generic plan cannot range-scan a B-tree for
	// `lower(col) LIKE lower($1) || '%'`.
	assert.Contains(t, s, "CREATE EXTENSION IF NOT EXISTS pg_trgm")
	// One index per column the directory search matches, and the expression must
	// be the one the query emits or the planner cannot use it.
	assert.Contains(t, s, "ON users USING gin (lower(name) gin_trgm_ops)")
	assert.Contains(t, s, "ON users USING gin (lower(email) gin_trgm_ops)")
	assert.Contains(t, s, "ON users USING gin (lower(phone) gin_trgm_ops)")
	assert.Contains(t, s, "ON users USING gin (lower(blockchain_address) gin_trgm_ops)")
	// Country and role are not searched, so indexing them would buy nothing.
	assert.NotContains(t, s, "lower(country)")
	assert.NotContains(t, s, "(role")
	// Each statement ends at the operator class, so none of the four carries a
	// partial predicate: an operator must be able to find a rejected account.
	assert.Equal(t, 4, strings.Count(s, "gin_trgm_ops);"))
	// Re-running the migration must be a no-op.
	assert.Equal(t, 4, strings.Count(s, "CREATE INDEX IF NOT EXISTS"))
	// Expression statistics do not exist until the index does.
	assert.Contains(t, s, "ANALYZE users;")
}

func TestAccountRelationshipIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("019_account_relationship_indexes.sql")
	require.NoError(t, err)

	s := string(content)
	// The indexed expression must be the one the comparisons emit, or the planner
	// cannot use it.
	assert.Contains(t, s, "ON vouchers (lower(owner_address))")
	assert.Contains(t, s, "ON reports (lower(author_address))")
	assert.Equal(t, 2, strings.Count(s, "CREATE INDEX IF NOT EXISTS"))
	assert.Contains(t, s, "ANALYZE vouchers;")
	assert.Contains(t, s, "ANALYZE reports;")
}

func TestAdminOTXIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("020_admin_otx_indexes.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "otx_type_id_idx")
	assert.Contains(t, s, "dispatch_status_idx")
	assert.Contains(t, s, "CREATE EXTENSION IF NOT EXISTS pg_trgm")
	assert.Contains(t, s, "ON otx USING gin (lower(tracking_id::text) gin_trgm_ops)")
	assert.Contains(t, s, "ON otx USING gin (lower(tx_hash) gin_trgm_ops)")
	assert.Equal(t, 4, strings.Count(s, "CREATE INDEX IF NOT EXISTS"))
	assert.Contains(t, s, "ANALYZE otx;")
}

func TestBaselineMigrationContainsLegacySchema(t *testing.T) {
	content, err := os.ReadFile("001_init.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS deployed_tokens")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS token_deploy_meta")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS protocol_addresses")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS pool_deploy_meta")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS deployed_pools")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS oracle_feeds")
	assert.Contains(t, s, "POOL_DEPLOY_STEP")
	assert.Contains(t, s, "POOL_PROXY_DEPLOY")
	assert.Contains(t, s, "TOKEN_UNIQUE_SYMBOL_INDEX")
	assert.Contains(t, s, "LIMITER")
	assert.Contains(t, s, "FEE_POLICY")
	assert.Contains(t, s, "ORACLE_QUOTER")
	assert.Contains(t, s, "RELATIVE_QUOTER")
	assert.Contains(t, s, "token_name")
	assert.Contains(t, s, "token_symbol")
	assert.Contains(t, s, "admin")
	assert.Contains(t, s, "UNIQUE (otx_id)")
	assert.Contains(t, s, "REFERENCES otx(id)")
	assert.Contains(t, s, "REFERENCES platform_contracts(id)")
	assert.Contains(t, s, "protocol_fee_controller")
	assert.Contains(t, s, "decimal_quoter")
	assert.Contains(t, s, "fees_decoupled")
	assert.Contains(t, s, "quoter_address")
	assert.Contains(t, s, "limiter_address")
	assert.Contains(t, s, "token_registry_address")
	assert.Contains(t, s, "fee_policy_address")
	assert.Contains(t, s, "SWAPPOOL")
	assert.Contains(t, s, "name       TEXT NOT NULL UNIQUE")
	assert.Contains(t, s, "address    TEXT NOT NULL")
	assert.Contains(t, s, "created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP")
	assert.Contains(t, s, "updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP")
	assert.Contains(t, s, "CREATE TRIGGER update_oracle_feeds_timestamp")
	assert.Contains(t, s, "BEFORE UPDATE ON oracle_feeds")
	assert.Contains(t, s, "update_timestamp()")
	assert.Contains(t, s, "INSERT INTO oracle_feeds (name, address) VALUES")
	assert.Contains(t, s, "('USDT', '0x5e37AF40A7A344ec9b03CCD34a250F3dA9a20B02')")
	assert.Contains(t, s, "('KES',  '0x85d4Ec34339478F73c153710B19f2D5C402dce6F')")
	assert.Contains(t, s, "ON CONFLICT (name) DO UPDATE SET")
	assert.Contains(t, s, "updated_at = CURRENT_TIMESTAMP")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS upgrade_meta")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS token_tag")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS token_deploy_meta_tags")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS deployed_token_tags")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS pool_deploy_meta_tags")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS deployed_pool_tags")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS webauthn_credentials")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS users")
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS user_deployments")
	assert.Contains(t, s, "CONSTRAINT keystore_public_key_key UNIQUE (public_key)")
	assert.Contains(t, s, "RELAY_DELEGATE")
	assert.Contains(t, s, "RELAY_EXEC")
	assert.Contains(t, s, "RELAY_DELEGATE_EXEC")
	assert.Contains(t, s, "ACCOUNT_REGISTER")
	assert.Contains(t, s, "blockchain_address")
	assert.Contains(t, s, "CONSTRAINT users_email_unique UNIQUE (email)")
	assert.Contains(t, s, "CONSTRAINT users_phone_unique UNIQUE (phone)")
	assert.Contains(t, s, "CONSTRAINT users_at_least_one_contact CHECK (email IS NOT NULL OR phone IS NOT NULL)")
	assert.Contains(t, s, "user_role")
	assert.Contains(t, s, "user_status")
	assert.Contains(t, s, "SUPERADMIN")
	// Seed superadmin is stored in canonical EIP-55 checksummed form.
	assert.Contains(t, s, "0x33a573149db22e759fB9A38Bcc461C12855c2645")
	assert.NotContains(t, s, "0x33a573149db22e759fb9a38bcc461c12855c2645")
}

func TestUnifyDeployRegistryMigration(t *testing.T) {
	content, err := os.ReadFile("002_unify_deploy_registry.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS deploy_status_type")
	assert.Contains(t, s, "('PENDING')")
	assert.Contains(t, s, "('CONFIRMED')")
	assert.Contains(t, s, "('FAILED')")
	assert.Contains(t, s, "SET status = 'CONFIRMED'")
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS decimals")
	assert.Contains(t, s, "ALTER COLUMN address DROP NOT NULL")
	assert.Contains(t, s, "FROM token_deploy_meta m")
	assert.Contains(t, s, "FROM pool_deploy_meta m")
	assert.Contains(t, s, "INSERT INTO deployed_token_tags")
	assert.Contains(t, s, "INSERT INTO deployed_pool_tags")
	assert.Contains(t, s, "DROP TABLE IF EXISTS token_deploy_meta")
	assert.Contains(t, s, "DROP TABLE IF EXISTS pool_deploy_meta")
	assert.Contains(t, s, "m.pool_decimals")
}

func TestConstraintHardeningMigration(t *testing.T) {
	content, err := os.ReadFile("003_constraint_hardening.sql")
	require.NoError(t, err)

	s := string(content)
	// 1a: one mutable dispatch row per OTX.
	assert.Contains(t, s, "ALTER COLUMN otx_id SET NOT NULL")
	assert.Contains(t, s, "ADD CONSTRAINT dispatch_otx_id_unique UNIQUE (otx_id)")
	// 1b: master key FK + DB-enforced singleton.
	assert.Contains(t, s, "ADD CONSTRAINT master_key_id_fkey FOREIGN KEY (id) REFERENCES keystore(id)")
	assert.Contains(t, s, "CREATE UNIQUE INDEX IF NOT EXISTS master_key_singleton_idx")
	// 1c: nonce hardening.
	assert.Contains(t, s, "ALTER COLUMN next_nonce TYPE BIGINT")
	assert.Contains(t, s, "CHECK (next_nonce >= 0)")
	assert.Contains(t, s, "ALTER COLUMN nonce TYPE BIGINT")
	assert.Contains(t, s, "CHECK (nonce >= 0)")
	// 1d: domain checks on the post-002 unified registries.
	assert.Contains(t, s, "deployed_tokens_decimals_range")
	assert.Contains(t, s, "deployed_pools_decimals_range")
	assert.Contains(t, s, "CHECK (decimals BETWEEN 0 AND 255)")
	assert.Contains(t, s, "users_quotas_nonneg")
	assert.Contains(t, s, "deployed_tokens_geo_valid")
	assert.Contains(t, s, "deployed_pools_geo_valid")
	assert.Contains(t, s, "deployed_tokens_confirmed_has_address")
	assert.Contains(t, s, "deployed_pools_confirmed_has_address")
	assert.NotContains(t, s, "token_deploy_meta")
	assert.NotContains(t, s, "pool_deploy_meta")
	// 1e: indexes duplicated by unique constraints.
	assert.Contains(t, s, "DROP INDEX IF EXISTS public_key_idx")
	assert.Contains(t, s, "DROP INDEX IF EXISTS users_blockchain_address_idx")
	assert.Contains(t, s, "DROP INDEX IF EXISTS user_deployments_tracking_id_idx")
	// 2a: seeded superadmin canonicalized to EIP-55.
	assert.Contains(t, s, "SET blockchain_address = '0x33a573149db22e759fB9A38Bcc461C12855c2645'")
	// 2b: case-insensitive uniqueness backstops + shape checks.
	assert.Contains(t, s, "ON keystore (lower(public_key))")
	assert.Contains(t, s, "ON users (lower(blockchain_address))")
	assert.Contains(t, s, "ON deployed_tokens (lower(address))")
	assert.Contains(t, s, "ON deployed_pools (lower(address))")
	for _, name := range []string{
		"keystore_public_key_format",
		"users_blockchain_address_format",
		"deployed_tokens_address_format",
		"deployed_pools_address_format",
		"upgrade_meta_address_format",
		"platform_contracts_address_format",
		"pool_addresses_address_format",
		"protocol_addresses_address_format",
		"oracle_feeds_address_format",
		"webauthn_address_format",
	} {
		assert.Contains(t, s, name)
	}
	assert.Contains(t, s, `~ '^0x[0-9a-fA-F]{40}$'`)
	// Stored values stay EIP-55 checksummed — never force lowercase storage.
	assert.NotContains(t, s, "= lower(address)")
	assert.NotContains(t, s, "= lower(blockchain_address)")
}

func TestTimestamptzMigration(t *testing.T) {
	content, err := os.ReadFile("004_timestamptz.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "SET LOCAL TIME ZONE 'UTC'")
	assert.Contains(t, s, "TYPE TIMESTAMPTZ")
	// An explicit USING clause forces a full table rewrite even at UTC.
	assert.NotContains(t, s, "USING")
	// SET LOCAL depends on tern's default per-migration transaction.
	assert.NotContains(t, s, "disable-tx")
	for _, tbl := range []string{
		"keystore", "master_key", "noncestore", "otx", "dispatch",
		"upgrade_meta", "platform_contracts", "deployed_tokens",
		"protocol_addresses", "deployed_pools", "oracle_feeds",
		"webauthn_credentials",
	} {
		assert.Contains(t, s, "ALTER TABLE "+tbl)
	}
	// Upgrade path still mentions the old name until 005 renames.
	assert.Contains(t, s, "pool_addresses")
}

func TestRenameProtocolAddressesMigration(t *testing.T) {
	content, err := os.ReadFile("005_rename_protocol_addresses.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "RENAME TO protocol_addresses")
	assert.Contains(t, s, "protocol_addresses_address_format")
	assert.Contains(t, s, "update_protocol_addresses_timestamp")
}

func TestPoolTokenOracleFeedsMigration(t *testing.T) {
	content, err := os.ReadFile("007_pool_token_oracle_feeds.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "DROP COLUMN IF EXISTS exchange_rate")
	assert.Contains(t, s, "DROP CONSTRAINT IF EXISTS pool_tokens_rate_nonneg")
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS oracle_feed_id INT")
	assert.Contains(t, s, "FOREIGN KEY (oracle_feed_id) REFERENCES oracle_feeds(id)")
	assert.Contains(t, s, "pool_tokens_oracle_feed_id_idx")
}

func TestNetworkCatalogMigration(t *testing.T) {
	content, err := os.ReadFile("006_network_catalog.sql")
	require.NoError(t, err)

	s := string(content)
	// Catalog + content tables.
	for _, tbl := range []string{
		"voucher_type", "vouchers", "voucher_tags",
		"pools", "pool_tags", "pool_tokens",
		"report_status_type", "reports",
		"report_vouchers", "report_tags", "report_verifiers",
		"commodity_type", "offering_frequency", "offerings", "offering_tags",
	} {
		assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS "+tbl+" (")
	}
	// On-chain identity: (chain_id, address) unique + lower() backstop.
	assert.Contains(t, s, "UNIQUE (chain_id, address)")
	assert.Contains(t, s, "ON vouchers (chain_id, lower(address))")
	assert.Contains(t, s, "ON pools (chain_id, lower(address))")
	// Deploy pipeline links to the catalog; no fake pipeline rows for imports.
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS voucher_id INT UNIQUE REFERENCES vouchers(id)")
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS pool_id INT UNIQUE REFERENCES pools(id)")
	assert.NotContains(t, s, "otx")
	// Identity: user default voucher is a column on users (§1 I6).
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS default_voucher_id INT REFERENCES vouchers(id)")
	// Pool default voucher is a pool fact (§3 P7), hard FK to the catalog.
	assert.Regexp(t, `default_voucher_id\s+INT REFERENCES vouchers\(id\)`, s)
	// Composition cache is a labelled snapshot (§3 P9/P13).
	assert.Contains(t, s, "synced_at")
	assert.Contains(t, s, "pool_tokens_rate_nonneg")
	assert.Contains(t, s, "pool_tokens_limit_nonneg")
	// Shared tag vocabulary + per-entity junctions; no polymorphic taggings.
	assert.Contains(t, s, "REFERENCES token_tag(value)")
	assert.Contains(t, s, "('Regenerative Agriculture')")
	assert.NotContains(t, s, "entity_type")
	// Lookup seeds.
	for _, seed := range []string{
		"('DEMURRAGE')", "('GIFTABLE_EXPIRING')", "('UNKNOWN')",
		"('DRAFT')", "('SUBMITTED')", "('APPROVED')", "('REJECTED')",
		"('GOOD')", "('SERVICE')",
		"('day')", "('week')", "('month')", "('year')",
	} {
		assert.Contains(t, s, seed)
	}
	// Report constraints (§4.2).
	assert.Contains(t, s, "body             JSONB NOT NULL")
	assert.Contains(t, s, "reports_period_valid")
	assert.Contains(t, s, "reports_rejection_when_rejected")
	assert.Contains(t, s, "reports_rejection_only_if_rejected")
	assert.Contains(t, s, "reports_author_format")
	// Offering constraints (§5.2).
	assert.Contains(t, s, "offerings_seller_format")
	assert.Contains(t, s, "offerings_price_nonneg")
	assert.Contains(t, s, "offerings_quantity_nonneg")
	// Addresses stay EIP-55 checksummed — never force lowercase storage.
	assert.NotContains(t, s, "= lower(address)")
	// No data movement inside tern (importer is a separate command).
	assert.NotContains(t, s, "FROM pool_router")
	assert.NotContains(t, s, "FROM sarafu_network")
}

// The baseline carries the network catalog (same DDL as 006) so fresh
// databases create it from 001 and 006's guarded DDL no-ops. The registry
// link columns stay 006-only (002's status/decimals pattern) for identical
// column order on both paths.
func TestBaselineCarriesNetworkCatalog(t *testing.T) {
	content, err := os.ReadFile("001_init.sql")
	require.NoError(t, err)

	s := string(content)
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS voucher_type",
		"CREATE TABLE IF NOT EXISTS vouchers",
		"CREATE TABLE IF NOT EXISTS voucher_tags",
		"CREATE TABLE IF NOT EXISTS pools",
		"CREATE TABLE IF NOT EXISTS pool_tags",
		"CREATE TABLE IF NOT EXISTS pool_tokens",
		"CREATE TABLE IF NOT EXISTS report_status_type",
		"CREATE TABLE IF NOT EXISTS reports",
		"CREATE TABLE IF NOT EXISTS report_vouchers",
		"CREATE TABLE IF NOT EXISTS report_tags",
		"CREATE TABLE IF NOT EXISTS report_verifiers",
		"CREATE TABLE IF NOT EXISTS commodity_type",
		"CREATE TABLE IF NOT EXISTS offering_frequency",
		"CREATE TABLE IF NOT EXISTS offerings",
		"CREATE TABLE IF NOT EXISTS offering_tags",
		"vouchers_chain_address_lower_key",
		"pools_chain_address_lower_key",
		"vouchers_geo_valid",
		"pools_geo_valid",
		"pools_fee_ppm_range",
		"offerings_price_nonneg",
		"ADD COLUMN IF NOT EXISTS default_voucher_id INT REFERENCES vouchers(id)",
		"('Regenerative Agriculture')",
	} {
		assert.Contains(t, s, want)
	}
	// Registry link columns must not be folded into 001.
	assert.NotContains(t, s, "voucher_id INT UNIQUE")
	assert.NotContains(t, s, "pool_id INT UNIQUE")
}

// The baseline carries the post-010 report shape so a fresh database gets the
// normalized tables from 001 and 010's guarded DDL no-ops. Column order must
// match what 010 leaves on an upgraded database or the two paths diverge.
func TestBaselineCarriesNormalizedReports(t *testing.T) {
	content, err := os.ReadFile("001_init.sql")
	require.NoError(t, err)

	s := string(content)
	for _, want := range []string{
		"CREATE TABLE IF NOT EXISTS report_media_kind",
		"CREATE TABLE IF NOT EXISTS report_images",
		"CREATE TABLE IF NOT EXISTS report_attachments",
		"body             TEXT NOT NULL DEFAULT ''",
		"report_images_url_unique UNIQUE (report_id, url)",
		"report_images_url_http",
		"report_attachments_url_http",
		"reports_form_fields_not_blank",
		"kind      TEXT NOT NULL REFERENCES report_media_kind(value)",
	} {
		assert.Contains(t, s, want)
	}
	// The dropped columns must be gone from the reports table specifically —
	// vouchers, pools and offerings keep their own location_name.
	start := strings.Index(s, "CREATE TABLE IF NOT EXISTS reports (")
	require.NotEqual(t, -1, start, "reports table not found in baseline")
	reportsBlock := s[start : start+strings.Index(s[start:], "\n);")]
	assert.NotContains(t, reportsBlock, "location_name")
	assert.NotContains(t, reportsBlock, "rejection_reason")
	assert.NotContains(t, reportsBlock, "JSONB")
	assert.NotContains(t, s, "reports_rejection_when_rejected")
	assert.NotContains(t, s, "reports_rejection_only_if_rejected")

	// Form columns are last, matching where ADD COLUMN puts them in 010.
	assert.Regexp(t,
		`updated_at       TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,\n(\s*--[^\n]*\n)*\s*host_name        TEXT,\n\s*participants     TEXT,\n\s*time_taken       TEXT,`,
		reportsBlock)
}

func TestReportBodyNormalizationMigration(t *testing.T) {
	content, err := os.ReadFile("010_report_body_normalization.sql")
	require.NoError(t, err)

	s := string(content)
	// The write-time parser, shared by this migration and the importer.
	for _, fn := range []string{
		"report_md_inline", "report_md_list", "report_md_block",
		"report_body_markdown", "report_body_images",
		"report_body_attachments", "report_body_form",
	} {
		assert.Contains(t, s, "CREATE OR REPLACE FUNCTION "+fn)
	}
	// ALTER ... TYPE ... USING keeps `body` in place; add-drop-rename would move
	// it and break column-order parity with the 001 path.
	assert.Contains(t, s, "ALTER COLUMN body TYPE TEXT USING report_body_markdown(body)")
	assert.NotContains(t, s, "RENAME COLUMN")
	// Data movement is guarded on `body` still being JSONB so the migration is a
	// no-op on a fresh database, where 001 already created the final shape.
	assert.Contains(t, s, "AND data_type = 'jsonb'")
	// Both dropped columns, and rejection's two CHECKs which reference it.
	assert.Contains(t, s, "DROP COLUMN IF EXISTS location_name")
	assert.Contains(t, s, "DROP COLUMN IF EXISTS rejection_reason")
	assert.Contains(t, s, "DROP CONSTRAINT IF EXISTS reports_rejection_when_rejected")
	assert.Contains(t, s, "DROP CONSTRAINT IF EXISTS reports_rejection_only_if_rejected")
	// Only http(s) media is ever stored, so no request re-filters data URIs.
	assert.Contains(t, s, "report_images_url_http")
	assert.Contains(t, s, "report_attachments_url_http")
	// Re-running must not double-insert.
	assert.Contains(t, s, "ON CONFLICT DO NOTHING")
	// The form backfill must not fire update_reports_timestamp: that BEFORE
	// UPDATE trigger overrides updated_at, which would stamp every row carrying
	// a form with the migration's run time — and the feed orders by updated_at.
	assert.Contains(t, s, "DISABLE TRIGGER update_reports_timestamp")
	assert.Contains(t, s, "ENABLE TRIGGER update_reports_timestamp")
}

// The baseline carries the hardened constraints inline (same names as 003)
// so fresh databases get them from 001 and 003's guarded ALTERs no-op.
func TestBaselineCarriesHardenedConstraints(t *testing.T) {
	content, err := os.ReadFile("001_init.sql")
	require.NoError(t, err)

	s := string(content)
	for _, want := range []string{
		"CONSTRAINT dispatch_otx_id_unique UNIQUE (otx_id)",
		"CONSTRAINT master_key_id_fkey FOREIGN KEY (id) REFERENCES keystore(id)",
		"master_key_singleton_idx",
		"BIGINT NOT NULL DEFAULT 0",
		"CONSTRAINT noncestore_next_nonce_nonneg CHECK (next_nonce >= 0)",
		"CONSTRAINT otx_nonce_nonneg CHECK (nonce >= 0)",
		"keystore_public_key_format",
		"users_blockchain_address_format",
		"users_quotas_nonneg",
		"deployed_tokens_address_format",
		"deployed_tokens_geo_valid",
		"deployed_pools_address_format",
		"deployed_pools_geo_valid",
		"upgrade_meta_address_format",
		"platform_contracts_address_format",
		"protocol_addresses_address_format",
		"oracle_feeds_address_format",
		"webauthn_address_format",
		"keystore_public_key_lower_key",
		"users_blockchain_address_lower_key",
		"deployed_tokens_address_lower_key",
		"deployed_pools_address_lower_key",
	} {
		assert.Contains(t, s, want)
	}
	// Indexes duplicated by unique constraints must not come back.
	assert.NotContains(t, s, "public_key_idx ON keystore")
	assert.NotContains(t, s, "users_blockchain_address_idx")
	assert.NotContains(t, s, "user_deployments_tracking_id_idx")
}

func TestReportFeedIndexMigration(t *testing.T) {
	content, err := os.ReadFile("009_report_feed_index.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "reports_status_updated_idx")
	// Column order must match the feed's keyset predicate so neither the first
	// page nor a cursor page needs a sort.
	assert.Contains(t, s, "ON reports (status, updated_at DESC, id DESC)")
}

func TestCatalogSearchIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("011_catalog_search_indexes.sql")
	require.NoError(t, err)

	s := string(content)

	// pg_trgm, not a text_pattern_ops B-tree: pgx may execute these statements
	// from a cached generic plan, which cannot derive a B-tree range from a
	// parameterized LIKE.
	assert.Contains(t, s, "CREATE EXTENSION IF NOT EXISTS pg_trgm")
	// Exactly one extension, and it is the trusted one a database owner can
	// install without superuser. Distance is a later slice: earthdistance is not
	// trusted, and PostGIS would need an image change.
	assert.Equal(t, 1, strings.Count(s, "CREATE EXTENSION"))
	assert.NotContains(t, s, "CREATE EXTENSION IF NOT EXISTS earthdistance")
	assert.NotContains(t, s, "CREATE EXTENSION IF NOT EXISTS cube")
	assert.NotContains(t, s, "CREATE EXTENSION IF NOT EXISTS postgis")
	assert.NotContains(t, s, "geography(")
	assert.NotContains(t, s, "geometry(")

	// Trigram indexes on the lowered expressions the search actually queries.
	for _, want := range []string{
		"vouchers_active_name_trgm_idx",
		"ON vouchers USING gin (lower(name) gin_trgm_ops)",
		"vouchers_active_symbol_trgm_idx",
		"ON vouchers USING gin (lower(symbol) gin_trgm_ops)",
		"pools_name_trgm_idx",
		"ON pools USING gin (lower(name) gin_trgm_ops)",
		"pools_symbol_trgm_idx",
		"ON pools USING gin (lower(symbol) gin_trgm_ops)",
	} {
		assert.Contains(t, s, want)
	}
	// The voucher indexes are partial on the catalog's visibility predicate, so
	// they hold only rows a search can return. Pools carry no such flag.
	assert.Equal(t, 2, strings.Count(s, "WHERE active"))

	// Reverse tag indexes: every junction's primary key is entity-first, which
	// cannot serve tag-first filtering or facet aggregation.
	for _, want := range []string{
		"ON offering_tags (tag_value, offering_id)",
		"ON voucher_tags (tag_value, voucher_id)",
		"ON pool_tags (tag_value, pool_id)",
		"ON report_tags (tag_value, report_id)",
	} {
		assert.Contains(t, s, want)
	}

	// Re-running the migration must be a no-op.
	assert.Equal(t, 8, strings.Count(s, "CREATE INDEX IF NOT EXISTS"))
	assert.NotContains(t, s, "CREATE INDEX CONCURRENTLY")

	// Expression-index statistics only exist once the index does, and the
	// planner needs them to cost lower(name) against a trigram index at all.
	assert.Contains(t, s, "ANALYZE vouchers")
	assert.Contains(t, s, "ANALYZE pools")

	// tern wraps each migration in a transaction, which CREATE INDEX
	// CONCURRENTLY cannot join; the tables are small enough not to need it.
	assert.NotContains(t, s, "disable-tx")
}

// The report search indexes are partial on the feed's own visibility predicate, so the index
// holds only rows a search can return. Title and description are both indexed; the body is
// deliberately not — it is normalized into a separate structure and needs a different shape.
func TestReportSearchIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("012_report_search_indexes.sql")
	require.NoError(t, err)

	s := string(content)

	for _, want := range []string{
		"reports_approved_title_trgm_idx",
		"reports_approved_description_trgm_idx",
	} {
		assert.Contains(t, s, want)
	}

	// Trigram GIN, not a B-tree: a generic plan cannot derive a B-tree range from
	// `lower(title) LIKE lower($1) || '%'`.
	assert.Contains(t, s, "gin (lower(title) gin_trgm_ops)")
	assert.Contains(t, s, "gin (lower(description) gin_trgm_ops)")
	// Scoped to what the feed can return.
	assert.Contains(t, s, "WHERE status = 'APPROVED'")
	// Expression-index statistics do not exist until ANALYZE has run against the index.
	assert.Contains(t, s, "ANALYZE reports;")
	// The reverse junction index already exists from 011; re-creating it here would be noise.
	assert.NotContains(t, s, "CREATE INDEX IF NOT EXISTS report_tags_tag_report_idx")
}

func TestVoucherRelationshipFilterIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("013_voucher_relationship_filter_indexes.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "ON report_vouchers (voucher_id, report_id)")
	assert.Contains(t, s, "ON pool_tokens (voucher_id, pool_id)")
	assert.Contains(t, s, "WHERE is_allowed")
	assert.Equal(t, 2, strings.Count(s, "CREATE INDEX IF NOT EXISTS"))
	assert.NotContains(t, s, "CREATE INDEX CONCURRENTLY")
	assert.Contains(t, s, "ANALYZE report_vouchers")
	assert.Contains(t, s, "ANALYZE pool_tokens")
}

func TestUserGeoMigration(t *testing.T) {
	content, err := os.ReadFile("014_user_geo.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS location_name TEXT")
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS geo_lat       FLOAT8")
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS geo_lng       FLOAT8")
	assert.Contains(t, s, "users_geo_valid")
	assert.Contains(t, s, "((geo_lat IS NULL) = (geo_lng IS NULL))")
	assert.Contains(t, s, "geo_lat BETWEEN -90 AND 90")
	assert.Contains(t, s, "geo_lng BETWEEN -180 AND 180")
	// Capture only — no proximity query path yet.
	assert.NotContains(t, s, "CREATE INDEX")
	assert.NotContains(t, s, "CREATE EXTENSION")
	assert.NotContains(t, s, "geography(")
	assert.NotContains(t, s, "geometry(")
}

func TestDeployCatalogPromotionMigration(t *testing.T) {
	content, err := os.ReadFile("015_deploy_catalog_promotion.sql")
	require.NoError(t, err)

	s := string(content)

	// Backfills both catalogs and both link columns.
	assert.Contains(t, s, "INSERT INTO vouchers (")
	assert.Contains(t, s, "INSERT INTO pools (")
	assert.Contains(t, s, "SET voucher_id = v.id")
	assert.Contains(t, s, "SET pool_id = p.id")
	assert.Contains(t, s, "INSERT INTO voucher_tags (voucher_id, tag_value)")
	assert.Contains(t, s, "INSERT INTO pool_tags (pool_id, tag_value)")

	// chain_id comes from the factory actually used, never a hardcoded chain.
	assert.Contains(t, s, "INNER JOIN platform_contracts pc ON pc.id = dt.platform_contract_id")
	assert.Contains(t, s, "INNER JOIN platform_contracts pc ON pc.id = dp.platform_contract_id")
	assert.NotContains(t, s, "42220")

	// Conflict inference must use the lower(address) index so imported rows
	// with different casing are matched rather than duplicated.
	assert.Equal(t, 2, strings.Count(s, "ON CONFLICT (chain_id, lower(address)) DO UPDATE SET"))

	// Only CONFIRMED, addressed, still-unlinked deploys are promoted, which is
	// what makes the migration idempotent. Four occurrences: the insert and the
	// link step, for each of vouchers and pools.
	assert.Equal(t, 4, strings.Count(s, "status = 'CONFIRMED'"))
	assert.Contains(t, s, "dt.voucher_id IS NULL")
	assert.Contains(t, s, "dp.pool_id IS NULL")
	assert.Equal(t, 2, strings.Count(s, "ON CONFLICT (voucher_id, tag_value) DO NOTHING")+
		strings.Count(s, "ON CONFLICT (pool_id, tag_value) DO NOTHING"))

	// A backfill must not overwrite curated catalog values: the existing row is
	// the first COALESCE argument throughout, unlike the confirm path.
	assert.Contains(t, s, "COALESCE(vouchers.name,             EXCLUDED.name)")
	assert.Contains(t, s, "COALESCE(pools.name,     EXCLUDED.name)")
	assert.NotContains(t, s, "COALESCE(EXCLUDED.")

	// Geo is copied as a pair so the geo_valid checks cannot be violated.
	assert.Contains(t, s, "CASE WHEN vouchers.geo_lat IS NULL THEN EXCLUDED.geo_lng ELSE vouchers.geo_lng END")
	assert.Contains(t, s, "CASE WHEN pools.geo_lat IS NULL THEN EXCLUDED.geo_lng ELSE pools.geo_lng END")

	// Never invent pipeline facts for catalog rows.
	assert.NotContains(t, s, "INSERT INTO otx")
	assert.NotContains(t, s, "INSERT INTO platform_contracts")
	assert.NotContains(t, s, "INSERT INTO deployed_tokens")
	assert.NotContains(t, s, "INSERT INTO deployed_pools")

	// Data-only, so there is deliberately no 001 baseline fold to keep in sync.
	assert.NotContains(t, s, "CREATE TABLE")
	assert.NotContains(t, s, "ADD COLUMN")
	assert.NotContains(t, s, "ADD CONSTRAINT")
	assert.NotContains(t, s, "DROP")

	// The link columns this migration populates stay 006-only by the same
	// decision that kept them out of the baseline (column-add pattern, so fresh
	// and upgraded databases end up with identical column order).
	catalog, err := os.ReadFile("006_network_catalog.sql")
	require.NoError(t, err)
	assert.Contains(t, string(catalog), "voucher_id INT UNIQUE REFERENCES vouchers(id)")
	assert.Contains(t, string(catalog), "pool_id INT UNIQUE REFERENCES pools(id)")
}

func TestImageURLsMigration(t *testing.T) {
	content, err := os.ReadFile("022_image_urls.sql")
	require.NoError(t, err)

	s := string(content)

	// The avatar column, and the deploy row that carries an icon and banner to
	// catalog promotion. Only deployed_tokens: token_deploy_meta was folded into
	// it and dropped by migration 002, so altering that table would fail.
	assert.Contains(t, s, "ADD COLUMN IF NOT EXISTS avatar_url TEXT")
	assert.Equal(t, 1, strings.Count(s, "ADD COLUMN IF NOT EXISTS icon_url TEXT"))
	assert.Equal(t, 1, strings.Count(s, "ADD COLUMN IF NOT EXISTS banner_url TEXT"))
	assert.NotContains(t, s, "ALTER TABLE token_deploy_meta")

	// New columns are validated; existing catalog columns are not. Six approved
	// reports still hold base64 data URIs that the feed nulls at read time, so a
	// validated constraint on reports.image_url would fail on live data.
	assert.Contains(t, s, "CONSTRAINT users_avatar_url_http")
	assert.NotContains(t, s, "users_avatar_url_http\n        CHECK (avatar_url IS NULL OR avatar_url ~* '^https?://')\n        NOT VALID")
	for _, constraint := range []string{
		"vouchers_image_urls_http",
		"pools_image_urls_http",
		"reports_image_url_http",
	} {
		assert.Contains(t, s, constraint)
	}
	// The clause, not the word: the comment above these constraints explains the
	// choice and mentions it too.
	assert.Equal(t, 3, strings.Count(s, "\n        NOT VALID;"))

	// Re-running must be a no-op: every column is guarded and every constraint is
	// dropped before it is added.
	assert.Equal(t, 5, strings.Count(s, "DROP CONSTRAINT IF EXISTS"))
	assert.Equal(t, 5, strings.Count(s, "ADD CONSTRAINT"))
}

func TestOfferingCRUDMigration(t *testing.T) {
	content, err := os.ReadFile("023_offering_crud.sql")
	require.NoError(t, err)

	s := string(content)

	// A lookup table, like commodity_type and offering_frequency beside it, so a
	// new unit is an INSERT rather than an ALTER TYPE.
	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS offering_unit")
	for _, unit := range []string{
		"kg", "g", "litre", "item", "hour", "day", "bag", "unit",
		"bundle", "piece", "dozen", "serving", "trip", "session", "metre",
	} {
		assert.Contains(t, s, "('"+unit+"')", "unit %s missing from the lookup seed", unit)
	}

	// The unit FK is NOT VALID: imported rows carry free text that must survive.
	// The image CHECK is not, and that asymmetry is the point of this migration --
	// PostgreSQL re-evaluates a CHECK on every row update, so a grandfathered data
	// URI would block the soft delete that unlists an offering.
	assert.Contains(t, s, "CONSTRAINT offerings_unit_fk")
	assert.Equal(t, 1, strings.Count(s, "\n        NOT VALID;"))
	assert.Contains(t, s, "CONSTRAINT offerings_image_url_http")
	assert.NotContains(t, s, "offerings_image_url_http\n        CHECK (image_url IS NULL OR image_url ~* '^https?://')\n        NOT VALID")

	// The legacy values are cleared before the constraint is added, or the
	// validated ADD CONSTRAINT would fail on live data.
	cleanup := strings.Index(s, "SET image_url = NULL")
	constraint := strings.Index(s, "ADD CONSTRAINT\n        offerings_image_url_http")
	if constraint == -1 {
		constraint = strings.Index(s, "offerings_image_url_http\n        CHECK")
	}
	require.NotEqual(t, -1, cleanup, "expected the non-HTTP image_url cleanup")
	require.NotEqual(t, -1, constraint, "expected the image_url check constraint")
	assert.Less(t, cleanup, constraint, "the cleanup must run before the validated constraint")

	// commodity_type is untouched: GOOD and SERVICE stay the only classifications
	// so the eight market kind derivations keep their meaning.
	assert.NotContains(t, s, "UNCLASSIFIED")
	assert.NotContains(t, s, "INSERT INTO commodity_type")

	// Re-running must be a no-op.
	assert.Equal(t, 2, strings.Count(s, "DROP CONSTRAINT IF EXISTS"))
	assert.Equal(t, 2, strings.Count(s, "ADD CONSTRAINT"))
	assert.Contains(t, s, "ON CONFLICT (value) DO NOTHING")
}

// Fresh databases must reach the same shape as one upgraded through 023,
// including the constraint names the parity checks compare.
func TestBaselineCarriesOfferingWriteConstraints(t *testing.T) {
	content, err := os.ReadFile("001_init.sql")
	require.NoError(t, err)

	s := string(content)

	assert.Contains(t, s, "CREATE TABLE IF NOT EXISTS offering_unit")
	for _, unit := range []string{
		"('kg')", "('litre')", "('serving')", "('metre')",
	} {
		assert.Contains(t, s, unit)
	}

	// Named, not inline: an inline column REFERENCES would be offerings_unit_fkey
	// here and offerings_unit_fk after 023.
	assert.Contains(t, s, "CONSTRAINT offerings_unit_fk\n        FOREIGN KEY (unit) REFERENCES offering_unit(value)")
	assert.NotContains(t, s, "unit             TEXT REFERENCES offering_unit(value)")
	assert.Contains(t, s, "CONSTRAINT offerings_image_url_http")

	// The lookup has to exist before the table that references it.
	assert.Less(t,
		strings.Index(s, "CREATE TABLE IF NOT EXISTS offering_unit"),
		strings.Index(s, "CREATE TABLE IF NOT EXISTS offerings ("),
		"offering_unit must be created before offerings references it")

	// Still exactly two classifications.
	assert.Contains(t, s, "INSERT INTO commodity_type (value) VALUES\n    ('GOOD'),\n    ('SERVICE')")
	assert.NotContains(t, s, "UNCLASSIFIED")
}

func TestReportManagementIndexesMigration(t *testing.T) {
	content, err := os.ReadFile("025_report_management_indexes.sql")
	require.NoError(t, err)

	s := string(content)
	// A missing index degrades a management page to a sequential scan, which no
	// other test would notice.
	assert.Contains(t, s, "reports_author_updated_idx")
	assert.Contains(t, s, "reports_title_trgm_idx")
	assert.Contains(t, s, "reports_description_trgm_idx")
	assert.Contains(t, s, "lower(author_address)")
	assert.NotContains(t, s, "WHERE status = 'APPROVED'")
}

func TestPoolOwnerIndexMigration(t *testing.T) {
	content, err := os.ReadFile("033_pool_owner_index.sql")
	require.NoError(t, err)

	s := string(content)
	assert.Contains(t, s, "pools_owner_lower_idx")
	// The expression has to match ownerPredicate's comparison exactly, or the
	// index exists and the planner cannot use it.
	assert.Contains(t, s, "ON pools (lower(owner_address))")
}

func TestReservedNoopMigrations(t *testing.T) {
	for _, name := range []string{"070_reserved_noop.sql", "071_reserved_noop.sql", "072_reserved_noop.sql"} {
		content, err := os.ReadFile(name)
		require.NoError(t, err)
		up, down, found := strings.Cut(string(content), "---- create above / drop below ----")
		require.True(t, found, name)
		for _, section := range []string{up, down} {
			for line := range strings.SplitSeq(section, "\n") {
				line = strings.TrimSpace(line)
				assert.True(t, line == "" || strings.HasPrefix(line, "--") || line == "SELECT 1;",
					"%s must hold only comments and SELECT 1: %q", name, line)
			}
		}
	}
}

func TestDropRecoveryObjectsMigration(t *testing.T) {
	content, err := os.ReadFile("073_drop_recovery_objects.sql")
	require.NoError(t, err)
	up, _, found := strings.Cut(string(content), "---- create above / drop below ----")
	require.True(t, found)

	// A database that never had these objects must pass through unchanged.
	for line := range strings.SplitSeq(up, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "DROP ") {
			assert.Contains(t, line, "IF EXISTS", "every drop must tolerate a missing object: %q", line)
		}
	}
	// Populated recovery tables are an audit trail; the migration must stop first.
	assert.Contains(t, up, "RAISE EXCEPTION 'cannot drop recovery table %: it holds rows'")
	assert.Less(t, strings.Index(up, "RAISE EXCEPTION"), strings.Index(up, "DROP TRIGGER"))
	// The catalog identity function is restored before the tables it consulted go.
	restore := strings.Index(up, "CREATE OR REPLACE FUNCTION sync_catalog_identity()")
	require.GreaterOrEqual(t, restore, 0)
	assert.Less(t, restore, strings.Index(up, "DROP TABLE IF EXISTS recovery_identity_supersessions"))
	assert.NotContains(t, up, "voucher_recoveries r", "the restored function must not read recovery tables")
	// Rotation's own trigger is not part of what this removes.
	assert.NotContains(t, up, "users_reject_retired_address")
}
