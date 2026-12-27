package payments

// Unit tests without a database for the page "Clan-Anmeldung": reading and
// editing the list, the sum and where a failed start goes. The routes are covered by the
// integration tests (test/e2e/payments_others_page_test.go).

import (
	"errors"
	"slices"
	"testing"
)

// TestReadOthersPeople checks reading the list from the form: duplicates (ignoring case) and
// empty values go, the order stays, the last "is_self_included" counts and too many values are
// reported.
func TestReadOthersPeople(t *testing.T) {
	people, isTooLong := readOthersPeople(map[string][]string{
		"nickname":         {" Anna ", "bernd", "ANNA", "", "Clara"},
		"is_self_included": {"false", "true"},
	})
	if isTooLong || !slices.Equal(people.Nicknames, []string{"Anna", "bernd", "Clara"}) || !people.IsSelfIncluded {
		t.Errorf("list = %+v (isTooLong %v)", people, isTooLong)
	}
	people, _ = readOthersPeople(map[string][]string{"is_self_included": {"true", "false"}})
	if people.IsSelfIncluded {
		t.Error("an unticked checkbox (last value false) must leave the payer out")
	}
	people, _ = readOthersPeople(map[string][]string{})
	if people.IsSelfIncluded {
		t.Error("without the field the page does not include the payer")
	}

	many := make([]string, MaxNicknamesRead+1)
	for i := range many {
		many[i] = "person" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	people, isTooLong = readOthersPeople(map[string][]string{"nickname": many})
	if !isTooLong || len(people.Nicknames) != maxSharesPerPayment {
		t.Errorf("more than MaxNicknamesRead values: isTooLong %v, %d kept", isTooLong, len(people.Nicknames))
	}
}

// TestOthersPeopleCount checks the count of people, the full list and removing.
func TestOthersPeopleCount(t *testing.T) {
	people := othersPeople{Nicknames: []string{"Anna", "Bernd"}, IsSelfIncluded: true}
	if people.count() != 3 || people.isFull() {
		t.Errorf("count = %d, isFull = %v", people.count(), people.isFull())
	}
	people.Nicknames = make([]string, 9)
	if !people.isFull() {
		t.Error("nine others and the payer make ten: the list is full")
	}
	if people.IsSelfIncluded = false; people.isFull() {
		t.Error("nine people leave room for one more")
	}
	people = othersPeople{Nicknames: []string{"Anna", "Bernd"}}.withoutNickname("anna")
	if !slices.Equal(people.Nicknames, []string{"Bernd"}) {
		t.Errorf("after removing: %v", people.Nicknames)
	}
}

// TestAddCheckedRecipient checks which outcomes add a person and that every person who cannot
// be paid for gets the same notice.
func TestAddCheckedRecipient(t *testing.T) {
	people := othersPeople{Nicknames: []string{"Anna"}}
	added, notice := addCheckedRecipient(people, RecipientCheck{UserID: 5, Nickname: "Bernd", IsPayable: true})
	if notice != "" || !slices.Equal(added.Nicknames, []string{"Anna", "Bernd"}) {
		t.Errorf("payable: %v, notice %q", added.Nicknames, notice)
	}
	_, unknownNotice := addCheckedRecipient(people, RecipientCheck{})
	_, unpayableNotice := addCheckedRecipient(people, RecipientCheck{UserID: 6, Nickname: "Clara"})
	if unknownNotice == "" || unknownNotice != unpayableNotice {
		t.Errorf("unknown %q and not payable %q must give the same notice", unknownNotice, unpayableNotice)
	}
	_, selfNotice := addCheckedRecipient(people, RecipientCheck{UserID: 7, Nickname: "Me", IsSelf: true, IsPayable: true})
	if selfNotice == "" || selfNotice == unknownNotice {
		t.Errorf("own nickname: notice %q", selfNotice)
	}
	same, listedNotice := addCheckedRecipient(people, RecipientCheck{UserID: 8, Nickname: "ANNA", IsPayable: true})
	if listedNotice == "" || len(same.Nicknames) != 1 {
		t.Errorf("already listed: %v, notice %q", same.Nicknames, listedNotice)
	}
}

// TestNewOthersPageData checks the sum (people × entry fee), the seat warning and that the
// checkbox is dropped when the own entry fee cannot be paid.
func TestNewOthersPageData(t *testing.T) {
	facts := OthersFacts{EventID: 3, EntryFeeCents: 2500, FreeSeats: 2, IsOwnEntryPayable: true}
	data := newOthersPageData(facts, othersPeople{Nicknames: []string{"Anna", "Bernd"}, IsSelfIncluded: true}, "")
	if data.PeopleCount != 3 || data.TotalCents != 7500 || !data.IsOverFreeSeats {
		t.Errorf("data = %+v", data)
	}
	facts.IsOwnEntryPayable = false
	data = newOthersPageData(facts, othersPeople{Nicknames: []string{"Anna"}, IsSelfIncluded: true}, "")
	if data.IsSelfIncluded || data.PeopleCount != 1 || data.TotalCents != 2500 || data.IsOverFreeSeats {
		t.Errorf("without payable own entry fee: %+v", data)
	}
}

// TestErrorRedirectURL checks that errors about the people lead back to the page of the list and
// all others (and the button of the card, without nicknames) to the event page.
func TestErrorRedirectURL(t *testing.T) {
	testCases := []struct {
		err       error
		nicknames []string
		expected  string
	}{
		{&RecipientsUnavailableError{Nicknames: []string{"x"}}, []string{"x"}, "/events/4/payment/others"},
		{ErrTooManyPeople, []string{"x"}, "/events/4/payment/others"},
		{ErrTooManyLookups, []string{"x"}, "/events/4/payment/others"},
		{&NotEnoughSeatsError{PeopleCount: 3}, []string{"x"}, "/events/4/payment/others"},
		{ErrNoPeople, nil, "/events/4"},
		{ErrNotRegistered, nil, "/events/4"},
		{ErrPaymentPending, []string{"x"}, "/events/4"},
		{errors.New("other"), []string{"x"}, "/events/4"},
	}
	for _, testCase := range testCases {
		if got := errorRedirectURL(4, testCase.err, testCase.nicknames); got != testCase.expected {
			t.Errorf("%v: redirect = %q, want %q", testCase.err, got, testCase.expected)
		}
	}
}
