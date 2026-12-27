// Sample events of the dev system: a weekend in three weeks, for which the
// orga and some of the participants are already registered (the other
// participant accounts can try registering themselves), a later one and one only for the orga.

package sampledata

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/attendance"
	"respawn/internal/events"
)

// Names of the sample events.
const (
	sampleEventName       = "Respawn Testparty"
	sampleWinterEventName = "Respawn Winter-LAN"
	sampleOrgaEventName   = "Orgalan"
)

// Registrations for the test party: all orga accounts with status "Orga", then
// teilnehmer01 … teilnehmer08 "bezahlt" and teilnehmer09 … teilnehmer12
// "angemeldet"; the other participant accounts are not registered.
const (
	sampleEventPaidParticipants      = 8
	sampleEventAttendingParticipants = 12
)

// sampleAttendance is a registration for a sample event.
type sampleAttendance struct {
	Email  string
	Status string
}

// sampleEventPeriod returns a period from Friday 18:00 to Sunday
// 14:00 (local time): on the weekend that is at the earliest weeksAhead weeks after
// the next Friday (2 = a good two to three weeks).
func sampleEventPeriod(now time.Time, location *time.Location, weeksAhead int) (start, end time.Time) {
	localNow := now.In(location)
	daysUntilFriday := (int(time.Friday) - int(localNow.Weekday()) + 7) % 7
	fridayDay := localNow.Day() + daysUntilFriday + 7*weeksAhead
	start = time.Date(localNow.Year(), localNow.Month(), fridayDay, 18, 0, 0, 0, location)
	end = time.Date(localNow.Year(), localNow.Month(), fridayDay+2, 14, 0, 0, 0, location)
	return start, end
}

// sampleEventAttendees returns the registrations for the test party, including status.
func sampleEventAttendees() []sampleAttendance {
	var attendances []sampleAttendance
	for i := range orgaPeople {
		attendances = append(attendances, sampleAttendance{sampleEmail(fmt.Sprintf("orga%02d", i+1)), attendance.StatusOrga})
	}
	for i := range sampleEventAttendingParticipants {
		status := attendance.StatusRegistered
		if i < sampleEventPaidParticipants {
			status = attendance.StatusPaid
		}
		attendances = append(attendances, sampleAttendance{sampleEmail(fmt.Sprintf("teilnehmer%02d", i+1)), status})
	}
	return attendances
}

// createSampleEvents creates the sample events:
//   - test party in a good two to three weeks (30 seats, from 18, entry fee 25,00 €,
//     registration open since one week, seat selection since three days) with the registrations
//     from sampleEventAttendees, the seats from sampleSeatsOfTestParty and a few check-ins, in the
//     sample location with the seating plan "Halle" and the team planning from
//     sampleTeamPlanFor (the orga must already be registered for it); 10 tokens
//     per person, orga may take part in tournaments, tournaments from
//     sampleTournamentSetupFor
//   - winter LAN in a good ten weeks (60 seats, from 16, free entry), whose registration only
//     opens in two weeks – without registrations, in the sample location without seating plan
//   - "Orgalan" in a good six weeks (20 seats, from 18, free entry), restricted to the role
//     "Orga" – without registrations; the other accounts do not see it
func createSampleEvents(ctx context.Context, db *pgxpool.Pool, location *time.Location, userIDsByEmail map[string]int64,
	roleIDsByName map[string]int64, sampleLocation sampleLocationIDs, log *slog.Logger) error {
	eventStore := events.NewStore(db)
	now := time.Now()

	// 1. Test party with registrations, team planning and tournaments
	start, end := sampleEventPeriod(now, location, 2)
	maxParticipants, minAge, maxTournamentTokens, entryFeeCents := 30, 18, 10, 2500
	registrationOpensAt := now.AddDate(0, 0, -7)
	seatReservationOpensAt := now.AddDate(0, 0, -3)
	event, err := eventStore.Create(ctx, events.Input{Name: sampleEventName, StartsAt: &start, EndsAt: &end,
		MaxParticipants: &maxParticipants, MinAge: &minAge, RegistrationOpensAt: &registrationOpensAt,
		LocationID: &sampleLocation.LocationID, SeatingPlanID: &sampleLocation.HallPlanID,
		SeatReservationOpensAt: &seatReservationOpensAt,
		MaxTournamentTokens:    &maxTournamentTokens, CanOrgaJoinTournaments: true, EntryFeeCents: &entryFeeCents})
	if err != nil {
		return fmt.Errorf("beispiel-event: %w", err)
	}
	for _, attendance := range sampleEventAttendees() {
		if _, err := eventStore.AddAttendeeWithStatus(ctx, event.ID, userIDsByEmail[attendance.Email], attendance.Status); err != nil {
			return fmt.Errorf("beispiel-event anmelden %s: %w", attendance.Email, err)
		}
	}
	if err := createSampleSeats(ctx, db, event.ID, userIDsByEmail, log); err != nil {
		return err
	}
	if err := createSampleCheckIns(ctx, eventStore, event.ID, userIDsByEmail); err != nil {
		return err
	}
	if err := createSampleTeamPlan(ctx, db, event.ID, start, end, userIDsByEmail); err != nil {
		return err
	}
	if err := createSampleTournaments(ctx, db, event.ID, start, userIDsByEmail, userIDsByEmail[sampleEmail("admin")], log); err != nil {
		return err
	}

	// 2. Winter LAN, registration opens in two weeks at 18:00
	winterStart, winterEnd := sampleEventPeriod(now, location, 10)
	winterMaxParticipants, winterMinAge, winterEntryFeeCents := 60, 16, 0
	localNow := now.In(location)
	winterRegistrationOpensAt := time.Date(localNow.Year(), localNow.Month(), localNow.Day()+14, 18, 0, 0, 0, location)
	_, err = eventStore.Create(ctx, events.Input{Name: sampleWinterEventName, StartsAt: &winterStart, EndsAt: &winterEnd,
		MaxParticipants: &winterMaxParticipants, MinAge: &winterMinAge, RegistrationOpensAt: &winterRegistrationOpensAt,
		LocationID: &sampleLocation.LocationID, MaxTournamentTokens: &maxTournamentTokens, EntryFeeCents: &winterEntryFeeCents})
	if err != nil {
		return fmt.Errorf("beispiel-event: %w", err)
	}

	// 3. Orgalan, only for the role "Orga"
	orgaStart, orgaEnd := sampleEventPeriod(now, location, 6)
	orgaMaxParticipants, orgaMinAge, orgaEntryFeeCents := 20, 18, 0
	_, err = eventStore.Create(ctx, events.Input{Name: sampleOrgaEventName, StartsAt: &orgaStart, EndsAt: &orgaEnd,
		MaxParticipants: &orgaMaxParticipants, MinAge: &orgaMinAge, LocationID: &sampleLocation.LocationID,
		MaxTournamentTokens: &maxTournamentTokens, EntryFeeCents: &orgaEntryFeeCents,
		IsRestricted: true, VisibleRoleIDs: []int64{roleIDsByName[roleOrga]}})
	if err != nil {
		return fmt.Errorf("beispiel-event: %w", err)
	}
	return nil
}
