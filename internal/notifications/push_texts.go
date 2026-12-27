// The texts of the push messages: a short title and one or two lines, made from the data the
// e-mail builder already prepared (email_texts.go) – so push and mail agree on what is true and
// when a message is outdated. The words are in web/templates/messages/push.tmpl.
//
// A push message shows on a lock screen. So it carries no ticket excerpt – only number and
// subject (a news post is public, so its title and a short excerpt may show) – and its link is a path of this site (the data was built with an empty public
// address): the service worker opens only paths, and nothing foreign can be smuggled onto a
// phone through a message.

package notifications

import (
	"fmt"

	"respawn/internal/messages"
	"respawn/internal/webpush"
)

// buildPushPayload turns the content of a mail into the JSON of a push message (title, text and
// the page a tap opens). An error means a kind without push texts or a link that is not a
// path of the site – both are mistakes of the code, not of the data.
func buildPushPayload(content emailContent) ([]byte, error) {
	title, body, link, err := pushText(content)
	if err != nil {
		return nil, err
	}
	return webpush.EncodePayload(title, body, link)
}

// pushText returns title, text and link for the kind the content was built for (its template
// name is the kind). The message keys are literals (TestMessageKeys looks for them).
func pushText(content emailContent) (title, body, link string, err error) {
	switch data := content.data.(type) {
	case TournamentEmailData:
		switch content.templateName {
		case kindTournamentStarted:
			return messages.TextWith("push.tournament_started_title", data), messages.TextWith("push.tournament_started_body", data), data.Link, nil
		case kindNextMatch:
			return messages.TextWith("push.next_match_title", data), messages.TextWith("push.next_match_body", data), data.Link, nil
		}
	case TeamChangeEmailData:
		switch content.templateName {
		case kindTournamentTeamDissolved:
			return messages.TextWith("push.tournament_team_dissolved_title", data), messages.TextWith("push.tournament_team_dissolved_body", data), data.Link, nil
		case kindTournamentMemberRemoved:
			return messages.TextWith("push.tournament_member_removed_title", data), messages.TextWith("push.tournament_member_removed_body", data), data.Link, nil
		case kindTournamentCaptainAssigned:
			return messages.TextWith("push.tournament_captain_assigned_title", data), messages.TextWith("push.tournament_captain_assigned_body", data), data.Link, nil
		}
	case TicketEmailData:
		switch content.templateName {
		case kindTicketAssigned:
			return messages.TextWith("push.ticket_assigned_title", data), messages.TextWith("push.ticket_assigned_body", data), data.Link, nil
		case kindTicketUserReply:
			return messages.TextWith("push.ticket_user_reply_title", data), messages.TextWith("push.ticket_user_reply_body", data), data.Link, nil
		case kindTicketStaffReply:
			return messages.TextWith("push.ticket_staff_reply_title", data), messages.TextWith("push.ticket_staff_reply_body", data), data.Link, nil
		case kindSupportTeamTicketCreated:
			return messages.TextWith("push.support_team_ticket_created_title", data), messages.TextWith("push.support_team_ticket_created_body", data), data.Link, nil
		}
	case EventEmailData:
		if content.templateName == kindEventRegistered {
			return messages.TextWith("push.event_registered_title", data), messages.TextWith("push.event_registered_body", data), data.Link, nil
		}
	case EventPaymentEmailData:
		switch content.templateName {
		case kindEventPaymentCompleted:
			return messages.TextWith("push.event_payment_completed_title", data), messages.TextWith("push.event_payment_completed_body", data), data.Link, nil
		case kindEventPaymentRefunded:
			return messages.TextWith("push.event_payment_refunded_title", data), messages.TextWith("push.event_payment_refunded_body", data), data.Link, nil
		case kindEventPaymentReceived:
			return messages.TextWith("push.event_payment_received_title", data), messages.TextWith("push.event_payment_received_body", data), data.Link, nil
		case kindEventPaymentRefundedToPayer:
			return messages.TextWith("push.event_payment_refunded_to_payer_title", data), messages.TextWith("push.event_payment_refunded_to_payer_body", data), data.Link, nil
		}
	case NewsPushData:
		return messages.TextWith("push.news_published_title", data), messages.TextWith("push.news_published_body", data), data.Link, nil
	case SeatEmailData:
		switch content.templateName {
		case kindEventSeatSelectionOpened:
			return messages.TextWith("push.event_seat_selection_opened_title", data), messages.TextWith("push.event_seat_selection_opened_body", data), data.Link, nil
		case kindEventSeatChanged:
			return messages.TextWith("push.event_seat_changed_title", data), messages.TextWith("push.event_seat_changed_body", data), data.Link, nil
		}
	}
	return "", "", "", fmt.Errorf("no push text for the kind %q", content.templateName)
}
