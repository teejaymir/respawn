// Database access: the chosen theme, one row of site_settings.

package theme

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/site"
)

// keyActiveTheme is the chosen theme in site_settings; a missing row means the built-in look.
const keyActiveTheme = "theme.active"

// Store reads and saves the chosen theme.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// LoadActiveTheme returns the name of the chosen theme; "" is the built-in look.
func (s *Store) LoadActiveTheme(ctx context.Context) (string, error) {
	var storedName string
	err := s.db.QueryRow(ctx, `SELECT value FROM site_settings WHERE key = $1`, keyActiveTheme).Scan(&storedName)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return storedName, err
}

// SaveActiveTheme saves the name of the chosen theme; "" is the built-in look.
func (s *Store) SaveActiveTheme(ctx context.Context, themeName string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return site.SaveSettingInTx(ctx, tx, keyActiveTheme, themeName) })
}
