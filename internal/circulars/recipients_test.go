// Unit tests of the recipient resolution (one mail per account) and the source input.

package circulars

import (
	"maps"
	"slices"
	"testing"
)

func TestPickRecipients(t *testing.T) {
	resolution := pickRecipients([]sourceMatch{
		{SourceID: 1, Kind: SourceRole, UserID: 10},
		{SourceID: 2, Kind: SourceTeam, UserID: 10},
		{SourceID: 3, Kind: SourceEvent, UserID: 10}, // event wins
		{SourceID: 4, Kind: SourceGroup, UserID: 11},
		{SourceID: 2, Kind: SourceTeam, UserID: 11}, // group wins over team
		{SourceID: 6, Kind: SourceRole, UserID: 12},
		{SourceID: 5, Kind: SourceRole, UserID: 12}, // the older source of two of a kind wins
		{SourceID: 2, Kind: SourceTeam, UserID: 9},
	})
	want := []Recipient{{UserID: 9, SourceID: 2}, {UserID: 10, SourceID: 3}, {UserID: 11, SourceID: 4}, {UserID: 12, SourceID: 5}}
	if !slices.Equal(resolution.Recipients, want) {
		t.Errorf("recipients: %v", resolution.Recipients)
	}
	if !maps.Equal(resolution.MatchedCounts, map[int64]int{1: 1, 2: 3, 3: 1, 4: 1, 5: 1, 6: 1}) {
		t.Errorf("matched: %v", resolution.MatchedCounts)
	}
	if !maps.Equal(resolution.AssignedCounts, map[int64]int{2: 1, 3: 1, 4: 1, 5: 1}) {
		t.Errorf("assigned: %v", resolution.AssignedCounts)
	}
}

func TestPickRecipientsEmpty(t *testing.T) {
	resolution := pickRecipients(nil)
	if len(resolution.Recipients) != 0 || len(resolution.MatchedCounts) != 0 {
		t.Errorf("not empty: %+v", resolution)
	}
}

func TestSourceInput(t *testing.T) {
	cases := []struct {
		name    string
		input   SourceInput
		isValid bool
	}{
		{"event", SourceInput{Kind: SourceEvent, EventID: 1, Statuses: []string{"paid"}}, true},
		{"event without status", SourceInput{Kind: SourceEvent, EventID: 1}, false},
		{"event with unknown status", SourceInput{Kind: SourceEvent, EventID: 1, Statuses: []string{"paid", "boss"}}, false},
		{"event without event", SourceInput{Kind: SourceEvent, Statuses: []string{"paid"}}, false},
		{"team", SourceInput{Kind: SourceTeam}, true},
		{"group", SourceInput{Kind: SourceGroup, GroupID: 2}, true},
		{"group without group", SourceInput{Kind: SourceGroup}, false},
		{"role", SourceInput{Kind: SourceRole, RoleID: 2}, true},
		{"role without role", SourceInput{Kind: SourceRole}, false},
		{"unknown kind", SourceInput{Kind: "everyone"}, false},
	}
	for _, testCase := range cases {
		input := testCase.input
		input.Normalize()
		if input.IsValid() != testCase.isValid {
			t.Errorf("%s: IsValid = %v", testCase.name, !testCase.isValid)
		}
	}
}

// Normalize orders the statuses, drops duplicates and clears what the kind does not use.
func TestSourceInputNormalize(t *testing.T) {
	input := SourceInput{Kind: SourceEvent, EventID: 3, Statuses: []string{"orga", "registered", "orga"}, GroupID: 4, RoleID: 5}
	input.Normalize()
	if !slices.Equal(input.Statuses, []string{"registered", "orga"}) || input.GroupID != 0 || input.RoleID != 0 {
		t.Errorf("event: %+v", input)
	}
	input = SourceInput{Kind: SourceTeam, EventID: 3, Statuses: []string{"paid"}}
	input.Normalize()
	if input.EventID != 0 || input.Statuses != nil {
		t.Errorf("team: %+v", input)
	}
}

func TestGroupInputValidate(t *testing.T) {
	for name, isValid := range map[string]bool{"Aufbau-Team": true, "": false, "a\nb": false} {
		if got := len((GroupInput{Name: name}).Validate()) == 0; got != isValid {
			t.Errorf("%q: valid = %v", name, got)
		}
	}
}
