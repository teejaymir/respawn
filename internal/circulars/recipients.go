// Resolving the recipients of a circular mail: which accounts its sources stand for right now.
// An account in several sources gets one mail; it counts under the source with the highest
// priority, which the mail names as the reason (event before group before team before role).
// Accounts are not filtered here – who cannot be reached (locked, no confirmed address, topic
// off) is found out when sending, so the report can say why.

package circulars

import (
	"cmp"
	"slices"
)

// sourcePriority orders the kinds: the lower, the more it explains why somebody gets a mail.
var sourcePriority = map[string]int{SourceEvent: 0, SourceGroup: 1, SourceTeam: 2, SourceRole: 3}

// sourceMatch says that a source stands for an account.
type sourceMatch struct {
	SourceID int64
	Kind     string
	UserID   int64
}

// Recipient is an account a circular mail goes to, with the source it counts under.
type Recipient struct {
	UserID   int64
	SourceID int64
}

// Resolution is who the sources of a circular mail stand for.
type Resolution struct {
	Recipients     []Recipient   // every account once, ordered by user ID
	MatchedCounts  map[int64]int // accounts per source ID, overlaps included
	AssignedCounts map[int64]int // accounts counted under the source ID
}

// userIDs returns the accounts of the resolution, ascending.
func (resolution Resolution) userIDs() []int64 {
	userIDs := make([]int64, len(resolution.Recipients))
	for i, recipient := range resolution.Recipients {
		userIDs[i] = recipient.UserID
	}
	return userIDs
}

// pickRecipients removes duplicate accounts: each counts under the match with the highest
// priority, among equal kinds the oldest source (lowest ID).
func pickRecipients(matches []sourceMatch) Resolution {
	resolution := Resolution{MatchedCounts: map[int64]int{}, AssignedCounts: map[int64]int{}}
	best := map[int64]sourceMatch{}
	for _, match := range matches {
		resolution.MatchedCounts[match.SourceID]++
		current, isKnown := best[match.UserID]
		if !isKnown || compareMatches(match, current) < 0 {
			best[match.UserID] = match
		}
	}
	for userID, match := range best {
		resolution.Recipients = append(resolution.Recipients, Recipient{UserID: userID, SourceID: match.SourceID})
		resolution.AssignedCounts[match.SourceID]++
	}
	slices.SortFunc(resolution.Recipients, func(first, second Recipient) int { return cmp.Compare(first.UserID, second.UserID) })
	return resolution
}

// compareMatches orders by priority of the kind, then by source ID.
func compareMatches(first, second sourceMatch) int {
	return cmp.Or(cmp.Compare(sourcePriority[first.Kind], sourcePriority[second.Kind]), cmp.Compare(first.SourceID, second.SourceID))
}
