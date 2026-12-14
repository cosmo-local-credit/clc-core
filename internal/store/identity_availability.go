package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// IdentityAvailability reports whether another account or pool claims the name.
func (pg *Pg) IdentityAvailability(ctx context.Context, tx pgx.Tx, username string, owner *string) (bool, error) {
	var taken bool
	err := tx.QueryRow(ctx, pg.queries.IdentityAvailability, username, owner).Scan(&taken)
	return taken, err
}
