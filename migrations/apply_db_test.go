package migrations

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/tern/v2/migrate"
	"github.com/stretchr/testify/require"
)

// Core applies every migration when it starts and exits if one fails, so a
// migration the deployed PostgreSQL cannot run puts Core into a restart loop.
// PostGIS must already exist in the target database. Keep its provisioning
// outside Core migrations, including when CI uses a PostGIS-capable image.
var (
	deployedExtensions = map[string]bool{
		"pg_trgm": true,
	}
	createExtension = regexp.MustCompile(`(?i)\bCREATE\s+EXTENSION\s+(?:IF\s+NOT\s+EXISTS\s+)?"?([a-z0-9_]+)"?`)
	sqlLineComment  = regexp.MustCompile(`--[^\n]*`)
)

func TestMigrationsUseDeployedExtensions(t *testing.T) {
	files, err := migrate.FindMigrations(os.DirFS("."))
	require.NoError(t, err)

	for _, name := range files {
		raw, err := os.ReadFile(name)
		require.NoError(t, err)
		up, _, _ := strings.Cut(string(raw), "---- create above / drop below ----")
		for _, match := range createExtension.FindAllStringSubmatch(sqlLineComment.ReplaceAllString(up, ""), -1) {
			require.Truef(t, deployedExtensions[strings.ToLower(match[1])],
				"%s creates extension %q, which deployed databases do not provide; install it on every deployed database before adding it to deployedExtensions",
				name, match[1])
		}
	}
}

func TestDeployedExtensionPatternFindsExtensions(t *testing.T) {
	sql := sqlLineComment.ReplaceAllString(`-- CREATE EXTENSION is repeated here.
CREATE EXTENSION IF NOT EXISTS postgis;
create extension "cube";`, "")
	var names []string
	for _, match := range createExtension.FindAllStringSubmatch(sql, -1) {
		names = append(names, match[1])
	}
	require.Equal(t, []string{"postgis", "cube"}, names)
}

// migrationTestDB uses template0 to control extension availability explicitly.
// PostGIS in the service container's default database does not carry over here.
func migrationTestDB(t *testing.T, provisionPostGIS bool) (context.Context, *pgx.Conn) {
	t.Helper()
	dsn := os.Getenv("CORE_TEST_DSN")
	if dsn == "" {
		t.Skip("CORE_TEST_DSN not set; skipping database migration test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	t.Cleanup(cancel)

	admin, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	name := fmt.Sprintf("clc_migrations_%d", time.Now().UnixNano())
	database := pgx.Identifier{name}.Sanitize()
	_, err = admin.Exec(ctx, "CREATE DATABASE "+database+" TEMPLATE template0")
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, dropMigrationTestDB(admin, database))
	})

	config, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	config.Database = name
	conn, err := pgx.ConnectConfig(ctx, config)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	if provisionPostGIS {
		_, err = conn.Exec(ctx, "CREATE EXTENSION postgis")
		require.NoError(t, err)
	}
	return ctx, conn
}

func dropMigrationTestDB(admin *pgx.Conn, database string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := admin.Exec(ctx, "DROP DATABASE "+database+" WITH (FORCE)")
	return err
}

func migrationTestMigrator(t *testing.T, ctx context.Context, conn *pgx.Conn, source fs.FS) *migrate.Migrator {
	t.Helper()
	migrator, err := migrate.NewMigrator(ctx, conn, "schema_version")
	require.NoError(t, err)
	require.NoError(t, migrator.LoadMigrations(source))
	require.NotEmpty(t, migrator.Migrations)
	return migrator
}

func assertMigrationVersion(t *testing.T, ctx context.Context, migrator *migrate.Migrator, want int32) {
	t.Helper()
	version, err := migrator.GetCurrentVersion(ctx)
	require.NoError(t, err)
	require.Equal(t, want, version)
}

func TestMigrationsApplyToFreshDatabaseDB(t *testing.T) {
	ctx, conn := migrationTestDB(t, true)
	var serverVersion string
	require.NoError(t, conn.QueryRow(ctx, "SHOW server_version").Scan(&serverVersion))
	t.Logf("applying migrations on PostgreSQL %s", serverVersion)

	migrator := migrationTestMigrator(t, ctx, conn, os.DirFS("."))
	require.NoError(t, migrator.Migrate(ctx))
	assertMigrationVersion(t, ctx, migrator, int32(len(migrator.Migrations)))
}

func TestRegionalAuthorityUpgradeDB(t *testing.T) {
	t.Run("reserved 086 with PostGIS provisioned before retry", func(t *testing.T) {
		ctx, conn := migrationTestDB(t, false)
		migrator := migrationTestMigrator(t, ctx, conn, os.DirFS("."))
		require.NoError(t, migrator.MigrateTo(ctx, 87))

		require.ErrorContains(t, migrator.MigrateTo(ctx, 88), "requires PostGIS to be installed and visible")
		assertMigrationVersion(t, ctx, migrator, 87)
		var noRegionTable bool
		require.NoError(t, conn.QueryRow(ctx, "SELECT to_regclass('marketplace_regions') IS NULL").Scan(&noRegionTable))
		require.True(t, noRegionTable)

		_, err := conn.Exec(ctx, "CREATE EXTENSION postgis")
		require.NoError(t, err)
		applyRegionalUpgrade(t, ctx, migrator)
		var count int
		require.NoError(t, conn.QueryRow(ctx, "SELECT count(*) FROM marketplace_regions").Scan(&count))
		require.Zero(t, count)
	})

	t.Run("legacy 086 with saved authority", func(t *testing.T) {
		ctx, conn := migrationTestDB(t, true)
		legacyMigrator := migrationTestMigrator(t, ctx, conn, originalRegionalMigrations(t))
		require.NoError(t, legacyMigrator.MigrateTo(ctx, 87))

		var regionID, userID int64
		require.NoError(t, conn.QueryRow(ctx, `
			INSERT INTO marketplace_regions (name, country_code, boundary, active, revision)
			VALUES ('Legacy Bhutan', 'BTN', ST_Multi(ST_MakeEnvelope(89, 27, 91, 29, 4326)), true, 3)
			RETURNING id
		`).Scan(&regionID))
		require.NoError(t, conn.QueryRow(ctx, `
			INSERT INTO users (blockchain_address, name, email, role, status)
			VALUES ('0x6200000000000000000000000000000000000042', 'Legacy regional fixture',
				'legacy-region@example.invalid', 'REGIONAL_ADMIN', 'APPROVED')
			RETURNING id
		`).Scan(&userID))
		_, err := conn.Exec(ctx, "INSERT INTO marketplace_region_assignments (region_id, user_id) VALUES ($1, $2)", regionID, userID)
		require.NoError(t, err)
		_, err = conn.Exec(ctx, `
			INSERT INTO marketplace_region_events (region_id, subject_id, event, revision)
			VALUES ($1, $2, 'ASSIGNED', 3)
		`, regionID, userID)
		require.NoError(t, err)

		migrator := migrationTestMigrator(t, ctx, conn, os.DirFS("."))
		applyRegionalUpgrade(t, ctx, migrator)

		var revision int64
		var country, role string
		var active, covers bool
		require.NoError(t, conn.QueryRow(ctx, `
			SELECT r.revision, r.country_code, u.role, r.active,
				ST_Covers(r.boundary, ST_SetSRID(ST_MakePoint(90, 28), 4326))
			FROM marketplace_regions r
			JOIN marketplace_region_assignments a ON a.region_id = r.id
			JOIN users u ON u.id = a.user_id
			JOIN marketplace_region_events e ON e.region_id = r.id AND e.subject_id = u.id
			WHERE r.id = $1 AND u.id = $2 AND e.event = 'ASSIGNED' AND e.revision = 3
		`, regionID, userID).Scan(&revision, &country, &role, &active, &covers))
		require.Equal(t, int64(3), revision)
		require.Equal(t, "BTN", country)
		require.Equal(t, "REGIONAL_ADMIN", role)
		require.True(t, active)
		require.True(t, covers)
	})
}

func TestRegionalResourceModerationUpgradeDB(t *testing.T) {
	ctx, conn := migrationTestDB(t, true)
	migrator := migrationTestMigrator(t, ctx, conn, os.DirFS("."))
	require.NoError(t, migrator.MigrateTo(ctx, 89))
	const owner = "0x6200000000000000000000000000000000000043"
	const poolAddress = "0x6200000000000000000000000000000000000044"
	const voucherAddress = "0x6200000000000000000000000000000000000045"
	var ownerID, regionID, poolID, reviewID int64
	require.NoError(t, conn.QueryRow(ctx, `
		INSERT INTO users (blockchain_address, name, email, role, status)
		VALUES ($1, 'Regional migration fixture', 'moderation-upgrade@example.invalid', 'USER', 'APPROVED')
		RETURNING id`, owner).Scan(&ownerID))
	require.NoError(t, conn.QueryRow(ctx, `
		INSERT INTO marketplace_regions (name, boundary, active, revision, listing_policies)
		VALUES ('Regional migration fixture', ST_Multi(ST_MakeEnvelope(89,27,91,29,4326)), true, 2,
			'{"pool":"requiresApproval"}') RETURNING id`).Scan(&regionID))
	require.NoError(t, conn.QueryRow(ctx, `
		INSERT INTO pools (chain_id,address,owner_address,name,symbol,active,geo_lat,geo_lng)
		VALUES (100,$1,$2,'Regional migration pool','RGMP',TRUE,28,90) RETURNING id`, poolAddress, owner).Scan(&poolID))
	require.NoError(t, conn.QueryRow(ctx, `
		INSERT INTO regional_listing_reviews (kind,resource_id,region_id,submitted_by)
		VALUES ('pool',$1,$2,$3) RETURNING id`, poolID, regionID, ownerID).Scan(&reviewID))
	_, err := conn.Exec(ctx, `UPDATE pools SET listing_status='pending',listing_review_id=$2 WHERE id=$1`, poolID, reviewID)
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `INSERT INTO vouchers (chain_id,address,owner_address,name,symbol,active)
		VALUES (100,$1,$2,'Already approved','RGV',TRUE)`, voucherAddress, owner)
	require.NoError(t, err)

	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	require.NoError(t, migrator.MigrateTo(startup, 91))
	assertMigrationVersion(t, ctx, migrator, 91)
	var preservedReview int64
	var poolStatus, voucherStatus, policy string
	var boundsCover, renderBoundsCover bool
	require.NoError(t, conn.QueryRow(ctx, `SELECT listing_review_id,listing_status FROM pools WHERE id=$1`, poolID).Scan(&preservedReview, &poolStatus))
	require.Equal(t, reviewID, preservedReview)
	require.Equal(t, "pending", poolStatus)
	require.NoError(t, conn.QueryRow(ctx, `SELECT listing_status FROM vouchers WHERE address=$1`, voucherAddress).Scan(&voucherStatus))
	require.Equal(t, "approved", voucherStatus)
	require.NoError(t, conn.QueryRow(ctx, `
		SELECT listing_policies->>'pool',
			ST_Covers(boundary, ST_SetSRID(ST_MakePoint(90,28),4326)),
			ST_Covers(display_boundary, ST_SetSRID(ST_MakePoint(90,28),4326))
		FROM marketplace_regions WHERE id=$1`, regionID).Scan(&policy, &boundsCover, &renderBoundsCover))
	require.Equal(t, "requiresApproval", policy)
	require.True(t, boundsCover)
	require.True(t, renderBoundsCover)
}

func applyRegionalUpgrade(t *testing.T, ctx context.Context, migrator *migrate.Migrator) {
	t.Helper()
	// Use Core's startup migration budget for the single pending upgrade.
	startupCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	require.NoError(t, migrator.MigrateTo(startupCtx, 88))
	assertMigrationVersion(t, ctx, migrator, 88)
}

// Replace only the historical migration in this test fixture. The actual
// migration files remain immutable, including the reserved no-op 086.
func originalRegionalMigrations(t *testing.T) fs.FS {
	t.Helper()
	const legacyName = "086_regional_authority.sql"
	source := os.DirFS(".")
	files, err := migrate.FindMigrations(source)
	require.NoError(t, err)
	legacy := make(fstest.MapFS, len(files))
	for _, name := range files {
		path := name
		if name == legacyName {
			path = "testdata/086_original_regional_authority.sql"
		}
		data, err := fs.ReadFile(source, path)
		require.NoError(t, err)
		legacy[name] = &fstest.MapFile{Data: data}
	}
	return legacy
}

func TestOfferingPriceTextUpgradeDB(t *testing.T) {
	ctx, conn := migrationTestDB(t, true)
	m := migrationTestMigrator(t, ctx, conn, os.DirFS("."))
	require.NoError(t, m.MigrateTo(ctx, 92))
	var id int64
	require.NoError(t, conn.QueryRow(ctx, `
		INSERT INTO vouchers (chain_id, address, name, symbol, decimals, voucher_uoa, voucher_value)
		VALUES (100, '0x' || repeat('1', 40), 'Upgrade', 'TSTU', 6, 'BTN', 2)
		RETURNING id`).Scan(&id))
	_, err := conn.Exec(ctx, `
		INSERT INTO offerings (voucher_id, seller_address, commodity_name, quantity, unit, price)
		VALUES ($1, '0x' || repeat('2', 40), 'Meal', 1, 'kg', 50)`, id)
	require.NoError(t, err)
	require.NoError(t, m.MigrateTo(ctx, 93))
	check := func(amount string, unitPrice *string) {
		t.Helper()
		var quantity string
		var price *string
		require.NoError(t, conn.QueryRow(ctx, `
			SELECT price::text, price_text FROM offerings WHERE voucher_id=$1`, id).Scan(&quantity, &price))
		require.Equal(t, amount, quantity)
		require.Equal(t, unitPrice, price)
	}
	check("50", nil)
	_, err = conn.Exec(ctx, "UPDATE vouchers SET voucher_value=4 WHERE id=$1", id)
	require.NoError(t, err)
	check("50", nil)
	_, err = conn.Exec(ctx, "UPDATE offerings SET price_text='100–200', price=NULL WHERE voucher_id=$1", id)
	require.NoError(t, err)
	_, err = conn.Exec(ctx, "UPDATE vouchers SET voucher_uoa='USD', voucher_value=3 WHERE id=$1", id)
	require.NoError(t, err)
	var text string
	require.NoError(t, conn.QueryRow(ctx, "SELECT price_text FROM offerings WHERE voucher_id=$1 AND price IS NULL", id).Scan(&text))
	require.Equal(t, "100–200", text)
	for _, bad := range []string{"", " ", "100\n200", "100\u2029200", strings.Repeat("x", 65)} {
		_, err = conn.Exec(ctx, "UPDATE offerings SET price_text=$1 WHERE voucher_id=$2", bad, id)
		require.Error(t, err)
	}
}
