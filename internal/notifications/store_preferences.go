// Database access of the switches of the members (table notification_preferences).

package notifications

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// loadPreferences returns the stored switches of one member (the account page).
func (s *Store) loadPreferences(ctx context.Context, userID int64) (Preferences, error) {
	rows, err := s.db.Query(ctx, `
		SELECT topic, channel, is_enabled FROM notification_preferences WHERE user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	preferences := Preferences{}
	var preference Preference
	var isEnabled bool
	_, err = pgx.ForEachRow(rows, []any{&preference.Topic, &preference.Channel, &isEnabled}, func() error {
		preferences[preference] = isEnabled
		return nil
	})
	return preferences, err
}

// listEnabledUsers is the function of the same name outside a transaction.
func (s *Store) listEnabledUsers(ctx context.Context, topic, channel string, userIDs []int64) (map[int64]bool, error) {
	return listEnabledUsers(ctx, s.db, topic, channel, userIDs)
}

// listEnabledUsers returns for each of the given members whether they want notifications of topic on channel – every
// requested ID is in the result, a member without a stored choice with the default of the cell. One query for many
// members (all members of a tournament). db is the pool or the transaction of the caller.
func listEnabledUsers(ctx context.Context, db database.Querier, topic, channel string, userIDs []int64) (map[int64]bool, error) {
	isEnabledByUserID := make(map[int64]bool, len(userIDs))
	for _, userID := range userIDs {
		isEnabledByUserID[userID] = IsEnabledByDefault(topic, channel)
	}
	rows, err := db.Query(ctx, `
		SELECT user_id, is_enabled FROM notification_preferences
		WHERE topic = $1 AND channel = $2 AND user_id = ANY($3)`, topic, channel, userIDs)
	if err != nil {
		return nil, err
	}
	var userID int64
	var isEnabled bool
	_, err = pgx.ForEachRow(rows, []any{&userID, &isEnabled}, func() error {
		isEnabledByUserID[userID] = isEnabled
		return nil
	})
	if err != nil {
		return nil, err
	}
	return isEnabledByUserID, nil
}

// isEnabled reports whether one member wants notifications of topic on channel.
func (s *Store) isEnabled(ctx context.Context, userID int64, topic, channel string) (bool, error) {
	isEnabledByUserID, err := s.listEnabledUsers(ctx, topic, channel, []int64{userID})
	if err != nil {
		return false, err
	}
	return isEnabledByUserID[userID], nil
}

// savePreferencesInTx stores all choices in one statement; the transaction holds the account (Service.SavePreferences).
// The rows are written by topic and channel, so two tabs saving at once do not block each other.
func savePreferencesInTx(ctx context.Context, tx pgx.Tx, userID int64, choices Preferences) error {
	cells := slices.SortedFunc(maps.Keys(choices), func(first, second Preference) int {
		return cmp.Or(cmp.Compare(first.Topic, second.Topic), cmp.Compare(first.Channel, second.Channel))
	})
	topics, channels, areEnabled := make([]string, len(cells)), make([]string, len(cells)), make([]bool, len(cells))
	for i, cell := range cells {
		topics[i], channels[i], areEnabled[i] = cell.Topic, cell.Channel, choices[cell]
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO notification_preferences (user_id, topic, channel, is_enabled)
		SELECT $1, choice.topic, choice.channel, choice.is_enabled
		FROM unnest($2::text[], $3::text[], $4::boolean[]) WITH ORDINALITY AS choice (topic, channel, is_enabled, position)
		ORDER BY choice.position
		ON CONFLICT (user_id, topic, channel) DO UPDATE SET is_enabled = EXCLUDED.is_enabled, updated_at = now()`,
		userID, topics, channels, areEnabled)
	return err
}
