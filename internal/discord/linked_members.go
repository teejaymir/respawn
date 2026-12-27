// Which accounts are linked with Discord and on the server, kept in memory: the server card (server_card.go)
// picks its button from it on every page view.

package discord

import (
	"context"
	"sync"
)

// linkedMemberStates remembers per Respawn account whether it is linked with Discord and on the
// server, so the button of the card can be chosen without a database query per page view. It
// follows the same writes as the table discord_links (Service.SaveLink, Unlink and
// SetGuildMember are the only ways to change a link) and is read from the table again with every
// refresh of the card (Service.RefreshServerCard), which also drops accounts deleted together with
// their link (ON DELETE CASCADE) and picks up rows written around the service.
type linkedMemberStates struct {
	mutex sync.RWMutex
	// isGuildMemberByUserID has a key for every linked account; the value is whether it is on
	// the server.
	isGuildMemberByUserID map[int64]bool
	// changeCount counts the changes, so a reload from the database can tell that a link was
	// saved while it read (see replaceAllIfUnchanged).
	changeCount int
}

// replaceAll sets the states of all links (at the start).
func (states *linkedMemberStates) replaceAll(links []Link) {
	states.mutex.Lock()
	defer states.mutex.Unlock()
	states.replaceAllLocked(links)
}

// replaceAllLocked is replaceAll for a caller that holds the mutex.
func (states *linkedMemberStates) replaceAllLocked(links []Link) {
	isGuildMemberByUserID := make(map[int64]bool, len(links))
	for _, link := range links {
		isGuildMemberByUserID[link.UserID] = link.IsGuildMember
	}
	states.isGuildMemberByUserID = isGuildMemberByUserID
	states.changeCount++
}

// currentChangeCount returns how often the states changed so far – read before loading the links
// from the database, it tells replaceAllIfUnchanged whether a link was saved meanwhile.
func (states *linkedMemberStates) currentChangeCount() int {
	states.mutex.RLock()
	defer states.mutex.RUnlock()
	return states.changeCount
}

// replaceAllIfUnchanged sets the states of all links read from the database after the change
// count was changed — only if nothing changed since then: a link saved while the database was read
// is newer than what was read and must not be overwritten (the next reload corrects the rest).
func (states *linkedMemberStates) replaceAllIfUnchanged(changeCount int, links []Link) {
	states.mutex.Lock()
	defer states.mutex.Unlock()
	if states.changeCount == changeCount {
		states.replaceAllLocked(links)
	}
}

// set records that an account is linked and whether it is on the server.
func (states *linkedMemberStates) set(userID int64, isGuildMember bool) {
	states.mutex.Lock()
	defer states.mutex.Unlock()
	if states.isGuildMemberByUserID == nil {
		states.isGuildMemberByUserID = map[int64]bool{}
	}
	states.isGuildMemberByUserID[userID] = isGuildMember
	states.changeCount++
}

// remove records that an account is not linked any more.
func (states *linkedMemberStates) remove(userID int64) {
	states.mutex.Lock()
	defer states.mutex.Unlock()
	delete(states.isGuildMemberByUserID, userID)
	states.changeCount++
}

// get returns whether the account is linked and, if so, whether it is on the server.
func (states *linkedMemberStates) get(userID int64) (isGuildMember, isLinked bool) {
	states.mutex.RLock()
	defer states.mutex.RUnlock()
	isGuildMember, isLinked = states.isGuildMemberByUserID[userID]
	return isGuildMember, isLinked
}

// reloadLinkedMembers reads all links from the database into the in-memory states; a link saved
// while it reads wins (see linkedMemberStates.replaceAllIfUnchanged). Without a database (unit
// tests) nothing happens.
func (s *Service) reloadLinkedMembers(ctx context.Context) {
	if s.store == nil {
		return
	}
	changeCount := s.linkedMembers.currentChangeCount()
	links, err := s.store.ListLinks(ctx)
	if err != nil {
		s.logServerCardFailure(ctx, "discord server card could not read the links", err)
		return
	}
	s.linkedMembers.replaceAllIfUnchanged(changeCount, links)
}
