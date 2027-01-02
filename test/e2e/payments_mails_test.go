//go:build e2e

package e2e

// Bereich „Zahlungs-Mails“: wer bei einer Zahlung für mehrere Personen welche Mail und welche
// Push-Nachricht bekommt (internal/notifications: event_payment_completed, …_received,
// …_refunded, …_refunded_to_payer) – vom Fake-PayPal über die Warteschlange bis zum Fake-SMTP
// und Fake-Push-Dienst. Läuft nach testPaymentsForOthers: PayPal ist an.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"respawn/internal/mail/mailtest"
	"respawn/internal/paypal/paypaltest"
)

// testPaymentMails prüft die Benachrichtigungen über Zahlungen für andere: Käufer, Empfänger,
// Erstatten, überholte Nachrichten, Push, die Admin-Liste und das Escaping von Nicknames. Eigene
// Konten (Präfix Pm) und Events; Mailserver an und am Ende wieder aus.
func (s *suite) testPaymentMails(t *testing.T) {
	admin, fake := s.adminClient, s.paypalFake
	ctx := context.Background()
	runNotifications := func() { s.application.RunNotificationTasks(ctx, s.appLogger) }
	fake.SetCaptureOutcome(paypaltest.OutcomeCompleted)

	// ---------- Mailserver auf Fake-SMTP ----------
	mailFake, err := mailtest.NewServer(mailtest.Options{})
	if err != nil {
		t.Fatalf("fake-smtp starten: %v", err)
	}
	defer mailFake.Close()
	mailForm := formValues("host", mailFake.Host(), "port", strconv.Itoa(mailFake.Port()), "encryption", "none",
		"from_address", "respawn@respawn.test", "from_name", "Respawn E2E")
	mailForm.Set("is_enabled", "on")
	s.check(t, "Mailserver an", "/admin/settings/mail", admin.postHTMX(t, "/admin/settings/mail", mailForm).header("HX-Redirect"))
	defer func() {
		mailForm.Del("is_enabled")
		admin.postHTMX(t, "/admin/settings/mail", mailForm)
	}()
	runNotifications() // Grundlinie

	// ---------- Hilfen ----------
	const fee = "25,00 €"
	eventID := s.createEvent(t, "Mailparty 2030", "max_participants=50&min_age=0&max_tournament_tokens=0&entry_fee=25")
	requireID(t, "mailparty", eventID)
	eventURL := discordPublicURL + "/events/" + eventID
	newConfirmed := func(nickname string) (payer, string) {
		member := s.newPayer(t, nickname)
		s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", member.userID)
		return member, strings.ToLower(nickname) + "@zahlung.example.org"
	}
	// paymentMails liefert die Mails über Zahlungen an email (ohne Bestätigungen der Anmeldung)
	paymentMails := func(email string) []mailtest.Message {
		var found []mailtest.Message
		for _, message := range mailFake.MessagesTo(email) {
			subject := message.Header("Subject")
			if strings.HasPrefix(subject, "Zahlung ") || strings.HasPrefix(subject, "Dein Eintritt wurde bezahlt") ||
				strings.HasPrefix(subject, "Erstattung an dich") {
				found = append(found, message)
			}
		}
		return found
	}
	subjects := func(email string) string {
		var all []string
		for _, message := range paymentMails(email) {
			all = append(all, message.Header("Subject"))
		}
		return strings.Join(all, "|")
	}
	lastText := func(email string) string {
		mails := paymentMails(email)
		if len(mails) == 0 {
			return ""
		}
		return mails[len(mails)-1].Text()
	}
	pay := func(buyer payer, form url.Values) string {
		t.Helper()
		_, orderID := s.startPaymentWithForm(t, buyer, eventID, form)
		if orderID == "" {
			t.Fatalf("keine order für den start der zahlung")
		}
		returnPath := s.approveAtPayPal(t, buyer, orderID)
		if returnPath == "" {
			t.Fatalf("rückweg fehlt für order %s", orderID)
		}
		buyer.client.get(t, returnPath)
		return orderID
	}
	refund := func(member payer) string {
		return admin.postHTMX(t, "/management/events/"+eventID+"/attendees/"+member.userID+"/refund", nil).code()
	}
	completedHeader := "Zahlung eingegangen: Mailparty 2030"
	receivedHeader := "Dein Eintritt wurde bezahlt: Mailparty 2030"
	refundedHeader := "Zahlung erstattet: Mailparty 2030"
	toPayerHeader := "Erstattung an dich: Mailparty 2030"

	// ---------- (1) Käufer nicht angemeldet bezahlt für zwei Personen ----------
	buyer1, buyer1Email := newConfirmed("PmKaeufer1")
	anna, annaEmail := newConfirmed("PmAnna")
	berta, bertaEmail := newConfirmed("PmBerta")
	s.attend(t, anna, eventID)
	s.attend(t, berta, eventID)
	order1 := pay(buyer1, formValues("is_self_included", "false", "nickname", "PmAnna", "nickname", "PmBerta"))
	s.check(t, "(1) Zahlung abgeschlossen, beide bezahlt", "completed|PmAnna=paid,PmBerta=paid",
		s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", order1)+"|"+s.attendeeStatuses(t, eventID, "PmAnna", "PmBerta"))
	runNotifications()
	buyerText := lastText(buyer1Email)
	s.check(t, "(1) Käufer: genau eine Mail „eingegangen“ mit Summe und beiden Nicknames, absolutem Link", "1|"+completedHeader+"|1|1|1|1",
		strconv.Itoa(len(paymentMails(buyer1Email)))+"|"+subjects(buyer1Email)+"|"+has(buyerText, "50,00 €")+"|"+
			has(buyerText, "PmAnna, PmBerta")+"|"+has(buyerText, eventURL)+"|"+has(paymentMails(buyer1Email)[0].HTML(), `href="`+eventURL+`"`))
	annaText, bertaText := lastText(annaEmail), lastText(bertaEmail)
	s.check(t, "(1) Anna: genau eine Mail „Dein Eintritt wurde bezahlt“, nennt den Käufer und nicht Berta", "1|"+receivedHeader+"|1|1|0|1",
		strconv.Itoa(len(paymentMails(annaEmail)))+"|"+subjects(annaEmail)+"|"+has(annaText, "PmKaeufer1 hat deinen Eintritt")+"|"+has(annaText, fee)+"|"+
			has(annaText, "PmBerta")+"|"+has(annaText, eventURL))
	s.check(t, "(1) Berta: genau eine Mail, nennt den Käufer und nicht Anna", "1|"+receivedHeader+"|1|0",
		strconv.Itoa(len(paymentMails(bertaEmail)))+"|"+subjects(bertaEmail)+"|"+has(bertaText, "PmKaeufer1")+"|"+has(bertaText, "PmAnna"))
	runNotifications()
	s.check(t, "(1) zweiter Lauf versendet nichts doppelt", "1|1|1", strconv.Itoa(len(paymentMails(buyer1Email)))+"|"+
		strconv.Itoa(len(paymentMails(annaEmail)))+"|"+strconv.Itoa(len(paymentMails(bertaEmail))))

	// ---------- (2) Käufer angemeldet bezahlt selbst und zwei andere ----------
	buyer2, buyer2Email := newConfirmed("PmKaeufer2")
	carl, carlEmail := newConfirmed("PmCarl")
	dora, doraEmail := newConfirmed("PmDora")
	for _, member := range []payer{buyer2, carl, dora} {
		s.attend(t, member, eventID)
	}
	order2 := pay(buyer2, formValues("nickname", "PmCarl", "nickname", "PmDora"))
	s.check(t, "(2) alle drei bezahlt", "completed|PmCarl=paid,PmDora=paid,PmKaeufer2=paid",
		s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", order2)+"|"+s.attendeeStatuses(t, eventID, "PmKaeufer2", "PmCarl", "PmDora"))
	runNotifications()
	s.check(t, "(2) Käufer: genau eine Mail „eingegangen“ (kein „bezahlt von“ an sich selbst) mit 75,00 € und allen drei", "1|"+completedHeader+"|1|1",
		strconv.Itoa(len(paymentMails(buyer2Email)))+"|"+subjects(buyer2Email)+"|"+has(lastText(buyer2Email), "75,00 €")+"|"+
			has(lastText(buyer2Email), "PmCarl, PmDora, PmKaeufer2"))
	s.check(t, "(2) Carl und Dora: je eine Mail „bezahlt“ mit dem Käufer", "1|1|1|1", strconv.Itoa(len(paymentMails(carlEmail)))+"|"+
		strconv.Itoa(len(paymentMails(doraEmail)))+"|"+has(lastText(carlEmail), "PmKaeufer2 hat deinen Eintritt")+"|"+has(lastText(doraEmail), "PmKaeufer2"))

	// ---------- (3) Einzelzahlung: Text wie bisher ----------
	single, singleEmail := newConfirmed("PmEinzeln")
	s.attend(t, single, eventID)
	pay(single, nil)
	runNotifications()
	s.check(t, "(3) Einzelzahlung: Betreff und Text unverändert", "1|"+completedHeader+"|1|1|0",
		strconv.Itoa(len(paymentMails(singleEmail)))+"|"+subjects(singleEmail)+"|"+has(lastText(singleEmail), "deine Zahlung über "+fee)+"|"+
			has(lastText(singleEmail), "Du bist jetzt als bezahlt eingetragen.")+"|"+has(lastText(singleEmail), "bezahlt für"))

	// ---------- (4) Orga erstattet einen der Empfänger ----------
	s.check(t, "(4) Erstatten (Anna): 200", "200", refund(anna))
	runNotifications()
	s.check(t, "(4) Anna: „Zahlung erstattet“ nach „bezahlt“, das Geld geht an den Käufer", receivedHeader+"|"+refundedHeader+"|1|1",
		subjects(annaEmail)+"|"+has(lastText(annaEmail), "Das Geld geht an PmKaeufer1 zurück")+"|"+
			has(lastText(annaEmail), "Deine Anmeldung gilt jetzt wieder als nicht bezahlt"))
	s.check(t, "(4) Käufer: „Erstattung an dich“ mit Anna und PayPal-Konto, ohne Berta", completedHeader+"|"+toPayerHeader+"|1|1|0",
		subjects(buyer1Email)+"|"+has(lastText(buyer1Email), "der Eintritt von PmAnna")+"|"+has(lastText(buyer1Email), "dein PayPal-Konto")+"|"+
			has(lastText(buyer1Email), "PmBerta"))
	s.check(t, "(4) Berta bekommt nichts, bleibt bezahlt; Anna wieder angemeldet; Zahlung bleibt abgeschlossen", "1|PmAnna=registered,PmBerta=paid|completed",
		strconv.Itoa(len(paymentMails(bertaEmail)))+"|"+s.attendeeStatuses(t, eventID, "PmAnna", "PmBerta")+"|"+
			s.queryText(t, "SELECT status FROM event_payments WHERE paypal_order_id=$1", order1))

	// ---------- (5) Käufer = Teilnehmer wird erstattet ----------
	s.check(t, "(5) Erstatten (Käufer 2 selbst): 200", "200", refund(buyer2))
	runNotifications()
	s.check(t, "(5) Käufer 2: eine neue Mail „erstattet“ wie bisher, keine „Erstattung an dich“", completedHeader+"|"+refundedHeader+"|1|0",
		subjects(buyer2Email)+"|"+has(lastText(buyer2Email), "Das Geld geht auf dem Weg zurück, auf dem du bezahlt hast")+"|"+
			has(lastText(buyer2Email), "Erstattung an dich"))
	s.check(t, "(5) Carl und Dora bekommen nichts Neues", "1|1", strconv.Itoa(len(paymentMails(carlEmail)))+"|"+strconv.Itoa(len(paymentMails(doraEmail))))

	// ---------- (6) überholt: erstattet, bevor „bezahlt“ hinausging; (7) Push ----------
	buyer3, buyer3Email := newConfirmed("PmKaeufer3")
	quirin, quirinEmail := newConfirmed("PmQuirin")
	rosa, rosaEmail := newConfirmed("PmRosa")
	s.attend(t, quirin, eventID)
	s.attend(t, rosa, eventID)
	device := s.pushFake.NewDevice()
	if code := rosa.client.postHTMX(t, "/account/push/subscriptions", formValues("endpoint", device.Endpoint, "p256dh", device.PublicKey,
		"auth", device.AuthSecret)).code(); code != "204" {
		t.Fatalf("push-gerät anmelden: %s", code)
	}
	order3 := pay(buyer3, formValues("is_self_included", "false", "nickname", "PmQuirin", "nickname", "PmRosa"))
	s.check(t, "(6) Quirin sofort erstattet", "200", refund(quirin))
	runNotifications()
	s.check(t, "(6) Quirins „bezahlt“ ist überholt und wurde nicht gesendet, nur „erstattet“", "outdated|"+refundedHeader,
		s.queryText(t, `SELECT dropped_reason FROM notification_messages WHERE channel='email' AND kind='event_payment_received'
			AND recipient_user_id=$1`, quirin.userID)+"|"+subjects(quirinEmail))
	s.check(t, "(6) Käufer: „eingegangen“ (Zahlung ist noch bezahlt) und „Erstattung an dich“; Rosa: „bezahlt“", completedHeader+"|"+toPayerHeader+"|"+receivedHeader,
		subjects(buyer3Email)+"|"+subjects(rosaEmail))
	// Eine Nachricht ohne Verweis (Zeile aus der Zeit vor dem Umbau) gilt als überholt
	s.exec(t, `INSERT INTO notification_messages (channel, kind, recipient_user_id, event_id, created_at, expires_at, next_attempt_at)
		VALUES ('email', 'event_payment_completed', $1, $2, now(), now() + interval '1 day', now())`, buyer3.userID, eventID)
	runNotifications()
	s.check(t, "(6) Zeile ohne Zahlungs-ID: überholt, keine weitere Mail", "outdated|2",
		s.queryText(t, `SELECT dropped_reason FROM notification_messages WHERE channel='email' AND kind='event_payment_completed'
			AND recipient_user_id=$1 AND event_payment_id IS NULL`, buyer3.userID)+"|"+strconv.Itoa(len(paymentMails(buyer3Email))))
	// Push: Rosa hat ein Gerät und bekommt „Dein Eintritt wurde bezahlt“
	pushMessages := s.pushFake.MessagesFor(device.ID)
	s.check(t, "(7) Push an Rosa: Titel, Käufer im Text, Link auf das Event", "1|Dein Eintritt wurde bezahlt|1|/events/"+eventID, func() string {
		if len(pushMessages) == 0 {
			return "0"
		}
		last := pushMessages[len(pushMessages)-1]
		return strconv.Itoa(len(pushMessages)) + "|" + last.Title + "|" + has(last.Body, "PmKaeufer3 hat deinen Eintritt") + "|" + last.URL
	}())
	s.check(t, "(6) Bestand: Order 3 hat zwei Anteile, einer erstattet", "PmQuirin:refunded:,PmRosa:completed:", s.sharesOfOrder(t, order3))

	// ---------- (8) Admin → E-Mail → Nachrichten ----------
	mailPage := admin.get(t, "/admin/settings/mail/messages").Body
	s.check(t, "(8) Nachrichtenliste: Beschriftungen der neuen Arten und überholt-Text", "1|1|1|1|1", has(mailPage, "Eintritt bezahlt (von anderem)")+"|"+
		has(mailPage, "Erstattung an Zahler")+"|"+has(mailPage, "Zahlung eingegangen")+"|"+has(mailPage, "Zahlung erstattet")+"|"+
		has(mailPage, "überholt (Zahlung inzwischen geändert)"))

	// ---------- (9) Nicknames mit Markup erscheinen nur escaped ----------
	markupNickname := "PmX<i>Zahler</i>"
	markupEmail := "pmxzahler@zahlung.example.org"
	s.registerPlayer(t, markupNickname, markupEmail)
	markupUserID := s.queryText(t, "SELECT id FROM users WHERE email=$1", markupEmail)
	requireID(t, "markup-konto", markupUserID)
	s.exec(t, "UPDATE users SET email_confirmed_at = now() WHERE id=$1", markupUserID)
	markupBuyer := payer{client: s.loginPlayer(t, markupEmail), userID: markupUserID}
	target, targetEmail := newConfirmed("PmZiel")
	s.attend(t, target, eventID)
	pay(markupBuyer, formValues("is_self_included", "false", "nickname", "PmZiel"))
	runNotifications()
	htmlMail := ""
	if mails := paymentMails(targetEmail); len(mails) > 0 {
		htmlMail = mails[len(mails)-1].HTML()
	}
	s.check(t, "(9) Nickname mit Markup: im HTML-Teil escaped, im Text wie getippt", "0|1|1", has(htmlMail, "<i>Zahler</i>")+"|"+
		has(htmlMail, "PmX&lt;i&gt;Zahler&lt;/i&gt;")+"|"+has(lastText(targetEmail), markupNickname))

	// ---------- (10) In PayPal erstattet, mit Abzug: beide Mails nennen beide Beträge ----------
	buyer4, buyer4Email := newConfirmed("PmKaeufer4")
	sven, svenEmail := newConfirmed("PmSven")
	s.attend(t, sven, eventID)
	order4 := pay(buyer4, formValues("is_self_included", "false", "nickname", "PmSven"))
	s.refundOutside(t, order4, "20.00")
	s.check(t, "(10) 20 € von 25 € eingetragen", "/management/events/"+eventID+"/payments", s.record(t, order4, sven.userID, "20").header("HX-Redirect"))
	runNotifications()
	s.check(t, "(10) Sven: „Zahlung erstattet“ mit beiden Beträgen", "1|1", has(subjects(svenEmail), refundedHeader)+"|"+
		has(lastText(svenEmail), "Betrag: "+euros("20,00")+" von "+euros("25,00")))
	s.check(t, "(10) Käufer: „Erstattung an dich“ mit beiden Beträgen", "1|1", has(subjects(buyer4Email), toPayerHeader)+"|"+
		has(lastText(buyer4Email), "Betrag: "+euros("20,00")+" von "+euros("25,00")))

	// ---------- (11) Erst wird das Event frei, dann kommt das Geld zurück: Die Mail macht niemandem Sorgen um die Anmeldung ----------
	const notPaidText, freeText = "Deine Anmeldung gilt jetzt wieder als nicht bezahlt.", "Das Event kostet inzwischen keinen Eintritt mehr. Bist du angemeldet, bleibst du es"
	s.check(t, "(11) Mit Eintritt: „wieder nicht bezahlt“", "1|0", has(lastText(svenEmail), notPaidText)+"|"+has(lastText(svenEmail), freeText))
	lastHTML := func(email string) string {
		mails := paymentMails(email)
		return mails[len(mails)-1].HTML()
	}
	nora, noraEmail := newConfirmed("PmNora")
	s.attend(t, nora, eventID)
	pay(nora, nil)
	s.exec(t, "UPDATE events SET entry_fee_cents = 0 WHERE id = $1", eventID)
	s.check(t, "(11) Nora beim freien Event erstattet", "200", s.adminClient.postHTMX(t, "/management/events/"+eventID+"/attendees/"+nora.userID+"/refund", nil).code())
	runNotifications()
	s.check(t, "(11) Frei geworden: Die Anmeldung bleibt, kein „nicht bezahlt“, in Text und HTML", "1|1|0|1|0", has(subjects(noraEmail), refundedHeader)+"|"+
		has(lastText(noraEmail), freeText)+"|"+has(lastText(noraEmail), notPaidText)+"|"+has(lastHTML(noraEmail), freeText)+"|"+has(lastHTML(noraEmail), notPaidText))
}
