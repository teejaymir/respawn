package attendance

// Tests for the rules about the registration status.

import "testing"

// TestIsKnownStatus checks valid and invalid values.
func TestIsKnownStatus(t *testing.T) {
	for _, status := range Statuses {
		if !IsKnownStatus(status) {
			t.Errorf("%q not recognized", status)
		}
	}
	if IsKnownStatus("") || IsKnownStatus("Orga") {
		t.Error("invalid status recognized")
	}
}

// TestStatusLabel checks the labels.
func TestStatusLabel(t *testing.T) {
	if StatusLabel(StatusRegistered) != "angemeldet" || StatusLabel(StatusPaid) != "bezahlt" || StatusLabel(StatusOrga) != "Orga" {
		t.Error("StatusLabel wrong")
	}
}

// TestRules checks every status in every kind of event, also somebody who is not registered ("").
func TestRules(t *testing.T) {
	type allowed struct{ takesPlace, canPlay, canChooseOwnSeat, canHoldSeat bool }
	everything := allowed{true, true, true, true}
	tests := []struct {
		name     string
		rules    Rules
		byStatus map[string]allowed
	}{
		{"with entry fee", Rules{}, map[string]allowed{
			"": {}, "unknown": {}, StatusRegistered: {}, StatusPaid: everything, StatusOrga: {canHoldSeat: true}}},
		{"with entry fee, orga plays", Rules{CanOrgaJoinTournaments: true}, map[string]allowed{
			"": {}, "unknown": {}, StatusRegistered: {}, StatusPaid: everything, StatusOrga: {canPlay: true, canHoldSeat: true}}},
		{"free", Rules{IsFree: true}, map[string]allowed{
			"": {}, "unknown": {}, StatusRegistered: everything, StatusPaid: everything, StatusOrga: {canHoldSeat: true}}},
		{"free, orga plays", Rules{IsFree: true, CanOrgaJoinTournaments: true}, map[string]allowed{
			"": {}, "unknown": {}, StatusRegistered: everything, StatusPaid: everything, StatusOrga: {canPlay: true, canHoldSeat: true}}},
	}
	for _, test := range tests {
		for status, want := range test.byStatus {
			got := allowed{test.rules.TakesPlace(status), test.rules.CanPlay(status), test.rules.CanChooseOwnSeat(status), test.rules.CanHoldSeat(status)}
			if got != want {
				t.Errorf("%s, status %q: got %+v, want %+v", test.name, status, got, want)
			}
		}
	}
	if !IsFree(0) || IsFree(1) || IsFree(2500) {
		t.Error("IsFree wrong")
	}
}
