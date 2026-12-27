// Database access for the PayPal settings (table paypal_settings, exactly one row).

package paypal

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/lasterror"
	"respawn/internal/secrets"
)

// Store encapsulates the SQL queries for the PayPal settings.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Load reads the settings and the last error and decrypts the client secret. If the secret
// cannot be decrypted (the key changed or APP_SECRET_KEY is missing), the settings are
// returned with an empty secret together with ErrSecretUnreadable: the caller logs it and
// goes on, so a changed key does not stop the whole app from starting.
func (s *Store) Load(ctx context.Context, box *secrets.Box) (Settings, lasterror.LastError, error) {
	var settings Settings
	var lastErrorMessage string
	var encryptedClientSecret string
	var lastErrorAt *time.Time
	err := s.db.QueryRow(ctx, `
		SELECT is_enabled, is_sandbox, client_id, client_secret_encrypted, last_error, last_error_at
		FROM paypal_settings WHERE id = 1`).Scan(&settings.IsEnabled, &settings.IsSandbox,
		&settings.ClientID, &encryptedClientSecret, &lastErrorMessage, &lastErrorAt)
	if err != nil {
		return Settings{}, lasterror.LastError{}, err
	}
	lastError := lasterror.FromColumns(lastErrorMessage, lastErrorAt)
	if settings.ClientSecret, err = box.DecryptOptional(encryptedClientSecret); err != nil {
		return settings, lastError, errors.Join(ErrSecretUnreadable, err)
	}
	return settings, lastError, nil
}

// Save writes the settings. With shouldReplaceClientSecret the secret is encrypted and
// replaced (an empty secret clears it); otherwise the stored ciphertext stays untouched.
// Without a key (nil box) a non-empty secret cannot be saved: secrets.ErrNoKey.
func (s *Store) Save(ctx context.Context, settings Settings, box *secrets.Box, shouldReplaceClientSecret bool) error {
	if !shouldReplaceClientSecret {
		_, err := s.db.Exec(ctx, `
			UPDATE paypal_settings SET is_enabled = $1, is_sandbox = $2, client_id = $3, updated_at = now()
			WHERE id = 1`, settings.IsEnabled, settings.IsSandbox, settings.ClientID)
		return err
	}
	encryptedClientSecret, err := box.EncryptOptional(settings.ClientSecret)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE paypal_settings SET is_enabled = $1, is_sandbox = $2, client_id = $3,
		       client_secret_encrypted = $4, updated_at = now()
		WHERE id = 1`, settings.IsEnabled, settings.IsSandbox, settings.ClientID, encryptedClientSecret)
	return err
}

// SaveLastError stores the last failure of a PayPal call; an empty message clears it.
func (s *Store) SaveLastError(ctx context.Context, lastError lasterror.LastError) error {
	_, err := s.db.Exec(ctx, `UPDATE paypal_settings SET last_error = $1, last_error_at = $2 WHERE id = 1`,
		lastError.Message, lastError.OccurredAtColumn())
	return err
}
