package notifications

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/discord"
	"respawn/internal/mail"
	"respawn/internal/support"
)

// TestEmailRecipientDropReason checks who may get a notification mail: active, confirmed,
// a valid address and the topic switched on – in this order.
func TestEmailRecipientDropReason(t *testing.T) {
	confirmedAt := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	recipient := auth.User{ID: 7, IsActive: true, EmailConfirmedAt: &confirmedAt}
	recipient.Email = "gast@example.org"
	locked, unconfirmed, malformed := recipient, recipient, recipient
	locked.IsActive = false
	unconfirmed.EmailConfirmedAt = nil
	malformed.Email = "Gast <gast@example.org>"
	cases := []struct {
		name      string
		user      auth.User
		isEnabled bool
		want      string
	}{
		{"wanted", recipient, true, ""},
		{"preference off", recipient, false, DropReasonNotificationsOff},
		{"locked", locked, true, DropReasonAccountInactive},
		{"unconfirmed", unconfirmed, true, DropReasonEmailUnconfirmed},
		{"unconfirmed beats preference", unconfirmed, false, DropReasonEmailUnconfirmed},
		{"malformed address", malformed, true, DropReasonRejected},
	}
	for _, testCase := range cases {
		if got := emailRecipientDropReason(testCase.user, testCase.isEnabled); got != testCase.want {
			t.Errorf("%s: got %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

// TestClassifyMailError checks the outcomes: sent, 5xx rejected, everything else retried –
// failures of the server (connection, timeout, TLS, login, settings) also stop the channel.
func TestClassifyMailError(t *testing.T) {
	permanent := fmt.Errorf("%w: server answered %w", mail.ErrRecipientRejected, &textproto.Error{Code: 550, Msg: "5.1.1 unknown"})
	temporary := fmt.Errorf("%w: server answered %w", mail.ErrRecipientRejected, &textproto.Error{Code: 450, Msg: "4.2.0 busy"})
	cases := []struct {
		name string
		err  error
		want deliveryOutcome
	}{
		{"sent", nil, deliveryOutcome{IsSent: true}},
		{"550", permanent, deliveryOutcome{DropReason: DropReasonRejected}},
		{"450", temporary, deliveryOutcome{IsRetry: true}},
		{"connection", fmt.Errorf("%w: refused", mail.ErrConnection), deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}},
		{"timeout", fmt.Errorf("%w: slow", mail.ErrTimeout), deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}},
		{"login refused", fmt.Errorf("%w: server answered %w", mail.ErrAuthentication, &textproto.Error{Code: 535, Msg: "no"}),
			deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}},
		{"switched off meanwhile", mail.ErrNotConfigured, deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}},
		{"tls", fmt.Errorf("%w: untrusted", mail.ErrTLS), deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}},
		{"no starttls", mail.ErrStartTLSUnsupported, deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}},
		{"password unreadable", mail.ErrSecretUnreadable, deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}},
		{"dropped conversation", fmt.Errorf("%w: closed", mail.ErrDelivery), deliveryOutcome{IsRetry: true}},
		{"invalid message", fmt.Errorf("%w: line break", mail.ErrInvalidMessage), deliveryOutcome{DropReason: DropReasonRejected}},
		{"other", errors.New("boom"), deliveryOutcome{IsRetry: true}},
	}
	for _, testCase := range cases {
		if got := classifyMailError(testCase.err); got != testCase.want {
			t.Errorf("%s: got %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}

// TestSendEmailBrokenTemplate checks that a mail whose template cannot be filled in is given up with an error in the
// log. As a temporary failure it would be tried again until it expires.
func TestSendEmailBrokenTemplate(t *testing.T) {
	var logged bytes.Buffer
	channel := &emailDeliverer{core: &Service{log: slog.New(slog.NewTextHandler(&logged, nil))}, mail: &mail.Service{}}
	outcome := channel.sendEmail(context.Background(), queuedMessage{ID: 7, Kind: kindNextMatch}, "gast@example.org",
		emailContent{templateName: "does_not_exist"})
	if want := (deliveryOutcome{DropReason: DropReasonRejected}); outcome != want {
		t.Errorf("outcome %+v, want %+v", outcome, want)
	}
	if line := logged.String(); !strings.Contains(line, "level=ERROR") || !strings.Contains(line, "composing a notification mail failed") ||
		!strings.Contains(line, "message_id=7") {
		t.Errorf("log %q", line)
	}
}

// TestEmailKinds checks which kinds go out by e-mail (personal messages only, never channel
// posts), their topics and that Discord never takes the e-mail-only kinds.
func TestEmailKinds(t *testing.T) {
	deliverer := &emailDeliverer{}
	for _, kind := range []string{kindTournamentStarted, kindNextMatch, kindTicketAssigned, kindTicketUserReply, kindTicketStaffReply,
		kindSupportTeamTicketCreated, kindEventRegistered, kindEventPaymentCompleted, kindEventPaymentRefunded,
		kindEventPaymentReceived, kindEventPaymentRefundedToPayer,
		kindEventSeatSelectionOpened, kindEventSeatChanged, kindCircularMail, kindTournamentTeamDissolved,
		kindTournamentMemberRemoved, kindTournamentCaptainAssigned} {
		if !deliverer.isKindSwitchedOn(kind) || isChannelPostKind(kind) {
			t.Errorf("%s must be a personal e-mail kind", kind)
		}
	}
	for _, kind := range []string{kindChannelTournamentStarted, kindChannelTicketCreated, kindChannelTicketUserReply} {
		if deliverer.isKindSwitchedOn(kind) || deliverer.hasPostChannel(kind) {
			t.Errorf("channel post %s must not go out by e-mail", kind)
		}
	}
	wantTopics := map[string]string{
		kindTournamentStarted: TopicTournaments, kindNextMatch: TopicTournaments, kindTicketAssigned: TopicSupport,
		kindTicketUserReply: TopicSupport, kindTicketStaffReply: TopicSupport, kindSupportTeamTicketCreated: TopicSupportTeam,
		kindEventRegistered: TopicEvents, kindEventPaymentCompleted: TopicEvents, kindEventPaymentRefunded: TopicEvents,
		kindEventPaymentReceived: TopicEvents, kindEventPaymentRefundedToPayer: TopicEvents,
		kindEventSeatSelectionOpened: TopicEvents, kindEventSeatChanged: TopicEvents, kindCircularMail: TopicCirculars,
		kindTournamentTeamDissolved: TopicTournaments, kindTournamentMemberRemoved: TopicTournaments,
		kindTournamentCaptainAssigned: TopicTournaments,
	}
	for kind, topic := range wantTopics {
		if got := topicOf(kind); got != topic {
			t.Errorf("topicOf(%s) = %s, want %s", kind, got, topic)
		}
		if !HasCell(topic, ChannelEmail) {
			t.Errorf("e-mail has no cell for %s", topic)
		}
	}
	if !isTicketKind(kindSupportTeamTicketCreated) || isTicketKind(kindEventRegistered) || !isEventKind(kindEventRegistered) {
		t.Error("ticket/event kinds")
	}
	if !isEventKind(kindEventPaymentRefunded) || !isEventPaymentKind(kindEventPaymentCompleted) || isEventPaymentKind(kindEventRegistered) {
		t.Error("event payment kinds")
	}
	if !isEventKind(kindEventSeatChanged) || !isEventSeatKind(kindEventSeatSelectionOpened) || isEventSeatKind(kindEventRegistered) ||
		isEventPaymentKind(kindEventSeatChanged) {
		t.Error("event seat kinds")
	}
	if !isCircularKind(kindCircularMail) || isEventKind(kindCircularMail) || isTicketKind(kindCircularMail) || isCircularKind(kindNextMatch) {
		t.Error("circular kind")
	}
	// Events and circular mails have no Discord message: the Discord switches never take their kinds
	for _, kind := range []string{kindEventRegistered, kindEventPaymentCompleted, kindEventPaymentRefunded,
		kindEventPaymentReceived, kindEventPaymentRefundedToPayer, kindEventSeatSelectionOpened, kindEventSeatChanged, kindCircularMail} {
		if isDiscordKindSwitchedOn(kind, discord.Settings{NotifiesNextMatch: true, NotifiesTournamentStart: true,
			NotifiesTicketCreated: true, NotifiesTicketUserReply: true, NotifiesTicketDirectMessages: true}) {
			t.Errorf("%s must not go out on Discord", kind)
		}
	}
}

// TestEmailTemplates renders every notification mail with sample data: subject in one line,
// text and HTML part, the absolute link in both, user input escaped in the HTML part only.
func TestEmailTemplates(t *testing.T) {
	const link = "https://lan.example.org/x/1"
	const markup = `<script>alert(1)</script>`
	match := &MatchData{Team: "Team " + markup, Opponent: "Gegner", Label: "Finale", StartsAt: "Fr 13.11., 18:00", Note: "Raum 2"}
	ticket := TicketEmailData{Number: 42, Subject: "Hilfe " + markup, Author: "gast", Excerpt: "Text " + markup,
		Category: "Technik", Event: "LAN", Link: link}
	cases := []struct {
		kind string
		data any
	}{
		{kindTournamentStarted, TournamentEmailData{Tournament: "Pokal " + markup, Event: "LAN", Link: link, Match: match}},
		{kindTournamentStarted, TournamentEmailData{Tournament: "Highscore", Link: link, IsHighscore: true, SubmissionsEndAt: "Sa 14.11., 12:00"}},
		{kindTournamentStarted, TournamentEmailData{Tournament: "Ohne Spiel", Link: link}},
		{kindNextMatch, TournamentEmailData{Tournament: "Pokal " + markup, Link: link, Match: match}},
		{kindTicketAssigned, ticket},
		{kindTicketUserReply, ticket},
		{kindTicketStaffReply, ticket},
		{kindSupportTeamTicketCreated, ticket},
		{kindEventRegistered, EventEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Location: "Halle", Address: "Weg 1, 12345 Stadt", Status: "angemeldet", Link: link}},
		{kindEventPaymentCompleted, EventPaymentEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Amount: "25,00 €", Link: link, IsOnlyPayer: true, People: []string{"gast"}}},
		{kindEventPaymentCompleted, EventPaymentEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Amount: "50,00 €", Link: link, People: []string{"anna", "bob " + markup}}},
		{kindEventPaymentReceived, EventPaymentEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Amount: "25,00 €", Link: link, IsPaidByOther: true, Payer: "Zahler " + markup}},
		{kindEventPaymentReceived, EventPaymentEmailData{Event: "LAN", Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Amount: "25,00 €", Link: link, IsPaidByOther: true}},
		{kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Amount: "25,00 €", Link: link}},
		{kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Amount: "25,00 €", Link: link, IsPaidByOther: true, Payer: "Zahler " + markup}},
		{kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN", Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Amount: "25,00 €", Link: link, IsPaidByOther: true}},
		{kindEventPaymentRefundedToPayer, EventPaymentEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Amount: "25,00 €", Link: link, Participant: "Gast " + markup}},
		{kindEventPaymentRefundedToPayer, EventPaymentEmailData{Event: "LAN", Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			Amount: "25,00 €", Link: link}},
		{kindEventSeatSelectionOpened, SeatEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr",
			ClosesAt: "13.11.2026, 18:00 Uhr", Link: link}},
		{kindEventSeatSelectionOpened, SeatEmailData{Event: "LAN", Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr", Link: link}},
		{kindEventSeatChanged, SeatEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr", Seat: "A-07", Link: link}},
		{kindEventSeatChanged, SeatEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr", Link: link}},
		{kindEventSeatChanged, SeatEmailData{Event: "LAN " + markup, Period: "Sa., 14.11.2026, 10:00 – 18:00 Uhr", Seat: "A-07",
			Reason: "Platz nahe der Tür " + markup, Link: link}},
		{kindTournamentTeamDissolved, TeamChangeEmailData{Tournament: "Pokal " + markup, Team: "Rot " + markup, Link: link}},
		{kindTournamentMemberRemoved, TeamChangeEmailData{Tournament: "Pokal " + markup, Team: "Rot " + markup, Link: link}},
		{kindTournamentCaptainAssigned, TeamChangeEmailData{Tournament: "Pokal " + markup, Team: "Rot " + markup, Link: link}},
		{kindCircularMail, circulars.MailData{Subject: "Einlass", BodyText: "Kommt vorbei.", NewsURL: link,
			Reason: circulars.RecipientReason{Kind: circulars.SourceGroup, Name: "Aufbau " + markup}}},
	}
	composer := &mail.Service{}
	for _, testCase := range cases {
		message, err := composer.Compose("gast@example.org", testCase.kind, testCase.data)
		if err != nil {
			t.Errorf("%s: %v", testCase.kind, err)
			continue
		}
		if message.Subject == "" || strings.ContainsAny(message.Subject, "\r\n") {
			t.Errorf("%s: subject %q", testCase.kind, message.Subject)
		}
		if !strings.Contains(message.Text, link) || !strings.Contains(message.HTML, `href="`+link+`"`) {
			t.Errorf("%s: link missing", testCase.kind)
		}
		if strings.Contains(message.HTML, markup) {
			t.Errorf("%s: markup not escaped in the HTML part", testCase.kind)
		}
		if strings.Contains(fmt.Sprint(testCase.data), markup) && !strings.Contains(message.Text, markup) {
			t.Errorf("%s: the text part must show input as typed", testCase.kind)
		}
	}
}

// TestSeatChangedMailReason checks the optional reason of the orga in the seat mail: with a reason
// both parts show a line "Grund" with it, without one neither mentions "Grund".
func TestSeatChangedMailReason(t *testing.T) {
	const link = "https://respawn.example/events/1#event-seats"
	composer := &mail.Service{}
	withReason, err := composer.Compose("gast@example.org", kindEventSeatChanged, SeatEmailData{Event: "LAN", Period: "Sa., 14.11.2026",
		Seat: "A-07", Reason: "Platz nahe der Tür", Link: link})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(withReason.Text, "Grund: Platz nahe der Tür") || !strings.Contains(withReason.HTML, "Grund</td><td>Platz nahe der Tür</td>") {
		t.Errorf("reason missing: text %q", withReason.Text)
	}
	withoutReason, err := composer.Compose("gast@example.org", kindEventSeatChanged, SeatEmailData{Event: "LAN", Period: "Sa., 14.11.2026",
		Seat: "A-07", Link: link})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(withoutReason.Text, "Grund") || strings.Contains(withoutReason.HTML, "Grund") {
		t.Errorf("a mail without a reason must not mention one: %q", withoutReason.Text)
	}
}

// TestJoinAddress checks that empty and blank parts of an address are left out.
func TestJoinAddress(t *testing.T) {
	cases := []struct {
		parts []string
		want  string
	}{
		{[]string{"Halle 3", "Hauptstraße 1", "12345 Musterstadt"}, "Halle 3, Hauptstraße 1, 12345 Musterstadt"},
		{[]string{"", " Hauptstraße 1 ", "  ", "12345 Musterstadt"}, "Hauptstraße 1, 12345 Musterstadt"},
		{[]string{"", " "}, ""},
		{nil, ""},
	}
	for _, testCase := range cases {
		if got := joinAddress(testCase.parts...); got != testCase.want {
			t.Errorf("joinAddress(%q) = %q, want %q", testCase.parts, got, testCase.want)
		}
	}
}

// TestComposeTicketEmailEvent checks that only mails to the orga get the event of a ticket: the author may
// not be allowed to see it.
func TestComposeTicketEmailEvent(t *testing.T) {
	ticket := support.Ticket{ID: 42, Subject: "Hilfe", EventName: "Secret party"}
	for kind, wantEvent := range map[string]string{
		kindTicketStaffReply: "", kindTicketAssigned: "Secret party", kindTicketUserReply: "Secret party", kindSupportTeamTicketCreated: "Secret party",
	} {
		data, isTicketData := composeTicketEmail(kind, ticket, support.Post{Body: "Text"}, testPublicURL).data.(TicketEmailData)
		if !isTicketData || data.Event != wantEvent {
			t.Errorf("%s: event %q, want %q", kind, data.Event, wantEvent)
		}
	}
}
