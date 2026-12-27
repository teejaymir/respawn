// Sample circular mails: the own group "Aufbau-Team", a circular mail to the participants of the
// test party and that group which already went out – with its report, one participant having
// switched the topic off – and an announcement of the winter LAN planned for the day before its
// registration opens.

package sampledata

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/events"
	"respawn/internal/news"
	"respawn/internal/notifications"
	"respawn/internal/payments"
	"respawn/internal/seats"
	"respawn/internal/support"
	"respawn/internal/tournaments"
)

const (
	sampleCircularGroupName = "Aufbau-Team"
	// sampleCircularAuthorMailbox writes and sends the sample circular mails.
	sampleCircularAuthorMailbox = "orga01"
	// sampleCircularOptOutMailbox has switched circular mails off (a paying participant), so the
	// report of the sent mail names somebody who got nothing.
	sampleCircularOptOutMailbox = "teilnehmer05"
)

// sampleCircularGroupMailboxes are the members of the sample group.
func sampleCircularGroupMailboxes() []string {
	return []string{"orga01", "orga02", "orga03", "teilnehmer01"}
}

// sampleCircular is a sample circular mail and its recipient sources.
type sampleCircular struct {
	Subject       string
	Body          string   // Markdown; %d is the ID of the test party
	EventStatuses []string // participants of the test party with these statuses
	HasGroup      bool     // the sample group
	HasTeam       bool
}

// sampleSentCircular is the circular mail that already went out.
func sampleSentCircular() sampleCircular {
	return sampleCircular{
		Subject: "Einlass ab 16 Uhr",
		Body: "Hallo zusammen,\n\ndie Halle ist am Freitag **ab 16 Uhr** offen. Bitte bringt mit:\n\n" +
			"- Rechner, Monitor und Kabel\n- eine Mehrfachsteckdose\n- Schlafsack und Isomatte\n\n" +
			"Alle Zeiten stehen auf der [Eventseite](/events/%d).\n\nBis gleich,\neure Orga",
		EventStatuses: []string{attendance.StatusPaid, attendance.StatusOrga},
		HasGroup:      true,
	}
}

// samplePlannedCircular is the circular mail that waits for its time.
func samplePlannedCircular() sampleCircular {
	return sampleCircular{
		Subject: "Morgen öffnet die Anmeldung zur Winter-LAN",
		Body: "Hallo,\n\nmorgen um 18 Uhr öffnet die Anmeldung zur **Winter-LAN**. Wer schon bei der " +
			"[Testparty](/events/%d) dabei ist, erfährt es zuerst.\n\nEure Orga",
		EventStatuses: []string{attendance.StatusRegistered, attendance.StatusPaid},
		HasTeam:       true,
	}
}

// sampleMailServer lets the circular service send without a mail connection: its queue only writes rows,
// and nobody asks for the test mail, whose methods the embedded nil interface stands for.
type sampleMailServer struct{ circulars.MailServer }

// IsEnabled says that a mail could go out.
func (sampleMailServer) IsEnabled() bool { return true }

// PublicURL is the address of the links in the mails.
func (sampleMailServer) PublicURL() string { return samplePublicURL }

// newSampleCircularService builds the circular service with the notification core as its queue, like
// internal/app, and returns both: the core has no channel here and sends nothing itself.
func newSampleCircularService(db *pgxpool.Pool, location *time.Location, log *slog.Logger) (*circulars.Service, *notifications.Service) {
	accounts := auth.NewStore(db)
	circularService := circulars.NewService(db, accounts, sampleMailServer{}, log)
	core := notifications.NewService(notifications.Dependencies{DB: db, Tournaments: tournaments.NewService(db, log),
		Support: support.NewService(db, accounts, log), Events: events.NewService(events.Dependencies{DB: db, Log: log}),
		Payments: payments.NewService(db, accounts, nil, nil, nil, log), Seats: seats.NewService(db, log), Circulars: circularService,
		News: news.NewService(db, nil, log), Accounts: accounts, PublicURL: sampleMailServer{}.PublicURL, TimeZone: location, Log: log})
	circularService.UseQueue(core)
	return circularService, core
}

// createSampleCirculars writes the sample group and circular mails through the service and the
// notification core, as the pages do. The messages of the sent mail are marked as delivered, so
// nothing goes out when the system starts. location is the time zone of the planned time.
func createSampleCirculars(ctx context.Context, db *pgxpool.Pool, location *time.Location, userIDsByEmail map[string]int64,
	log *slog.Logger) error {
	circularService, core := newSampleCircularService(db, location, log)

	// 1. The own group, and somebody who gets no circular mails
	groupID, err := createSampleCircularGroup(ctx, circularService, userIDsByEmail)
	if err != nil {
		return err
	}
	if err := core.SavePreferences(ctx, userIDsByEmail[sampleEmail(sampleCircularOptOutMailbox)],
		notifications.Preferences{{Topic: notifications.TopicCirculars, Channel: notifications.ChannelEmail}: false}); err != nil {
		return fmt.Errorf("sample account without circular mails: %w", err)
	}

	// 2. References: the author, the test party and the opening of the winter registration
	authorUser, err := auth.NewStore(db).GetUser(ctx, userIDsByEmail[sampleEmail(sampleCircularAuthorMailbox)])
	if err != nil {
		return fmt.Errorf("author of the sample circular mails: %w", err)
	}
	author := &auth.CurrentUser{User: authorUser}
	var testPartyID int64
	if err := db.QueryRow(ctx, `SELECT id FROM events WHERE name = $1`, sampleEventName).Scan(&testPartyID); err != nil {
		return fmt.Errorf("sample event for circular mails: %w", err)
	}
	var winterRegistrationOpensAt time.Time
	if err := db.QueryRow(ctx, `SELECT registration_opens_at FROM events WHERE name = $1`, sampleWinterEventName).
		Scan(&winterRegistrationOpensAt); err != nil {
		return fmt.Errorf("winter event for circular mails: %w", err)
	}

	// 3. The mail that went out
	sent, err := createSampleCircular(ctx, circularService, author, sampleSentCircular(), testPartyID, groupID)
	if err != nil {
		return fmt.Errorf("sample circular mail: %w", err)
	}
	if _, err := circularService.SendNow(ctx, author, sent.ID, sent.EditCount); err != nil {
		return fmt.Errorf("sending the sample circular mail: %w", err)
	}
	if _, err := db.Exec(ctx, `UPDATE notification_messages SET sent_at = now(), attempt_count = 1
		WHERE circular_mail_id = $1`, sent.ID); err != nil {
		return fmt.Errorf("marking the sample circular mail as delivered: %w", err)
	}

	// 4. The planned mail
	planned, err := createSampleCircular(ctx, circularService, author, samplePlannedCircular(), testPartyID, groupID)
	if err != nil {
		return fmt.Errorf("planned sample circular mail: %w", err)
	}
	moment := winterRegistrationOpensAt.In(location).AddDate(0, 0, -1)
	if err := circularService.Schedule(ctx, author, planned.ID, planned.EditCount, moment); err != nil {
		return fmt.Errorf("planning the sample circular mail: %w", err)
	}
	return nil
}

// createSampleCircularGroup writes the own group with its members and returns its ID.
func createSampleCircularGroup(ctx context.Context, circularService *circulars.Service, userIDsByEmail map[string]int64) (int64, error) {
	groupID, err := circularService.CreateGroup(ctx, circulars.GroupInput{Name: sampleCircularGroupName})
	if err != nil {
		return 0, fmt.Errorf("sample recipient group: %w", err)
	}
	for _, mailbox := range sampleCircularGroupMailboxes() {
		if err := circularService.AddMember(ctx, groupID, userIDsByEmail[sampleEmail(mailbox)]); err != nil {
			return 0, fmt.Errorf("member %s of the sample recipient group: %w", mailbox, err)
		}
	}
	return groupID, nil
}

// createSampleCircular writes a sample mail as a draft with its sources and returns it as saved last:
// every source raises the edit count that sending and planning confirm.
func createSampleCircular(ctx context.Context, circularService *circulars.Service, author *auth.CurrentUser,
	sample sampleCircular, testPartyID, groupID int64) (circulars.CircularMail, error) {
	circular, err := circularService.Create(ctx, author,
		circulars.Input{Subject: sample.Subject, Body: fmt.Sprintf(sample.Body, testPartyID)})
	if err != nil {
		return circulars.CircularMail{}, err
	}
	sources := []circulars.SourceInput{{Kind: circulars.SourceEvent, EventID: testPartyID, Statuses: sample.EventStatuses}}
	if sample.HasGroup {
		sources = append(sources, circulars.SourceInput{Kind: circulars.SourceGroup, GroupID: groupID})
	}
	if sample.HasTeam {
		sources = append(sources, circulars.SourceInput{Kind: circulars.SourceTeam})
	}
	for _, source := range sources {
		if err := circularService.AddSource(ctx, circular.ID, source); err != nil {
			return circulars.CircularMail{}, err
		}
	}
	return circularService.Get(ctx, circular.ID)
}
