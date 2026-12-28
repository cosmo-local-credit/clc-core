package migrations

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPoolTermsHistoryDB(t *testing.T) {
	ctx, conn := migrationTestDB(t, true)
	migrator := migrationTestMigrator(t, ctx, conn, os.DirFS("."))
	require.NoError(t, migrator.MigrateTo(ctx, 94))
	var id int
	const original = "We accept rice and transport vouchers."
	const v1 = "https://docs.cosmolocal.credit/governance/pool-terms/v1/"
	require.NoError(t, conn.QueryRow(ctx, `INSERT INTO pools (chain_id, address, terms)
        VALUES (100, '0x1111111111111111111111111111111111111111', $1) RETURNING id`, original).Scan(&id))
	require.NoError(t, migrator.Migrate(ctx))

	change := func(terms any) {
		t.Helper()
		_, err := conn.Exec(ctx, `UPDATE pools SET terms = $1 WHERE id = $2`, terms, id)
		require.NoError(t, err)
	}
	// The migration leaves the published terms untouched. Only an actual
	// replacement should be archived, including explicit removal and nil.
	var initial string
	require.NoError(t, conn.QueryRow(ctx, "SELECT terms FROM pools WHERE id = $1", id).Scan(&initial))
	require.Equal(t, original, initial)
	_, err := conn.Exec(ctx, "UPDATE pools SET description = 'Updated description' WHERE id = $1", id)
	require.NoError(t, err)
	change(original)
	change(v1)
	change(v1)
	change(nil)
	change("https://example.org/terms")
	_, err = conn.Exec(ctx, "BEGIN")
	require.NoError(t, err)
	change("withdrawn edit")
	_, err = conn.Exec(ctx, "ROLLBACK")
	require.NoError(t, err)

	var previous []string
	var current string
	require.NoError(t, conn.QueryRow(ctx, `SELECT terms, ARRAY(
        SELECT coalesce(h.terms, '<NULL>') FROM pool_terms_history h WHERE h.pool_id = v.id ORDER BY h.id
    ) FROM pools v WHERE v.id = $1`, id).Scan(&current, &previous))
	require.Equal(t, []string{original, v1, "<NULL>"}, previous)
	require.Equal(t, "https://example.org/terms", current)
}
