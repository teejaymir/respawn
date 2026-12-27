// Preferences: how each member wants to be notified, one switch per topic and channel
// (table notification_preferences). Only explicit choices are stored; a missing row means the
// default of the cell (IsEnabledByDefault), so a new member, topic or channel starts out with
// the default until the member says otherwise.

package notifications

import (
	"context"

	"github.com/jackc/pgx/v5"

	"respawn/internal/auth"
)

// LoadPreferences returns the switches of one member for the page "Mein Konto" (internal/account).
func (s *Service) LoadPreferences(ctx context.Context, userID int64) (Preferences, error) {
	return s.store.loadPreferences(ctx, userID)
}

// SavePreferences stores the choices of a member, all or none. The caller has checked that the account may switch the
// cells (IsCellOffered), which only it knows. ErrUnknownPreference if one of them has no cell (the form sends fixed
// names, but input is input); auth.ErrNotFound if the account is gone.
//
// The account is locked first: deleting it takes the account and then, through the cascade, its switches. The other
// way round – hold the switch that is changed, then wait for the account because a new row points to it – both would
// block each other.
func (s *Service) SavePreferences(ctx context.Context, userID int64, choices Preferences) error {
	for choice := range choices {
		if !HasCell(choice.Topic, choice.Channel) {
			return ErrUnknownPreference
		}
	}
	return pgx.BeginFunc(ctx, s.store.db, func(tx pgx.Tx) error {
		isExisting, err := auth.LockUsersInTx(ctx, tx, []int64{userID})
		if err != nil {
			return err
		}
		if !isExisting[userID] {
			return auth.ErrNotFound
		}
		return savePreferencesInTx(ctx, tx, userID, choices)
	})
}
