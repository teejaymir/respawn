package notifications

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/webpush"
)

// TestPushRecipientDropReason checks who may get a push message: active, the topic switched on
// and at least one device – in this order.
func TestPushRecipientDropReason(t *testing.T) {
	recipient := auth.User{ID: 7, IsActive: true}
	locked := recipient
	locked.IsActive = false
	cases := []struct {
		name      string
		user      auth.User
		isEnabled bool
		hasDevice bool
		want      string
	}{
		{"wanted", recipient, true, true, ""},
		{"preference off", recipient, false, true, DropReasonNotificationsOff},
		{"no device", recipient, true, false, DropReasonNotSubscribed},
		{"locked beats everything", locked, false, false, DropReasonAccountInactive},
		{"preference beats no device", recipient, false, false, DropReasonNotificationsOff},
	}
	for _, testCase := range cases {
		if got := pushRecipientDropReason(testCase.user, testCase.isEnabled, testCase.hasDevice); got != testCase.want {
			t.Errorf("%s: got %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

// TestClassifyPushReport checks the outcomes: sent when one device accepted, dropped when no device
// is left, retried when a push service is busy or unreachable (the channel stops only when
// nothing could be reached), rejected otherwise.
func TestClassifyPushReport(t *testing.T) {
	cases := []struct {
		name   string
		report webpush.DeliveryReport
		want   deliveryOutcome
	}{
		{"one of two delivered", webpush.DeliveryReport{DeviceCount: 2, Delivered: 1, Unreachable: 1}, deliveryOutcome{IsSent: true}},
		{"no device", webpush.DeliveryReport{}, deliveryOutcome{DropReason: DropReasonNotSubscribed}},
		{"all devices gone", webpush.DeliveryReport{DeviceCount: 2, Removed: 2}, deliveryOutcome{DropReason: DropReasonNotSubscribed}},
		{"push service busy", webpush.DeliveryReport{DeviceCount: 1, Temporary: 1}, deliveryOutcome{IsRetry: true}},
		{"no internet", webpush.DeliveryReport{DeviceCount: 2, Unreachable: 2},
			deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}},
		{"one gone, one unreachable", webpush.DeliveryReport{DeviceCount: 2, Removed: 1, Unreachable: 1},
			deliveryOutcome{IsRetry: true, IsChannelUnavailable: true}},
		{"one busy, one unreachable", webpush.DeliveryReport{DeviceCount: 2, Temporary: 1, Unreachable: 1}, deliveryOutcome{IsRetry: true}},
		{"unreachable but another refused", webpush.DeliveryReport{DeviceCount: 2, Rejected: 1, Unreachable: 1}, deliveryOutcome{IsRetry: true}},
		{"refused", webpush.DeliveryReport{DeviceCount: 1, Rejected: 1}, deliveryOutcome{DropReason: DropReasonRejected}},
	}
	for _, testCase := range cases {
		if got := classifyPushReport(testCase.report); got != testCase.want {
			t.Errorf("%s: got %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}

// TestPushSendOptions checks the hints for the push service: the time to live follows the expiry of
// the queue row within one minute and one day, and only time-critical kinds are urgent.
func TestPushSendOptions(t *testing.T) {
	now := time.Date(2026, 11, 13, 18, 0, 0, 0, time.UTC)
	cases := []struct {
		name        string
		kind        string
		expiresAt   time.Time
		wantTimeTo  time.Duration
		wantUrgency webpush.Urgency
	}{
		{"match, two hours", kindNextMatch, now.Add(2 * time.Hour), 2 * time.Hour, webpush.UrgencyHigh},
		{"start, nearly expired", kindTournamentStarted, now.Add(5 * time.Second), time.Minute, webpush.UrgencyHigh},
		{"already expired", kindTournamentStarted, now.Add(-time.Hour), time.Minute, webpush.UrgencyHigh},
		{"ticket, a week", kindTicketStaffReply, now.Add(7 * 24 * time.Hour), 24 * time.Hour, webpush.UrgencyNormal},
		{"payment", kindEventPaymentCompleted, now.Add(24 * time.Hour), 24 * time.Hour, webpush.UrgencyNormal},
	}
	for _, testCase := range cases {
		options := pushSendOptions(queuedMessage{Kind: testCase.kind, ExpiresAt: testCase.expiresAt}, now)
		if options.TimeToLive != testCase.wantTimeTo || options.Urgency != testCase.wantUrgency {
			t.Errorf("%s: got %v %q, want %v %q", testCase.name, options.TimeToLive, options.Urgency, testCase.wantTimeTo, testCase.wantUrgency)
		}
	}
}

// TestPushKinds checks that push delivers personal kinds only – never channel posts – and only
// kinds the mail builder knows, because the push content is made from it (buildEmail).
func TestPushKinds(t *testing.T) {
	deliverer := &pushDeliverer{}
	for kind := range pushKinds {
		if !emailKinds[kind] && !isNewsKind(kind) {
			t.Errorf("%s goes out as push but has no mail content to build it from", kind)
		}
		if !deliverer.isKindSwitchedOn(kind) || isChannelPostKind(kind) || deliverer.hasPostChannel(kind) {
			t.Errorf("%s must be a personal push kind", kind)
		}
		if !HasCell(topicOf(kind), ChannelPush) {
			t.Errorf("push has no cell for the topic of %s", kind)
		}
	}
	for _, kind := range []string{kindChannelTournamentStarted, kindChannelTicketCreated, kindChannelTicketUserReply, kindChannelNewsPublished} {
		if deliverer.isKindSwitchedOn(kind) {
			t.Errorf("channel post %s must not go out as push", kind)
		}
	}
	if deliverer.channel() != ChannelPush {
		t.Errorf("channel() = %q", deliverer.channel())
	}
}

// TestPushPayloads builds the push message of every kind from sample data like the mail builder
// delivers it (relative links): a title, a text and a path as link, nothing from a ticket's text, and
// long input cut short enough for one push message.
func TestPushPayloads(t *testing.T) {
	const secretExcerpt = "Geheimer Auszug aus dem Ticket"
	longName := strings.Repeat("Ä", 500)
	match := &MatchData{Team: "Team A", Opponent: "Team B", Label: "Finale", StartsAt: "Fr 13.11., 18:00", Note: "Raum 2"}
	ticket := TicketEmailData{Number: 42, Subject: "Hilfe", Author: "gast", Excerpt: secretExcerpt, Category: "Technik", Link: "/support/42"}
	cases := []struct {
		kind     string
		data     any
		wantLink string
	}{
		{kindTournamentStarted, TournamentEmailData{Tournament: "Pokal", Link: "/events/1/tournaments/2", Match: match}, "/events/1/tournaments/2"},
		{kindTournamentStarted, TournamentEmailData{Tournament: "Highscore", Link: "/events/1/tournaments/3", IsHighscore: true,
			SubmissionsEndAt: "Sa 14.11., 12:00"}, "/events/1/tournaments/3"},
		{kindTournamentStarted, TournamentEmailData{Tournament: "Ohne Spiel", Link: "/events/1/tournaments/4"}, "/events/1/tournaments/4"},
		{kindNextMatch, TournamentEmailData{Tournament: longName, Link: "/events/1/tournaments/2", Match: match}, "/events/1/tournaments/2"},
		{kindTicketAssigned, ticket, "/support/42"},
		{kindTicketUserReply, ticket, "/support/42"},
		{kindTicketStaffReply, ticket, "/support/42"},
		{kindSupportTeamTicketCreated, ticket, "/support/42"},
		{kindTournamentTeamDissolved, TeamChangeEmailData{Tournament: "Pokal", Team: "Rot", Link: "/events/1/tournaments/2"}, "/events/1/tournaments/2"},
		{kindTournamentMemberRemoved, TeamChangeEmailData{Tournament: "Pokal", Team: longName, Link: "/events/1/tournaments/2"}, "/events/1/tournaments/2"},
		{kindTournamentCaptainAssigned, TeamChangeEmailData{Tournament: "Pokal", Team: "Rot", Link: "/events/1/tournaments/2"}, "/events/1/tournaments/2"},
		{kindEventRegistered, EventEmailData{Event: "LAN", Period: "Sa., 14.11.2026", Status: "angemeldet", Link: "/events/1"}, "/events/1"},
		{kindEventPaymentCompleted, EventPaymentEmailData{Event: "LAN", Amount: "25,00 €", Link: "/events/1"}, "/events/1"},
		{kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN", Amount: "25,00 €", Link: "/events/1"}, "/events/1"},
		{kindEventPaymentCompleted, EventPaymentEmailData{Event: "LAN", Amount: "50,00 €", People: []string{"anna", "bob"}, Link: "/events/1"}, "/events/1"},
		{kindEventPaymentReceived, EventPaymentEmailData{Event: "LAN", Amount: "25,00 €", IsPaidByOther: true, Payer: "anna", Link: "/events/1"}, "/events/1"},
		{kindEventPaymentReceived, EventPaymentEmailData{Event: "LAN", Amount: "25,00 €", IsPaidByOther: true, Link: "/events/1"}, "/events/1"},
		{kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN", Amount: "25,00 €", IsPaidByOther: true, Payer: "anna", Link: "/events/1"}, "/events/1"},
		{kindEventPaymentRefundedToPayer, EventPaymentEmailData{Event: "LAN", Amount: "25,00 €", Participant: "bob", Link: "/events/1"}, "/events/1"},
		{kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN", Amount: "20,00 €", PaidAmount: "25,00 €", Link: "/events/1"}, "/events/1"},
		{kindEventPaymentRefundedToPayer, EventPaymentEmailData{Event: "LAN", Amount: "20,00 €", PaidAmount: "25,00 €", Participant: "bob", Link: "/events/1"}, "/events/1"},
		{kindEventSeatSelectionOpened, SeatEmailData{Event: "LAN", ClosesAt: "13.11.2026, 18:00 Uhr", Link: "/events/1#event-seats"}, "/events/1#event-seats"},
		{kindEventSeatSelectionOpened, SeatEmailData{Event: "LAN", Link: "/events/1#event-seats"}, "/events/1#event-seats"},
		{kindEventSeatChanged, SeatEmailData{Event: "LAN", Seat: "A-07", Link: "/events/1#event-seats"}, "/events/1#event-seats"},
		{kindEventSeatChanged, SeatEmailData{Event: "LAN", Link: "/events/1#event-seats"}, "/events/1#event-seats"},
		{kindEventSeatChanged, SeatEmailData{Event: "LAN", Seat: "A-07", Reason: "Platz nahe der Tür", Link: "/events/1#event-seats"}, "/events/1#event-seats"},
		{kindNewsPublished, NewsPushData{Title: "Neue Halle", Excerpt: "Wir ziehen um.", Link: "/news/7"}, "/news/7"},
		{kindNewsPublished, NewsPushData{Title: "<script>alert(1)</script>", Link: "/news/8"}, "/news/8"},
		{kindNewsPublished, NewsPushData{Title: longName, Excerpt: longName, Link: "/news/9"}, "/news/9"},
	}
	seenKinds := map[string]bool{}
	for _, testCase := range cases {
		seenKinds[testCase.kind] = true
		payload, err := buildPushPayload(emailContent{templateName: testCase.kind, data: testCase.data})
		if err != nil {
			t.Errorf("%s: %v", testCase.kind, err)
			continue
		}
		var message struct{ Title, Body, URL string }
		if err := json.Unmarshal(payload, &message); err != nil {
			t.Errorf("%s: payload is no JSON: %v", testCase.kind, err)
			continue
		}
		if message.Title == "" || message.Body == "" || message.URL != testCase.wantLink {
			t.Errorf("%s: got %+v, want a title, a text and the link %q", testCase.kind, message, testCase.wantLink)
		}
		if strings.Contains(string(payload), secretExcerpt) {
			t.Errorf("%s: the ticket excerpt must not be in a push message (it shows on a lock screen)", testCase.kind)
		}
		if utf8.RuneCountInString(message.Title) > 100 || utf8.RuneCountInString(message.Body) > 300 || len(payload) > 1500 {
			t.Errorf("%s: payload too long (%d bytes)", testCase.kind, len(payload))
		}
	}
	for kind := range pushKinds {
		if !seenKinds[kind] {
			t.Errorf("no sample for the push kind %s", kind)
		}
	}
}

// TestSeatChangedPushReason checks that the push text of a seat change names the reason of the orga
// when there is one – as typed, no markup escaping in a notification – and not a word about it otherwise.
func TestSeatChangedPushReason(t *testing.T) {
	build := func(data SeatEmailData) string {
		t.Helper()
		payload, err := buildPushPayload(emailContent{templateName: kindEventSeatChanged, data: data})
		if err != nil {
			t.Fatal(err)
		}
		var message struct{ Body string }
		if err := json.Unmarshal(payload, &message); err != nil {
			t.Fatal(err)
		}
		return message.Body
	}
	if body := build(SeatEmailData{Event: "LAN", Seat: "A-07", Reason: "Tür <b>nah</b>", Link: "/events/1"}); !strings.HasSuffix(body, " Grund: Tür <b>nah</b>") {
		t.Errorf("body %q does not end with the reason", body)
	}
	if body := build(SeatEmailData{Event: "LAN", Seat: "A-07", Link: "/events/1"}); strings.Contains(body, "Grund") {
		t.Errorf("body %q mentions a reason although there is none", body)
	}
}

// TestPushPayloadUnknownKind checks that content without push texts is an error, not an empty message.
func TestPushPayloadUnknownKind(t *testing.T) {
	if _, err := buildPushPayload(emailContent{templateName: kindEventRegistered, data: TicketEmailData{}}); err == nil {
		t.Error("a kind with data of another kind must not build")
	}
	if _, err := buildPushPayload(emailContent{templateName: "nothing", data: nil}); err == nil {
		t.Error("an unknown kind must not build")
	}
	// A link that is not a path of the site is refused
	if _, err := buildPushPayload(emailContent{templateName: kindEventRegistered,
		data: EventEmailData{Event: "LAN", Link: "https://evil.example/x"}}); err == nil {
		t.Error("an absolute link must not build")
	}
}

// TestNewsPushText checks the words of the news push: the title "Neue News", the post's title and
// excerpt as plain text (markup is not interpreted by a notification) and the link as given.
func TestNewsPushText(t *testing.T) {
	title, body, link, err := pushText(emailContent{templateName: kindNewsPublished,
		data: NewsPushData{Title: "<b>Halle</b>", Excerpt: "Alle Infos", Link: "/news/3"}})
	if err != nil {
		t.Fatal(err)
	}
	if title != "Neue News" || link != "/news/3" || body != "<b>Halle</b> – Alle Infos" {
		t.Errorf("got %q, %q, %q", title, body, link)
	}
	_, body, _, _ = pushText(emailContent{templateName: kindNewsPublished, data: NewsPushData{Title: "Nur Titel", Link: "/news/3"}})
	if body != "Nur Titel" {
		t.Errorf("a post without text: body %q", body)
	}
}

// TestPushTextsOfPartialRefunds checks that both push messages about a refund name what went back and, only if that is
// less, what was paid.
func TestPushTextsOfPartialRefunds(t *testing.T) {
	for _, testCase := range []struct {
		kind       string
		paidAmount string
		wantBody   string
	}{
		{kindEventPaymentRefunded, "", "20,00 € für LAN wurden per PayPal erstattet."},
		{kindEventPaymentRefunded, "25,00 €", "20,00 € von 25,00 € für LAN wurden per PayPal erstattet."},
		{kindEventPaymentRefundedToPayer, "", "Der Eintritt von bob für LAN (20,00 €) wurde erstattet; das Geld geht an dein PayPal-Konto zurück."},
		{kindEventPaymentRefundedToPayer, "25,00 €", "Der Eintritt von bob für LAN wurde teilweise erstattet (20,00 € von 25,00 €); das Geld geht an dein PayPal-Konto zurück."},
	} {
		payload, err := buildPushPayload(emailContent{templateName: testCase.kind, data: EventPaymentEmailData{Event: "LAN", Amount: "20,00 €",
			PaidAmount: testCase.paidAmount, Participant: "bob", Link: "/events/1"}})
		if err != nil {
			t.Fatalf("%s: %v", testCase.kind, err)
		}
		var message struct{ Body string }
		if err := json.Unmarshal(payload, &message); err != nil || message.Body != testCase.wantBody {
			t.Errorf("%s, paid %q: %q, %v; want %q", testCase.kind, testCase.paidAmount, message.Body, err, testCase.wantBody)
		}
	}
}
