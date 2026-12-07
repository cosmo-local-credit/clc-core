package store

import (
	"strings"
	"testing"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/knadh/goyesql/v2"
	"github.com/stretchr/testify/require"
)

func TestVoucherHolderBalancePaginationDB(t *testing.T) {
	_, tx, cleanup := newCatalogSearchTestPg(t)
	defer cleanup()
	ctx := t.Context()
	queries, err := goyesql.ParseFile("../../federated_queries.sql")
	require.NoError(t, err)
	query := queries["list-voucher-holder-balances"]
	require.NotNil(t, query, "the named holder query must be wired to the indexer")

	const token = "0x1000000000000000000000000000000000000001"
	const alpha = "0x00000000000000000000000000000000000000aa"
	const bravo = "0x00000000000000000000000000000000000000bb"
	const charlie = "0x00000000000000000000000000000000000000cc"
	const dust = "0x00000000000000000000000000000000000000dd"
	const zero = "0x0000000000000000000000000000000000000000"

	_, err = tx.Exec(ctx, `
		CREATE TEMP TABLE tx(id BIGINT PRIMARY KEY, success BOOLEAN) ON COMMIT DROP;
		CREATE TEMP TABLE token_transfer(id BIGINT PRIMARY KEY, tx_id BIGINT, contract_address TEXT,
			transfer_value NUMERIC, sender_address TEXT, recipient_address TEXT) ON COMMIT DROP;
		CREATE INDEX voucher_holder_transfer_contract_idx ON token_transfer(contract_address, tx_id);
		INSERT INTO tx VALUES (1, true), (2, false);
		INSERT INTO token_transfer VALUES
			(1, 1, '`+token+`', 184467440737095516170, '`+zero+`', '`+alpha+`'),
			(2, 1, '`+token+`', 11, '`+zero+`', '`+bravo+`'),
			(3, 1, '`+token+`', 10, '`+zero+`', '`+charlie+`'),
			(4, 1, '`+token+`', 1, '`+bravo+`', '`+zero+`'),
			(5, 1, '`+token+`', 4, '`+alpha+`', '`+strings.Replace(strings.ToUpper(alpha), "0X", "0x", 1)+`'),
			(6, 1, '`+token+`', 1, '`+zero+`', '`+dust+`'),
			(7, 2, '`+token+`', 100, '`+alpha+`', '`+dust+`');
		INSERT INTO token_transfer
			SELECT n + 100, 1, '0x' || lpad(to_hex(n),40,'0'), 10, '`+zero+`', '`+dust+`'
			FROM generate_series(2, 20001) n;
		ANALYZE token_transfer;
	`)
	require.NoError(t, err)
	type balance struct {
		Address    string
		BalanceRaw string
		Snapshot   int64
	}
	read := func(snapshot *int64, afterBalance *string, afterAddress string, limit int) []balance {
		t.Helper()
		var rows []balance
		require.NoError(t, pgxscan.Select(ctx, tx, &rows, query.Query, token, snapshot, afterBalance, afterAddress, limit))
		return rows
	}
	first := read(nil, nil, "", 2)
	require.Equal(t, []balance{
		{Address: alpha, BalanceRaw: "184467440737095516170", Snapshot: 6},
		{Address: bravo, BalanceRaw: "10", Snapshot: 6},
	}, first)

	// A later transfer with an already indexed transaction ID must not affect
	// the original cursor chain. A fresh read still sees the changed balances.
	_, err = tx.Exec(ctx, `INSERT INTO token_transfer VALUES (50000, 1, $1, 10, $2, $3)`, token, charlie, alpha)
	require.NoError(t, err)
	last := first[1]
	require.Equal(t, []balance{
		{Address: charlie, BalanceRaw: "10", Snapshot: 6},
		{Address: dust, BalanceRaw: "1", Snapshot: 6},
	}, read(&last.Snapshot, &last.BalanceRaw, last.Address, 20))
	require.Equal(t, []balance{
		{Address: alpha, BalanceRaw: "184467440737095516180", Snapshot: 50000},
		{Address: bravo, BalanceRaw: "10", Snapshot: 50000},
		{Address: dust, BalanceRaw: "1", Snapshot: 50000},
	}, read(nil, nil, "", 20))

	var plan []string
	require.NoError(t, pgxscan.Select(ctx, tx, &plan, "EXPLAIN (COSTS OFF) "+query.Query, token, nil, nil, "", 21))
	require.Contains(t, strings.Join(plan, "\n"), "voucher_holder_transfer_contract_idx")

	hasBalance := queries["voucher-holder-has-balance"]
	require.NotNil(t, hasBalance)
	for holder, want := range map[string]bool{strings.ToUpper(alpha): true, charlie: false, dust: true} {
		var positive bool
		require.NoError(t, tx.QueryRow(ctx, hasBalance.Query, token, holder).Scan(&positive))
		require.Equal(t, want, positive, holder)
	}
	require.NoError(t, pgxscan.Select(ctx, tx, &plan, "EXPLAIN (COSTS OFF) "+hasBalance.Query, token, alpha))
	require.Contains(t, strings.Join(plan, "\n"), "voucher_holder_transfer_contract_idx")
}
