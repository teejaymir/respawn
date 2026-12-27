package notifications

import (
	"slices"
	"strings"
	"testing"

	"respawn/internal/mail"
	"respawn/internal/payments"
)

// paymentView builds a payment of payerUserID with one share per participant (share IDs count
// up from 100) for the tests of who hears about it.
func paymentView(payerUserID int64, participantUserIDs ...int64) payments.MailPayment {
	view := payments.MailPayment{Payment: payments.Payment{ID: 7, PayerUserID: payerUserID}}
	for index, participantUserID := range participantUserIDs {
		view.Shares = append(view.Shares, payments.MailShare{Share: payments.Share{
			ID: int64(100 + index), PaymentID: 7, UserID: participantUserID, Status: payments.StatusCompleted}})
	}
	return view
}

// TestPlanCompletedPaymentMessages checks who gets which message for a completed payment in all
// constellations: payer alone, payer with others, payer who is no participant, deleted payer.
func TestPlanCompletedPaymentMessages(t *testing.T) {
	cases := []struct {
		name string
		view payments.MailPayment
		want []plannedPaymentMessage
	}{
		{"payer pays only for themselves", paymentView(1, 1), []plannedPaymentMessage{
			{Kind: kindEventPaymentCompleted, RecipientUserID: 1, PaymentID: 7}}},
		{"payer pays for themselves and two others", paymentView(1, 1, 2, 3), []plannedPaymentMessage{
			{Kind: kindEventPaymentCompleted, RecipientUserID: 1, PaymentID: 7},
			{Kind: kindEventPaymentReceived, RecipientUserID: 2, ShareID: 101},
			{Kind: kindEventPaymentReceived, RecipientUserID: 3, ShareID: 102}}},
		{"payer is no participant", paymentView(1, 2, 3), []plannedPaymentMessage{
			{Kind: kindEventPaymentCompleted, RecipientUserID: 1, PaymentID: 7},
			{Kind: kindEventPaymentReceived, RecipientUserID: 2, ShareID: 100},
			{Kind: kindEventPaymentReceived, RecipientUserID: 3, ShareID: 101}}},
		{"payer account deleted", paymentView(0, 2), []plannedPaymentMessage{
			{Kind: kindEventPaymentReceived, RecipientUserID: 2, ShareID: 100}}},
		{"participant account deleted", paymentView(1, 0, 2), []plannedPaymentMessage{
			{Kind: kindEventPaymentCompleted, RecipientUserID: 1, PaymentID: 7},
			{Kind: kindEventPaymentReceived, RecipientUserID: 2, ShareID: 101}}},
	}
	for _, testCase := range cases {
		if got := planCompletedPaymentMessages(testCase.view); !slices.Equal(got, testCase.want) {
			t.Errorf("%s: got %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}

// refundedView is a paymentView whose shares were refunded over refundedCents of 25.00 EUR.
func refundedView(refundedCents int, payerUserID int64, participantUserIDs ...int64) payments.MailPayment {
	view := paymentView(payerUserID, participantUserIDs...)
	for index := range view.Shares {
		share := &view.Shares[index].Share
		share.Status, share.AmountCents, share.RefundedCents = payments.StatusRefunded, 2500, refundedCents
	}
	return view
}

// TestPlanRefundedShareMessages checks who hears about a refunded share: the participant, and the
// payer when somebody else was paid for – and nobody if nothing went back for this person.
func TestPlanRefundedShareMessages(t *testing.T) {
	cases := []struct {
		name string
		view payments.MailPayment
		want []plannedPaymentMessage
	}{
		{"payer refunded for themselves", refundedView(2500, 1, 1), []plannedPaymentMessage{
			{Kind: kindEventPaymentRefunded, RecipientUserID: 1, ShareID: 100}}},
		{"somebody else was paid for", refundedView(2000, 1, 2), []plannedPaymentMessage{
			{Kind: kindEventPaymentRefunded, RecipientUserID: 2, ShareID: 100},
			{Kind: kindEventPaymentRefundedToPayer, RecipientUserID: 1, ShareID: 100}}},
		{"participant account deleted", refundedView(2500, 1, 0), []plannedPaymentMessage{
			{Kind: kindEventPaymentRefundedToPayer, RecipientUserID: 1, ShareID: 100}}},
		{"payer account deleted", refundedView(2500, 0, 2), []plannedPaymentMessage{
			{Kind: kindEventPaymentRefunded, RecipientUserID: 2, ShareID: 100}}},
		{"nothing went back for this person", refundedView(0, 1, 2), nil},
		{"no share", paymentView(1), nil},
	}
	for _, testCase := range cases {
		if got := planRefundedShareMessages(testCase.view); !slices.Equal(got, testCase.want) {
			t.Errorf("%s: got %+v, want %+v", testCase.name, got, testCase.want)
		}
	}
}

// TestRefundAmounts checks which amounts the messages name: what went back, and what was paid only if that is more. The
// received message is about the payment and never about a refund.
func TestRefundAmounts(t *testing.T) {
	cases := []struct {
		name                       string
		kind                       string
		recipientUserID            int64
		view                       payments.MailPayment
		wantAmount, wantPaidAmount string
	}{
		{"all of it, participant", kindEventPaymentRefunded, 2, refundedView(2500, 1, 2), "25,00\u00a0€", ""},
		{"a part, participant", kindEventPaymentRefunded, 2, refundedView(2000, 1, 2), "20,00\u00a0€", "25,00\u00a0€"},
		{"all of it, payer", kindEventPaymentRefundedToPayer, 1, refundedView(2500, 1, 2), "25,00\u00a0€", ""},
		{"a part, payer", kindEventPaymentRefundedToPayer, 1, refundedView(2000, 1, 2), "20,00\u00a0€", "25,00\u00a0€"},
	}
	for _, testCase := range cases {
		data, isCurrent := newEventPaymentData(testCase.kind, testCase.view, testCase.recipientUserID)
		if !isCurrent || data.Amount != testCase.wantAmount || data.PaidAmount != testCase.wantPaidAmount {
			t.Errorf("%s: current %v, amount %q, paid %q", testCase.name, isCurrent, data.Amount, data.PaidAmount)
		}
	}
	received := paymentView(1, 2)
	received.Shares[0].Share.AmountCents = 2500
	if data, isCurrent := newEventPaymentData(kindEventPaymentReceived, received, 2); !isCurrent || data.Amount != "25,00\u00a0€" || data.PaidAmount != "" {
		t.Errorf("received: current %v, amount %q, paid %q", isCurrent, data.Amount, data.PaidAmount)
	}
}

// TestPaymentMailTexts checks the words of the payment mails and push messages: who is named
// (and who is not), the neutral text without a name, and escaping of nicknames in the HTML part.
func TestPaymentMailTexts(t *testing.T) {
	const link = "https://lan.example.org/events/1"
	const markup = `<script>alert(1)</script>`
	composer := &mail.Service{}
	cases := []struct {
		name          string
		kind          string
		data          EventPaymentEmailData
		wantSubject   string
		wantInText    []string
		wantNotInText []string
	}{
		{"payer for two", kindEventPaymentCompleted, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "50,00 €", Link: link,
			People: []string{"anna", "bob " + markup}}, "Zahlung eingegangen: LAN", []string{"50,00 €", "anna, bob " + markup}, nil},
		{"payer alone", kindEventPaymentCompleted, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "25,00 €", Link: link,
			IsOnlyPayer: true, People: []string{"gast"}}, "Zahlung eingegangen: LAN",
			[]string{"deine Zahlung über 25,00 €", "Du bist jetzt als bezahlt eingetragen"}, []string{"bezahlt für:"}},
		{"received", kindEventPaymentReceived, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "25,00 €", Link: link,
			IsPaidByOther: true, Payer: "anna"}, "Dein Eintritt wurde bezahlt: LAN", []string{"anna hat deinen Eintritt"}, nil},
		{"received, payer gone", kindEventPaymentReceived, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "25,00 €", Link: link,
			IsPaidByOther: true}, "Dein Eintritt wurde bezahlt: LAN", []string{"Jemand hat deinen Eintritt"}, []string{"Bezahlt von"}},
		{"refunded to the payer's participant", kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "25,00 €",
			Link: link, IsPaidByOther: true, Payer: "anna"}, "Zahlung erstattet: LAN", []string{"Das Geld geht an anna zurück"}, nil},
		{"refunded to self", kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "25,00 €", Link: link},
			"Zahlung erstattet: LAN", []string{"Das Geld geht auf dem Weg zurück, auf dem du bezahlt hast"}, nil},
		{"refunded to payer", kindEventPaymentRefundedToPayer, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "25,00 €", Link: link,
			Participant: "bob"}, "Erstattung an dich: LAN", []string{"der Eintritt von bob über 25,00 €", "wurde von der Orga erstattet",
			"dein PayPal-Konto", "Betrag: 25,00 €\n"}, nil},
		{"a part refunded to self", kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "20,00 €", PaidAmount: "25,00 €", Link: link},
			"Zahlung erstattet: LAN", []string{"von deiner Zahlung über 25,00 € für das Event „LAN“ 20,00 € per PayPal erstattet", "Betrag: 20,00 € von 25,00 €"}, nil},
		{"a part refunded to the payer's participant", kindEventPaymentRefunded, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "20,00 €",
			PaidAmount: "25,00 €", Link: link, IsPaidByOther: true, Payer: "anna"}, "Zahlung erstattet: LAN",
			[]string{"von deinem Eintritt über 25,00 € für das Event „LAN“ 20,00 € per PayPal erstattet", "Betrag: 20,00 € von 25,00 €"}, nil},
		{"a part refunded to payer", kindEventPaymentRefundedToPayer, EventPaymentEmailData{Event: "LAN", Period: "x", Amount: "20,00 €", PaidAmount: "25,00 €",
			Link: link, Participant: "bob"}, "Erstattung an dich: LAN", []string{"vom Eintritt von bob über 25,00 € für das Event „LAN“ hat die Orga 20,00 € erstattet",
			"Betrag: 20,00 € von 25,00 €"}, nil},
	}
	for _, testCase := range cases {
		message, err := composer.Compose("gast@example.org", testCase.kind, testCase.data)
		if err != nil {
			t.Errorf("%s: %v", testCase.name, err)
			continue
		}
		if message.Subject != testCase.wantSubject {
			t.Errorf("%s: subject %q, want %q", testCase.name, message.Subject, testCase.wantSubject)
		}
		for _, want := range testCase.wantInText {
			if !strings.Contains(message.Text, want) {
				t.Errorf("%s: text lacks %q:\n%s", testCase.name, want, message.Text)
			}
		}
		for _, unwanted := range testCase.wantNotInText {
			if strings.Contains(message.Text, unwanted) || strings.Contains(message.HTML, unwanted) {
				t.Errorf("%s: mail must not contain %q", testCase.name, unwanted)
			}
		}
		if strings.Contains(message.HTML, markup) {
			t.Errorf("%s: nickname not escaped in the HTML part", testCase.name)
		}
	}
}
