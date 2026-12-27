// Finding the accounts behind the nicknames a payer typed (recipients.go).

package payments

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"respawn/internal/textcheck"
	"respawn/web"
)

// recipientLookup is the answer of the database for one typed nickname.
type recipientLookup struct {
	TypedNickname  string // as typed (trimmed)
	UserID         int64  // 0 = no active account with this nickname
	StoredNickname string // the nickname of the account, "" without one
	// IsPayable: the account is registered for the event with status "registered" and holds no
	// pending or completed share.
	IsPayable bool
}

// displayNickname is the nickname to show the payer when this entry cannot be paid for: always what
// they typed (cut to the longest nickname), so an account reads like a name nobody has.
func (lookup recipientLookup) displayNickname() string {
	return web.TruncateRunes(textcheck.MakeStorable(lookup.TypedNickname), maxNicknameLength)
}

// lookUpRecipients finds the active accounts with the typed nicknames (ignoring case) and tells,
// per entry and in the order of the entries, whether the person can be paid for. Entries longer
// than a nickname can be, or with characters PostgreSQL refuses (NUL, broken UTF-8), belong to nobody
// and are never sent to the database. Each entry gets its own recipientLookup.
func (s *Store) lookUpRecipients(ctx context.Context, eventID int64, typedNicknames []string) ([]recipientLookup, error) {
	lookups := make([]recipientLookup, len(typedNicknames))
	var searchNicknames []string
	for i, typedNickname := range typedNicknames {
		lookups[i].TypedNickname = typedNickname
		if len([]rune(typedNickname)) <= maxNicknameLength && textcheck.IsStorable(typedNickname) {
			searchNicknames = append(searchNicknames, typedNickname)
		}
	}
	if len(searchNicknames) == 0 {
		return lookups, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT account.id, account.nickname,
		       COALESCE(attendee.status = 'registered', false) AND NOT EXISTS (
		           SELECT 1 FROM event_payment_shares share
		           WHERE share.event_id = $1 AND share.user_id = account.id AND share.status IN ('pending', 'completed')
		       ) AS is_payable
		FROM users account
		LEFT JOIN event_attendees attendee ON attendee.event_id = $1 AND attendee.user_id = account.id
		WHERE account.is_active AND lower(account.nickname) = ANY($2)`, eventID, lowercaseAll(searchNicknames))
	if err != nil {
		return nil, err
	}
	type account struct {
		userID    int64
		nickname  string
		isPayable bool
	}
	accounts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (account, error) {
		var found account
		err := row.Scan(&found.userID, &found.nickname, &found.isPayable)
		return found, err
	})
	if err != nil {
		return nil, err
	}
	accountsByLowerNickname := make(map[string]account, len(accounts))
	for _, found := range accounts {
		accountsByLowerNickname[strings.ToLower(found.nickname)] = found
	}
	for i := range lookups {
		if found, isFound := accountsByLowerNickname[strings.ToLower(lookups[i].TypedNickname)]; isFound {
			lookups[i].UserID, lookups[i].StoredNickname, lookups[i].IsPayable = found.userID, found.nickname, found.isPayable
		}
	}
	return lookups, nil
}

// lowercaseAll returns the lowercase version of every text.
func lowercaseAll(texts []string) []string {
	lowercaseTexts := make([]string, len(texts))
	for i, text := range texts {
		lowercaseTexts[i] = strings.ToLower(text)
	}
	return lowercaseTexts
}
