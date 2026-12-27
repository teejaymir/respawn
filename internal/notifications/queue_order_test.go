// Unit tests of the order of the claim and the lifetime of the kinds.

package notifications

import (
	"slices"
	"testing"
	"time"
)

// Personal notifications go before circular mails and news pushes, however long those wait already;
// the bulk kinds go among themselves by time and ID.
func TestCompareQueueOrder(t *testing.T) {
	early := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	late := early.Add(time.Hour)
	queue := []queuedMessage{
		{ID: 1, Kind: kindCircularMail, PreviousNextAttemptAt: early},
		{ID: 4, Kind: kindNextMatch, PreviousNextAttemptAt: late},
		{ID: 3, Kind: kindTicketAssigned, PreviousNextAttemptAt: early},
		{ID: 2, Kind: kindEventRegistered, PreviousNextAttemptAt: late},
		{ID: 5, Kind: kindCircularMail, PreviousNextAttemptAt: early},
		{ID: 6, Kind: kindNewsPublished, PreviousNextAttemptAt: early.Add(-time.Hour)},
		{ID: 7, Kind: kindNewsPublished, PreviousNextAttemptAt: early.Add(-time.Hour)},
	}
	slices.SortFunc(queue, compareQueueOrder)
	var order []int64
	for _, message := range queue {
		order = append(order, message.ID)
	}
	if !slices.Equal(order, []int64{3, 2, 4, 6, 7, 1, 5}) {
		t.Errorf("order: %v", order)
	}
}

func TestLifetimeOf(t *testing.T) {
	cases := map[string]time.Duration{
		kindNextMatch: 2 * time.Hour, kindChannelTournamentStarted: 2 * time.Hour,
		kindTicketStaffReply: 24 * time.Hour, kindEventRegistered: 24 * time.Hour, kindEventSeatChanged: 24 * time.Hour,
		kindCircularMail: 48 * time.Hour, kindNewsPublished: 24 * time.Hour, kindChannelNewsPublished: 24 * time.Hour, kindTournamentTeamDissolved: 24 * time.Hour,
		kindTournamentMemberRemoved: 24 * time.Hour, kindTournamentCaptainAssigned: 24 * time.Hour,
	}
	for kind, want := range cases {
		if got := lifetimeOf(kind); got != want {
			t.Errorf("lifetimeOf(%s) = %v, want %v", kind, got, want)
		}
	}
}

// TestNewsKinds checks the helpers of the news kinds: both are news, only the channel post is a
// channel post, only the push is bulk, and the topic of the push is news.
func TestNewsKinds(t *testing.T) {
	if !isNewsKind(kindNewsPublished) || !isNewsKind(kindChannelNewsPublished) || isNewsKind(kindNextMatch) {
		t.Error("isNewsKind")
	}
	if isChannelPostKind(kindNewsPublished) || !isChannelPostKind(kindChannelNewsPublished) {
		t.Error("isChannelPostKind")
	}
	if !isBulkKind(kindNewsPublished) || !isBulkKind(kindCircularMail) || isBulkKind(kindChannelNewsPublished) || isBulkKind(kindNextMatch) {
		t.Error("isBulkKind")
	}
	if topicOf(kindNewsPublished) != TopicNews {
		t.Errorf("topicOf = %q", topicOf(kindNewsPublished))
	}
	if (&emailDeliverer{}).isKindSwitchedOn(kindNewsPublished) {
		t.Error("news must never go by e-mail")
	}
}
