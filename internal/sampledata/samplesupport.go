// Sample support tickets: five tickets of teilnehmer01 … teilnehmer05 in all states –
// new and unassigned, assigned to orga01 with an answer, one with an internal note,
// one waiting for the member and one closed – so that member and orga pages show
// something right away.

package sampledata

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/auth"
	"respawn/internal/eventaccess"
	"respawn/internal/support"
)

// sampleTicketPost is an answer or internal note in a sample ticket; AuthorMailbox is the
// part of the email address before the @ (e.g. "orga01").
type sampleTicketPost struct {
	Kind          support.PostKind
	AuthorMailbox string
	Body          string
}

// sampleTicket is a sample ticket. CategoryName is one of the start categories of migration
// 0016_support; AssigneeMailbox empty = not assigned.
type sampleTicket struct {
	AuthorMailbox   string
	Subject         string
	Body            string
	CategoryName    string
	HasEvent        bool // refers to the test party
	AssigneeMailbox string
	Posts           []sampleTicketPost
	IsClosed        bool
}

// sampleTickets returns the sample tickets in the order they are written.
func sampleTickets() []sampleTicket {
	return []sampleTicket{
		{
			AuthorMailbox: "teilnehmer01", Subject: "Kein Netzwerk an Platz A-12", CategoryName: "Technik & Netzwerk", HasEvent: true,
			Body:            "Hallo,\nam Platz A-12 bekomme ich keine IP-Adresse. Kabel schon getauscht.\n\nGruß Noah",
			AssigneeMailbox: "orga01",
			Posts: []sampleTicketPost{
				{Kind: support.PostInternalNote, AuthorMailbox: "orga01", Body: "Switch in Reihe A prüfen – Port 12 blinkt nicht."},
				{Kind: support.PostByStaff, AuthorMailbox: "orga01", Body: "Danke für die Meldung! Wir schauen uns den Switch in deiner Reihe an."},
			},
		},
		{
			AuthorMailbox: "teilnehmer02", Subject: "Überweisung noch nicht bestätigt", CategoryName: "Anmeldung & Bezahlung", HasEvent: true,
			Body: "Ich habe vor einer Woche überwiesen, mein Status steht aber noch auf „angemeldet“.",
		},
		{
			AuthorMailbox: "teilnehmer03", Subject: "Teamname ändern", CategoryName: "Turniere",
			Body:            "Kann man den Namen unseres Teams nachträglich noch ändern?",
			AssigneeMailbox: "orga01",
			Posts: []sampleTicketPost{
				{Kind: support.PostByStaff, AuthorMailbox: "orga01", Body: "Ja, schreib uns einfach den neuen Namen – wir ändern ihn für dich."},
				{Kind: support.PostByMember, AuthorMailbox: "teilnehmer03", Body: "Super, dann bitte „Pixelpiraten Reloaded“."},
			},
		},
		{
			AuthorMailbox: "teilnehmer04", Subject: "Parkplätze an der Halle", CategoryName: "Sonstiges", HasEvent: true,
			Body:            "Gibt es Parkplätze direkt an der Halle oder muss ich weiter weg parken?",
			AssigneeMailbox: "orga02",
			Posts: []sampleTicketPost{
				{Kind: support.PostByStaff, AuthorMailbox: "orga02", Body: "Direkt an der Halle gibt es 40 Parkplätze, weitere am Sportplatz gegenüber."},
			},
		},
		{
			AuthorMailbox: "teilnehmer05", Subject: "Passwort vergessen", CategoryName: "Sonstiges",
			Body:            "Ich komme nicht mehr in mein Konto.",
			AssigneeMailbox: "orga01",
			Posts: []sampleTicketPost{
				{Kind: support.PostByStaff, AuthorMailbox: "orga01", Body: "Wir haben dir ein neues Passwort gesetzt, du kannst dich wieder anmelden."},
				{Kind: support.PostByMember, AuthorMailbox: "teilnehmer05", Body: "Klappt wieder, danke!"},
			},
			IsClosed: true,
		},
	}
}

// createSampleTickets writes the sample tickets through the support service (as on the
// pages): ticket, assignment, posts in their order, closing last.
func createSampleTickets(ctx context.Context, db *pgxpool.Pool, userIDsByEmail map[string]int64, log *slog.Logger) error {
	// 1. References: start categories and the test party
	supportService := support.NewService(db, auth.NewStore(db), log)
	choices, err := supportService.LoadTicketChoices(ctx, eventaccess.Viewer{SeesAll: true})
	if err != nil {
		return err
	}
	categoryIDsByName := map[string]int64{}
	for _, category := range choices.Categories {
		categoryIDsByName[category.Name] = category.ID
	}
	var testPartyID int64
	if err := db.QueryRow(ctx, `SELECT id FROM events WHERE name = $1`, sampleEventName).Scan(&testPartyID); err != nil {
		return fmt.Errorf("sample event for tickets: %w", err)
	}

	// 2. Tickets one after the other
	for _, sample := range sampleTickets() {
		authorID := userIDsByEmail[sampleEmail(sample.AuthorMailbox)]
		input := support.TicketInput{Subject: sample.Subject, Body: sample.Body}
		if categoryID, exists := categoryIDsByName[sample.CategoryName]; exists {
			input.CategoryID = &categoryID
		}
		if sample.HasEvent {
			input.EventID = &testPartyID
		}
		ticket, err := supportService.CreateTicket(ctx, eventaccess.Viewer{UserID: authorID}, input)
		if err != nil {
			return fmt.Errorf("sample ticket %q: %w", sample.Subject, err)
		}
		if sample.AssigneeMailbox != "" {
			assigneeID := userIDsByEmail[sampleEmail(sample.AssigneeMailbox)]
			if _, err := supportService.SetAssignee(ctx, ticket.ID, assigneeID, &assigneeID); err != nil {
				return fmt.Errorf("assigning sample ticket %q: %w", sample.Subject, err)
			}
		}
		for _, post := range sample.Posts {
			if _, err := supportService.AddPost(ctx, ticket.ID, userIDsByEmail[sampleEmail(post.AuthorMailbox)], post.Kind, post.Body); err != nil {
				return fmt.Errorf("post in sample ticket %q: %w", sample.Subject, err)
			}
		}
		if sample.IsClosed {
			closerID := userIDsByEmail[sampleEmail(sample.AssigneeMailbox)]
			if _, err := supportService.SetStatus(ctx, ticket.ID, closerID, support.StatusClosed); err != nil {
				return fmt.Errorf("closing sample ticket %q: %w", sample.Subject, err)
			}
		}
	}
	return nil
}
