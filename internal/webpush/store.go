// Database access of the package: the settings row (push_settings) and the devices of the
// members (push_subscriptions).

package webpush

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
	"respawn/internal/lasterror"
	"respawn/internal/secrets"
)

// Store encapsulates the SQL queries of the package.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Settings ----------

// LoadSettings reads the settings and the last error and decrypts the private key. If the key
// cannot be decrypted (APP_SECRET_KEY changed or missing), the settings are returned without
// the private key together with ErrSecretUnreadable: the caller logs it and goes on, so a
// changed key does not stop the whole app from starting.
func (s *Store) LoadSettings(ctx context.Context, box *secrets.Box) (Settings, lasterror.LastError, error) {
	var settings Settings
	var encryptedPrivateKey, lastErrorMessage string
	var lastErrorAt *time.Time
	err := s.db.QueryRow(ctx, `
		SELECT is_enabled, contact, public_key, private_key_encrypted, last_error, last_error_at
		FROM push_settings WHERE id = 1`).Scan(&settings.IsEnabled, &settings.Contact, &settings.PublicKey,
		&encryptedPrivateKey, &lastErrorMessage, &lastErrorAt)
	if err != nil {
		return Settings{}, lasterror.LastError{}, err
	}
	lastError := lasterror.FromColumns(lastErrorMessage, lastErrorAt)
	if settings.PrivateKey, err = box.DecryptOptional(encryptedPrivateKey); err != nil {
		return settings, lastError, errors.Join(ErrSecretUnreadable, err)
	}
	return settings, lastError, nil
}

// SaveSettings writes the switch and the contact; the keys stay as they are.
func (s *Store) SaveSettings(ctx context.Context, isEnabled bool, contact string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE push_settings SET is_enabled = $1, contact = $2, updated_at = now() WHERE id = 1`,
		isEnabled, contact)
	return err
}

// ReplaceKeys writes the switch, the contact and a new key pair (the private key already
// encrypted) and deletes every device in the same transaction: a subscription only works with
// the public key it was made for, so after new keys the old devices could not be sent to – and
// the table must never show devices that do not work.
func (s *Store) ReplaceKeys(ctx context.Context, isEnabled bool, contact, publicKey, encryptedPrivateKey string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE push_settings SET is_enabled = $1, contact = $2, public_key = $3,
			       private_key_encrypted = $4, updated_at = now() WHERE id = 1`,
			isEnabled, contact, publicKey, encryptedPrivateKey); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM push_subscriptions`)
		return err
	})
}

// SaveLastError stores the last failure of sending; an empty message clears it.
func (s *Store) SaveLastError(ctx context.Context, lastError lasterror.LastError) error {
	_, err := s.db.Exec(ctx, `UPDATE push_settings SET last_error = $1, last_error_at = $2 WHERE id = 1`,
		lastError.Message, lastError.OccurredAtColumn())
	return err
}

// ---------- Devices ----------

// validSessionCondition limits a query on push_subscriptions to devices whose login is still valid (the same
// rule as in auth.Store.UserForSession). An expired session stays in the table until somebody logs in the next time;
// until then its devices must neither get messages nor be listed or counted. Removing a device needs no valid session.
const validSessionCondition = `EXISTS (SELECT 1 FROM sessions
	WHERE sessions.token_hash = push_subscriptions.session_token_hash AND sessions.expires_at > now())`

// subscriptionColumns is the column list every query of devices selects, in the order scanSubscription reads.
const subscriptionColumns = `id, user_id, session_token_hash, endpoint, p256dh, auth, device_label, created_at, last_success_at`

// scanSubscription reads one row selected with subscriptionColumns.
func scanSubscription(row pgx.Row) (Subscription, error) {
	var subscription Subscription
	err := row.Scan(&subscription.ID, &subscription.UserID, &subscription.SessionTokenHash, &subscription.Endpoint,
		&subscription.PublicKey, &subscription.AuthSecret, &subscription.DeviceLabel, &subscription.CreatedAt,
		&subscription.LastSuccessAt)
	return subscription, err
}

// AddSubscription stores a device of the account, bound to the login (sessionTokenHash) it
// was made with, and returns it. At most MaxDevicesPerAccount devices with a valid login per account –
// counted and written in one transaction under a lock on the account row, so two requests at once cannot
// both slip past the limit (ErrTooManyDevices). The endpoint is unique: an endpoint that exists
// already (the same browser registers again, perhaps after a new login or for another account)
// is updated and moved to this account and login – only the browser itself knows its endpoint.
// ErrNotFound if the account or the login does not exist any more.
func (s *Store) AddSubscription(ctx context.Context, userID int64, sessionTokenHash string, device NewSubscription) (Subscription, error) {
	var subscription Subscription
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// 1. Lock the account, so the count below stays true until the commit
		var lockedUserID int64
		err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID).Scan(&lockedUserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}

		// 2. The limit; this device itself does not count if it is registered already
		var deviceCount int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM push_subscriptions WHERE user_id = $1 AND endpoint <> $2 AND `+validSessionCondition,
			userID, device.Endpoint).Scan(&deviceCount); err != nil {
			return err
		}
		if deviceCount >= MaxDevicesPerAccount {
			return ErrTooManyDevices
		}

		// 3. Insert or update
		subscription, err = scanSubscription(tx.QueryRow(ctx, `
			INSERT INTO push_subscriptions (user_id, session_token_hash, endpoint, p256dh, auth, device_label)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (endpoint) DO UPDATE SET user_id = EXCLUDED.user_id,
			       session_token_hash = EXCLUDED.session_token_hash, p256dh = EXCLUDED.p256dh,
			       auth = EXCLUDED.auth, device_label = EXCLUDED.device_label
			RETURNING `+subscriptionColumns,
			userID, sessionTokenHash, device.Endpoint, device.PublicKey, device.AuthSecret, device.DeviceLabel))
		if database.IsForeignKeyViolation(err) {
			// The account is locked, so this is the session: it ended since the request began
			return fmt.Errorf("%w: the login has ended", ErrNotFound)
		}
		return err
	})
	if err != nil {
		return Subscription{}, err
	}
	return subscription, nil
}

// ListSubscriptions returns the devices of one account whose login is still valid, oldest first.
func (s *Store) ListSubscriptions(ctx context.Context, userID int64) ([]Subscription, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+subscriptionColumns+` FROM push_subscriptions
		WHERE user_id = $1 AND `+validSessionCondition+` ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var subscriptions []Subscription
	for rows.Next() {
		subscription, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		subscriptions = append(subscriptions, subscription)
	}
	return subscriptions, rows.Err()
}

// DeleteSubscription removes a device of the account; ErrNotFound if there is no such device
// of this account (another account's device is not found either – the account is part of the
// condition, so nobody can remove somebody else's device by guessing an ID).
func (s *Store) DeleteSubscription(ctx context.Context, userID, subscriptionID int64) error {
	result, err := s.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = $1 AND user_id = $2`,
		subscriptionID, userID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// deleteSubscriptionByID removes a device the push service reported as gone.
func (s *Store) deleteSubscriptionByID(ctx context.Context, subscriptionID int64) error {
	_, err := s.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = $1`, subscriptionID)
	return err
}

// markSuccess records that a message reached the push service of a device.
func (s *Store) markSuccess(ctx context.Context, subscriptionID int64, at time.Time) error {
	_, err := s.db.Exec(ctx, `UPDATE push_subscriptions SET last_success_at = $2 WHERE id = $1`, subscriptionID, at)
	return err
}

// FilterUsersWithSubscription returns which of the accounts have at least one device with a valid login – one
// query for many accounts, so the core can skip queueing for everybody else.
func (s *Store) FilterUsersWithSubscription(ctx context.Context, userIDs []int64) (map[int64]bool, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT user_id FROM push_subscriptions WHERE user_id = ANY($1) AND `+validSessionCondition, userIDs)
	if err != nil {
		return nil, err
	}
	hasSubscription := map[int64]bool{}
	var userID int64
	_, err = pgx.ForEachRow(rows, []any{&userID}, func() error {
		hasSubscription[userID] = true
		return nil
	})
	return hasSubscription, err
}

// CountSubscriptions returns the number of devices with a valid login of all accounts (Admin → Web-Push).
func (s *Store) CountSubscriptions(ctx context.Context) (int, error) {
	var deviceCount int
	err := s.db.QueryRow(ctx, `SELECT count(*) FROM push_subscriptions WHERE `+validSessionCondition).Scan(&deviceCount)
	return deviceCount, err
}
