//go:build e2e

package e2e

// Bereich „Zahlungen“, Teil Namen (Issue #220): Zahlt jemand für andere, verrät die Absage nichts über fremde Konten.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// testPaymentTypedNames prüft, dass eine Absage die Namen so nennt, wie der Zahler sie eingegeben hat: Die gespeicherte
// Schreibweise verriete, dass es das Konto gibt.
func (s *suite) testPaymentTypedNames(t *testing.T) {
	const refusal = "Für diese Personen kann nicht bezahlt werden – nicht angemeldet oder schon bezahlt: "
	eventID := s.createEvent(t, "Namenparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "namenparty", eventID)
	buyer, leaving, staying := s.newPayer(t, "NameKaeufer"), s.newPayer(t, "NameGeht"), s.newPayer(t, "NameBleibt")
	s.newPayer(t, "NameOhne")
	s.attend(t, leaving, eventID)
	s.attend(t, staying, eventID)
	start := func(form url.Values) string {
		refused := buyer.client.postHTMX(t, "/events/"+eventID+"/payment", form)
		return refused.code() + " " + refused.Body
	}

	// 1. Ein Konto ohne Anmeldung und ein Name ohne Konto lesen sich gleich
	s.check(t, "Absage nennt die eingegebenen Namen", "409 "+refusal+"nameohne, nameniemand. Es wurde nichts abgebucht.",
		strings.TrimSpace(start(url.Values{"nickname": {"nameohne", "nameniemand"}, "is_self_included": {"false"}})))

	// 2. Die Anmeldung verschwindet zwischen Suche und Sperre: Die zweite Prüfung nennt ebenfalls den eingegebenen Namen,
	//    dazu den Käufer selbst, der nicht angemeldet ist; alphabetisch
	leavingID, err := strconv.ParseInt(leaving.userID, 10, 64)
	if err != nil {
		t.Fatalf("konto-id: %v", err)
	}
	refused := s.duringDeletion(t, "DELETE FROM event_attendees WHERE user_id = $1", leavingID, lockSide{"Zahlung für andere", func(context.Context) string {
		return start(url.Values{"nickname": {"namegeht", "namebleibt"}, "is_self_included": {"true"}})
	}})
	s.check(t, "Absage nach dem Sperren nennt die eingegebenen Namen", "409 "+refusal+"namegeht, NameKaeufer. Es wurde nichts abgebucht.", strings.TrimSpace(refused))
}

// testPaymentUnstorableNames prüft Namen mit Zeichen, die PostgreSQL ablehnt: Sie gehören zu keinem Konto und sind kein
// interner Fehler.
func (s *suite) testPaymentUnstorableNames(t *testing.T) {
	eventID := s.createEvent(t, "Zeichenparty 2030", "max_participants=10&min_age=0&max_tournament_tokens=0&entry_fee=10")
	requireID(t, "zeichenparty", eventID)
	buyer := s.newPayer(t, "ZeichenKaeufer")
	for _, unstorable := range []string{"Null\x00Byte", "Kaputt\xffUTF"} {
		refused := buyer.client.postHTMX(t, "/events/"+eventID+"/payment", url.Values{"nickname": {unstorable}, "is_self_included": {"false"}})
		s.check(t, "Start mit "+strconv.Quote(unstorable), "409|1", refused.code()+"|"+has(refused.Body, "Für diese Personen kann nicht bezahlt werden"))
		added := buyer.client.postHTMX(t, "/events/"+eventID+"/payment/others", url.Values{"new_nickname": {unstorable}})
		s.check(t, "Hinzufügen mit "+strconv.Quote(unstorable), "200|1", added.code()+"|"+has(added.Body, "Für diesen Namen kann nicht bezahlt werden"))
	}
}
