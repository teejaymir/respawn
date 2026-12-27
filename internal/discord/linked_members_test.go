package discord

import "testing"

// TestLinkedMemberStates checks the in-memory link states: set, replace, remove.
func TestLinkedMemberStates(t *testing.T) {
	var states linkedMemberStates
	if _, isLinked := states.get(1); isLinked {
		t.Error("a fresh state knows a link")
	}
	states.set(1, true)
	states.set(2, false)
	if isMember, isLinked := states.get(1); !isMember || !isLinked {
		t.Errorf("get(1) = %v, %v", isMember, isLinked)
	}
	if isMember, isLinked := states.get(2); isMember || !isLinked {
		t.Errorf("get(2) = %v, %v", isMember, isLinked)
	}
	states.remove(1)
	if _, isLinked := states.get(1); isLinked {
		t.Error("a removed link is still known")
	}
	states.replaceAll([]Link{{UserID: 3, IsGuildMember: true}})
	if _, isLinked := states.get(2); isLinked {
		t.Error("replaceAll kept an old link")
	}
	if isMember, isLinked := states.get(3); !isMember || !isLinked {
		t.Errorf("get(3) after replaceAll = %v, %v", isMember, isLinked)
	}

	// A reload from the database replaces the states – unless a link was saved while it read
	changeCount := states.currentChangeCount()
	states.replaceAllIfUnchanged(changeCount, []Link{{UserID: 4}})
	if _, isLinked := states.get(3); isLinked {
		t.Error("an unchanged reload did not replace the states")
	}
	changeCount = states.currentChangeCount()
	states.set(5, true) // saved while the database was read
	states.replaceAllIfUnchanged(changeCount, []Link{{UserID: 6}})
	if _, isLinked := states.get(5); !isLinked {
		t.Error("a reload that read before a save overwrote the saved link")
	}
	if _, isLinked := states.get(6); isLinked {
		t.Error("a stale reload was applied")
	}
}
