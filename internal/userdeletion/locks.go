package userdeletion

import (
	"respawn/internal/articles"
	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/events"
	"respawn/internal/news"
	"respawn/internal/payments"
	"respawn/internal/revisions"
	"respawn/internal/support"
	"respawn/internal/tournaments"
)

// locksBeforeAccount lock what other areas hold while they wait for the account. The order is the
// one of the whole application (see "Transaktionen und Sperren" in .claude/rules/database.md) and
// must not change; the account itself comes last. Each area writes its own SQL. All of them run
// a second time once the account is locked (auth.Store.DeleteUser).
var locksBeforeAccount = []auth.UserDeletionHook{
	payments.DetachForUserDeletionInTx,
	tournaments.LockForUserDeletionInTx,
	support.LockForUserDeletionInTx,
	// News and articles before their versions, as saving and deleting take them, and all before the circular
	// mails: deleting a post clears the reference of the circular mails made from it
	news.LockForUserDeletionInTx,
	articles.LockForUserDeletionInTx,
	revisions.LockForUserDeletionInTx,
	// Also clears what the circular mails refer to, because the deletion would write such a row twice
	circulars.DetachForUserDeletionInTx,
	events.LockAttendeesForUserDeletionInTx,
}
