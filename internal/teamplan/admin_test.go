// Tests for small helpers of the admin page: the members that can still be
// signed up for a shift and reading a length in hours.

package teamplan

import (
	"slices"
	"testing"
)

// TestMembersNotIn checks that the assigned members drop out and the order of
// the remaining ones stays.
func TestMembersNotIn(t *testing.T) {
	lisa, chef, gast := Member{UserID: 1, Nickname: "Lisa"}, Member{UserID: 2, Nickname: "Chef"}, Member{UserID: 3, Nickname: "Gast"}
	testCases := []struct {
		description string
		members     []Member
		assigned    []Member
		expected    []Member
	}{
		{"nobody assigned", []Member{lisa, chef, gast}, nil, []Member{lisa, chef, gast}},
		{"one assigned, order stays", []Member{lisa, chef, gast}, []Member{chef}, []Member{lisa, gast}},
		{"all assigned", []Member{lisa, chef}, []Member{chef, lisa}, nil},
		{"assigned person no longer in the team", []Member{lisa}, []Member{gast}, []Member{lisa}},
		{"no team", nil, []Member{lisa}, nil},
	}
	for _, testCase := range testCases {
		if remaining := membersNotIn(testCase.members, testCase.assigned); !slices.Equal(remaining, testCase.expected) {
			t.Errorf("%s: %v, want %v", testCase.description, remaining, testCase.expected)
		}
	}
}

// TestParseDurationHours checks lengths with point and comma as well as invalid input.
func TestParseDurationHours(t *testing.T) {
	testCases := []struct {
		value     string
		expected  float64
		isInvalid bool
	}{
		{"4", 4, false},
		{"1,5", 1.5, false},
		{"0.25", 0.25, false},
		{"", 0, true},
		{"four", 0, true},
		{"1,5,5", 0, true},
	}
	for _, testCase := range testCases {
		durationHours := parseDurationHours(testCase.value)
		switch {
		case testCase.isInvalid && durationHours != nil:
			t.Errorf("parseDurationHours(%q) = %v, want nil", testCase.value, *durationHours)
		case !testCase.isInvalid && (durationHours == nil || *durationHours != testCase.expected):
			t.Errorf("parseDurationHours(%q) = %v, want %v", testCase.value, durationHours, testCase.expected)
		}
	}
}
