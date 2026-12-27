package attendance

// Tests for the rules about the registration status.

import "testing"

// TestIsEligibleForTournament checks the tournament eligibility per registration status.
func TestIsEligibleForTournament(t *testing.T) {
	if !IsEligibleForTournament(StatusPaid, false) || IsEligibleForTournament(StatusOrga, false) ||
		!IsEligibleForTournament(StatusOrga, true) || IsEligibleForTournament(StatusRegistered, true) ||
		IsEligibleForTournament("", true) {
		t.Error("IsEligibleForTournament wrong")
	}
}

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

// TestSeatRules checks who may hold a seat and who picks it themselves.
func TestSeatRules(t *testing.T) {
	for _, status := range Statuses {
		isHolding := CanHoldSeat(status)
		if isHolding != (status == StatusPaid || status == StatusOrga) {
			t.Errorf("CanHoldSeat(%q) = %v", status, isHolding)
		}
		if CanChooseOwnSeat(status) != (status == StatusPaid) {
			t.Errorf("CanChooseOwnSeat(%q) wrong", status)
		}
	}
	for _, status := range SeatHoldingStatuses {
		if !CanHoldSeat(status) {
			t.Errorf("%q in SeatHoldingStatuses, but CanHoldSeat false", status)
		}
	}
	if CanHoldSeat("") || CanChooseOwnSeat("") {
		t.Error("empty status may hold a seat")
	}
}
