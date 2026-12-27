// Database access for site_settings, a table of key/value pairs.

package site

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store encapsulates all SQL queries for the settings.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// LoadAll returns all stored settings by key, also those of other areas.
func (s *Store) LoadAll(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.Query(ctx, `SELECT key, value FROM site_settings`)
	if err != nil {
		return nil, err
	}
	storedValues := map[string]string{}
	var key, value string
	_, err = pgx.ForEachRow(rows, []any{&key, &value}, func() error {
		storedValues[key] = value
		return nil
	})
	return storedValues, err
}

// StorePublicURL writes the public address straight to the database, for the sample data,
// which runs before Load. It must come from NormalizePublicURL ("" = not set); the running
// app uses Settings.SetPublicURL instead, which also updates the memory.
func StorePublicURL(ctx context.Context, db *pgxpool.Pool, publicURL string) error {
	if normalized, err := NormalizePublicURL(publicURL); err != nil || normalized != publicURL {
		return errors.New("public address not normalized")
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		return SaveSettingInTx(ctx, tx, keyPublicURL, publicURL)
	})
}

// SaveSettingInTx writes a setting inside the caller's transaction; an empty
// value deletes it. Also used by areas that keep their own keys in
// site_settings (team photo, active theme; see the package comment).
func SaveSettingInTx(ctx context.Context, tx pgx.Tx, key, value string) error {
	if value == "" {
		_, err := tx.Exec(ctx, `DELETE FROM site_settings WHERE key = $1`, key)
		return err
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO site_settings (key, value, updated_at) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at`,
		key, value, time.Now())
	return err
}
