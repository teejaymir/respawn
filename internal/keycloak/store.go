// Database access for the Keycloak settings (table keycloak_settings, exactly one row).

package keycloak

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/secrets"
)

// Store encapsulates the SQL queries for the Keycloak settings.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Load reads the settings and decrypts the client secret. If the secret cannot be
// decrypted (the key changed or APP_SECRET_KEY is missing), the settings are returned
// with an empty secret together with ErrSecretUnreadable: the caller logs it and goes
// on, so a changed key does not stop the whole app from starting.
func (s *Store) Load(ctx context.Context, box *secrets.Box) (Settings, error) {
	var settings Settings
	var encryptedSecret string
	err := s.db.QueryRow(ctx, `
		SELECT is_enabled, issuer_url, internal_url, client_id, client_secret_encrypted,
		       allows_new_users, keeps_local_passwords, is_account_sync_enabled, group_parent_name,
		       group_parent_id
		FROM keycloak_settings WHERE id = 1`).Scan(&settings.IsEnabled, &settings.IssuerURL,
		&settings.InternalURL, &settings.ClientID, &encryptedSecret, &settings.AllowsNewUsers,
		&settings.KeepsLocalPasswords, &settings.IsAccountSyncEnabled, &settings.GroupParentName,
		&settings.GroupParentID)
	if err != nil {
		return Settings{}, err
	}
	if settings.ClientSecret, err = box.DecryptOptional(encryptedSecret); err != nil {
		return settings, errors.Join(ErrSecretUnreadable, err)
	}
	return settings, nil
}

// Save writes the settings. With shouldReplaceSecret the client secret is encrypted and
// replaced (an empty secret clears it); otherwise the stored ciphertext stays untouched.
// Without a key (nil box) a non-empty secret cannot be saved: secrets.ErrNoKey.
func (s *Store) Save(ctx context.Context, settings Settings, box *secrets.Box, shouldReplaceSecret bool) error {
	if !shouldReplaceSecret {
		_, err := s.db.Exec(ctx, `
			UPDATE keycloak_settings SET is_enabled = $1, issuer_url = $2, internal_url = $3,
			       client_id = $4, allows_new_users = $5, keeps_local_passwords = $6,
			       is_account_sync_enabled = $7, group_parent_name = $8, updated_at = now()
			WHERE id = 1`, settings.IsEnabled, settings.IssuerURL, settings.InternalURL,
			settings.ClientID, settings.AllowsNewUsers, settings.KeepsLocalPasswords,
			settings.IsAccountSyncEnabled, settings.GroupParentName)
		return err
	}
	encryptedSecret, err := box.EncryptOptional(settings.ClientSecret)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE keycloak_settings SET is_enabled = $1, issuer_url = $2, internal_url = $3,
		       client_id = $4, client_secret_encrypted = $5, allows_new_users = $6,
		       keeps_local_passwords = $7, is_account_sync_enabled = $8, group_parent_name = $9,
		       updated_at = now()
		WHERE id = 1`, settings.IsEnabled, settings.IssuerURL, settings.InternalURL,
		settings.ClientID, encryptedSecret, settings.AllowsNewUsers, settings.KeepsLocalPasswords,
		settings.IsAccountSyncEnabled, settings.GroupParentName)
	return err
}

// SaveGroupParentID stores the Keycloak ID of the parent group; Save never touches it.
func (s *Store) SaveGroupParentID(ctx context.Context, groupParentID string) error {
	_, err := s.db.Exec(ctx, `UPDATE keycloak_settings SET group_parent_id = $1, updated_at = now() WHERE id = 1`,
		groupParentID)
	return err
}
