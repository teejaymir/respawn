// Database access: the key that signs the marks of known devices.

package auth

import (
	"context"
	"crypto/rand"
	"fmt"
)

// knownDeviceKeyLength is the length of the key in bytes (CHECK in the migration).
const knownDeviceKeyLength = 32

// LoadKnownDeviceKey returns the key that signs the marks of known devices (internal/account) and creates it if there is none yet.
// Two apps that start on the same database at once get the same key: the second one waits for the first and then reads its row.
func (s *Store) LoadKnownDeviceKey(ctx context.Context) ([]byte, error) {
	key := make([]byte, knownDeviceKeyLength)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("creating the known device key: %w", err)
	}
	if _, err := s.db.Exec(ctx, `INSERT INTO known_device_key (key) VALUES ($1) ON CONFLICT (id) DO NOTHING`, key); err != nil {
		return nil, fmt.Errorf("storing the known device key: %w", err)
	}
	if err := s.db.QueryRow(ctx, `SELECT key FROM known_device_key WHERE id = 1`).Scan(&key); err != nil {
		return nil, fmt.Errorf("loading the known device key: %w", err)
	}
	return key, nil
}
