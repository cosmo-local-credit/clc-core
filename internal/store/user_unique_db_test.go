package store

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOptionalSharedContacts(t *testing.T) {
	pg, tx, cleanup := newMarketTestPg(t)
	defer cleanup()
	ctx := context.Background()
	for _, letter := range []string{"c", "d"} {
		addr := "0x" + strings.Repeat(letter, 40)
		user, err := pg.InsertUser(ctx, tx, User{EthereumAddress: addr, Name: "Shared", Role: "USER", Status: "APPROVED"})
		require.NoError(t, err)
		require.Empty(t, user.Email)
		user, err = pg.UpdateUserProfile(ctx, tx, UserProfileUpdate{Address: addr, Name: "Shared", Email: "shared@example.test", Phone: "+254700111222", Country: "KE"})
		require.NoError(t, err)
		require.Equal(t, "shared@example.test", user.Email)
		require.Equal(t, "+254700111222", user.Phone)
	}
	addr := "0x" + strings.Repeat("d", 40)
	_, err := pg.UpdateUserProfile(ctx, tx, UserProfileUpdate{Address: addr, Name: "Shared", Country: "KE"})
	require.NoError(t, err)
	var cleared bool
	require.NoError(t, tx.QueryRow(ctx, "SELECT email IS NULL AND phone IS NULL FROM users WHERE blockchain_address=$1", addr).Scan(&cleared))
	require.True(t, cleared)
}
