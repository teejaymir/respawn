// Sample data of the check-in desk (Verwaltung → Check-in): LAN cards for some test accounts, a few
// people of the test party who have already arrived and internal notes of the orga on two of them.

package sampledata

import (
	"context"
	"fmt"

	"respawn/internal/auth"
	"respawn/internal/events"
)

// sampleLANCards returns the card numbers by email address – decimal, as most RFID readers type
// them. teilnehmer13 is not registered for the test party, so scanning their card shows how the
// desk registers somebody on site.
func sampleLANCards() map[string]string {
	cardNumbers := map[string]string{}
	for i, mailbox := range []string{"orga01", "orga02", "teilnehmer01", "teilnehmer02", "teilnehmer03",
		"teilnehmer09", "teilnehmer13"} {
		cardNumbers[sampleEmail(mailbox)] = fmt.Sprintf("%010d", 4100001+i)
	}
	return cardNumbers
}

// sampleInternalNotes returns the orga's notes by mailbox: teilnehmer03 (the panel a scan of their
// LAN card opens) and teilnehmer13 (not registered, so the read-only panel shows a note too).
func sampleInternalNotes() map[string]string {
	return map[string]string{
		"teilnehmer03": "Nussallergie – beim Catering nachfragen.\nSitzt neben der Technik (abgesprochen).",
		"teilnehmer13": "Bezahlt bar am Einlass.",
	}
}

// createSampleInternalNotes stores the sample notes through the store.
func createSampleInternalNotes(ctx context.Context, authStore *auth.Store, userIDsByEmail map[string]int64) error {
	for mailbox, note := range sampleInternalNotes() {
		if err := authStore.SetInternalNote(ctx, userIDsByEmail[sampleEmail(mailbox)], note); err != nil {
			return fmt.Errorf("sample internal note %s: %w", mailbox, err)
		}
	}
	return nil
}

// sampleCheckedInMailboxes are the accounts of the test party that are checked in already.
func sampleCheckedInMailboxes() []string {
	return []string{"orga01", "orga02", "teilnehmer01", "teilnehmer04"}
}

// createSampleCheckIns checks the sample accounts in through the store, with orga01 at the desk.
func createSampleCheckIns(ctx context.Context, eventStore *events.Store, eventID int64, userIDsByEmail map[string]int64) error {
	deskUserID := userIDsByEmail[sampleEmail("orga01")]
	for _, mailbox := range sampleCheckedInMailboxes() {
		if _, err := eventStore.CheckIn(ctx, eventID, userIDsByEmail[sampleEmail(mailbox)], deskUserID, false); err != nil {
			return fmt.Errorf("beispiel-check-in %s: %w", mailbox, err)
		}
	}
	return nil
}
