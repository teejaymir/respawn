// Database access for the mail server settings (table mail_settings, exactly one row).

package mail

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/lasterror"
	"respawn/internal/secrets"
)

// Store encapsulates the SQL queries for the mail server settings.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Load reads the settings and the last error and decrypts the password. If the password
// cannot be decrypted (the key changed or APP_SECRET_KEY is missing), the settings are
// returned with an empty password together with ErrSecretUnreadable: the caller logs it and
// goes on, so a changed key does not stop the whole app from starting.
func (s *Store) Load(ctx context.Context, box *secrets.Box) (Settings, lasterror.LastError, error) {
	var settings Settings
	var lastErrorMessage string
	var encryptedPassword string
	var lastErrorAt *time.Time
	err := s.db.QueryRow(ctx, `
		SELECT is_enabled, host, port, encryption, username, password_encrypted, from_address,
		       from_name, reply_to_address, requires_registration_confirmation, last_error, last_error_at
		FROM mail_settings WHERE id = 1`).Scan(&settings.IsEnabled, &settings.Host, &settings.Port,
		&settings.Encryption, &settings.Username, &encryptedPassword, &settings.FromAddress,
		&settings.FromName, &settings.ReplyToAddress, &settings.RequiresRegistrationConfirmation,
		&lastErrorMessage, &lastErrorAt)
	if err != nil {
		return Settings{}, lasterror.LastError{}, err
	}
	lastError := lasterror.FromColumns(lastErrorMessage, lastErrorAt)
	if settings.Password, err = box.DecryptOptional(encryptedPassword); err != nil {
		return settings, lastError, errors.Join(ErrSecretUnreadable, err)
	}
	return settings, lastError, nil
}

// Save writes the settings. With shouldReplacePassword the password is encrypted and
// replaced (an empty password clears it); otherwise the stored ciphertext stays untouched.
// Without a key (nil box) a non-empty password cannot be saved: secrets.ErrNoKey.
func (s *Store) Save(ctx context.Context, settings Settings, box *secrets.Box, shouldReplacePassword bool) error {
	if !shouldReplacePassword {
		_, err := s.db.Exec(ctx, `
			UPDATE mail_settings SET is_enabled = $1, host = $2, port = $3, encryption = $4,
			       username = $5, from_address = $6, from_name = $7, reply_to_address = $8,
			       requires_registration_confirmation = $9, updated_at = now()
			WHERE id = 1`, settings.IsEnabled, settings.Host, settings.Port, settings.Encryption,
			settings.Username, settings.FromAddress, settings.FromName, settings.ReplyToAddress,
			settings.RequiresRegistrationConfirmation)
		return err
	}
	encryptedPassword, err := box.EncryptOptional(settings.Password)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		UPDATE mail_settings SET is_enabled = $1, host = $2, port = $3, encryption = $4,
		       username = $5, password_encrypted = $6, from_address = $7, from_name = $8,
		       reply_to_address = $9, requires_registration_confirmation = $10, updated_at = now()
		WHERE id = 1`, settings.IsEnabled, settings.Host, settings.Port, settings.Encryption,
		settings.Username, encryptedPassword, settings.FromAddress, settings.FromName,
		settings.ReplyToAddress, settings.RequiresRegistrationConfirmation)
	return err
}

// SaveLastError stores the last failure of sending; an empty message clears it.
func (s *Store) SaveLastError(ctx context.Context, lastError lasterror.LastError) error {
	_, err := s.db.Exec(ctx, `UPDATE mail_settings SET last_error = $1, last_error_at = $2 WHERE id = 1`,
		lastError.Message, lastError.OccurredAtColumn())
	return err
}
