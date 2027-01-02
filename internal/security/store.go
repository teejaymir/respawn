// Database access for the security incidents and for the checks of the instance (published credentials, shared address).

package security

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store encapsulates all SQL queries of the package.
type Store struct {
	db *pgxpool.Pool
}

// newStore creates a store on the shared connection pool.
func newStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// ---------- Writing ----------

// insertIncident stores an incident with cleaned texts. The account is the given one (if it still
// exists) or the one the typed e-mail address belongs to.
func (s *Store) insertIncident(ctx context.Context, incident newIncident) error {
	accountEmail := ""
	subject := cleanText(incident.Subject, maxSubjectLength)
	if incident.isSubjectEmail() {
		accountEmail = subject
	}
	_, err := s.db.Exec(ctx, `
		INSERT INTO security_incidents (occurred_at, kind, client_network, user_id, unblocked_by_user_id, subject, detail, suppressed_count)
		VALUES ($1, $2, $3,
		        COALESCE((SELECT id FROM users WHERE id = $4), (SELECT id FROM users WHERE $5 <> '' AND lower(email) = lower($5))),
		        (SELECT id FROM users WHERE id = $6), $7, $8, $9)`,
		incident.OccurredAt, string(incident.Kind), cleanText(incident.ClientNetwork, maxClientNetworkLength), incident.UserID, accountEmail,
		incident.UnblockedByUserID, subject, cleanText(incident.Detail, maxDetailLength), incident.SuppressedCount)
	return err
}

// addSuppressed adds count incidents of a kind that were not stored to the row of the running
// hour, or starts a new row.
func (s *Store) addSuppressed(ctx context.Context, kind Kind, count int) error {
	now := time.Now()
	updated, err := s.db.Exec(ctx, `
		UPDATE security_incidents SET suppressed_count = suppressed_count + $1
		WHERE id = (SELECT id FROM security_incidents WHERE kind = $2 AND detail = $3 AND occurred_at > $4
		            ORDER BY occurred_at DESC LIMIT 1)`,
		count, string(KindSuppressed), string(kind), now.Add(-admissionWindow))
	if err != nil || updated.RowsAffected() > 0 {
		return err
	}
	return s.insertIncident(ctx, newIncident{OccurredAt: now, Kind: KindSuppressed, Detail: string(kind), SuppressedCount: count})
}

// deleteOldIncidents deletes the incidents before deadline and, per kind, the oldest ones beyond
// maxPerKind.
func (s *Store) deleteOldIncidents(ctx context.Context, deadline time.Time, maxPerKind int) error {
	_, err := s.db.Exec(ctx, `
		DELETE FROM security_incidents WHERE occurred_at < $1 OR id IN (
			SELECT id FROM (SELECT id, row_number() OVER (PARTITION BY kind ORDER BY occurred_at DESC, id DESC) AS position
			                FROM security_incidents) ranked
			WHERE position > $2)`, deadline, maxPerKind)
	return err
}

// ---------- Reading ----------

// Incident is one row of the list, joined with the nicknames it shows.
type Incident struct {
	ID                  int64
	OccurredAt          time.Time
	Kind                Kind
	ClientNetwork       string
	UserID              *int64 // nil: no account or a deleted one
	Nickname            string
	UnblockedByUserID   *int64 // nil: not a lifted block, or the account was deleted
	UnblockedByNickname string
	Subject             string
	Detail              string
	SuppressedCount     int
}

// countIncidentsSince returns how many incidents of each kind happened since the moment. The
// incidents that were left out beyond the hourly limit (kind suppressed, see admission.go) count
// for the kind in their detail, as many times as they stand for.
func (s *Store) countIncidentsSince(ctx context.Context, since time.Time) (map[Kind]int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT CASE WHEN kind = 'suppressed' THEN detail ELSE kind END AS counted_kind,
		       COALESCE(sum(CASE WHEN kind = 'suppressed' THEN suppressed_count ELSE 1 END), 0)::int AS incident_count
		FROM security_incidents WHERE occurred_at >= $1 GROUP BY counted_kind`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	countsByKind := map[Kind]int{}
	for rows.Next() {
		var kind string
		var incidentCount int
		if err := rows.Scan(&kind, &incidentCount); err != nil {
			return nil, err
		}
		countsByKind[Kind(kind)] = incidentCount
	}
	return countsByKind, rows.Err()
}

// incidentFilter is the WHERE clause of list and count: $1 is the kind ("" = all). The suppressed
// incidents of a kind belong to it.
const incidentFilter = `($1 = '' OR incident.kind = $1 OR (incident.kind = 'suppressed' AND incident.detail = $1))`

// listIncidents returns a page of the incidents of a kind ("" = all), newest first, and how many
// there are.
func (s *Store) listIncidents(ctx context.Context, kind Kind, limit, offset int) (incidents []Incident, total int, err error) {
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM security_incidents incident WHERE `+incidentFilter, string(kind)).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(ctx, `
		SELECT incident.id, incident.occurred_at, incident.kind, incident.client_network,
		       incident.user_id, COALESCE(account.nickname, '') AS nickname,
		       incident.unblocked_by_user_id, COALESCE(unblocked_by.nickname, '') AS unblocked_by_nickname,
		       incident.subject, incident.detail, incident.suppressed_count
		FROM security_incidents incident
		LEFT JOIN users account ON account.id = incident.user_id
		LEFT JOIN users unblocked_by ON unblocked_by.id = incident.unblocked_by_user_id
		WHERE `+incidentFilter+`
		ORDER BY incident.occurred_at DESC, incident.id DESC
		LIMIT $2 OFFSET $3`, string(kind), limit, offset)
	if err != nil {
		return nil, 0, err
	}
	incidents, err = pgx.CollectRows(rows, pgx.RowToStructByName[Incident])
	return incidents, total, err
}

// account is what the page shows of an account behind a block.
type account struct {
	ID       int64
	Nickname string
	Email    string // lower case
}

// findAccounts returns the accounts with one of the e-mail addresses (lower case) or IDs.
func (s *Store) findAccounts(ctx context.Context, emails []string, userIDs []int64) ([]account, error) {
	rows, err := s.db.Query(ctx, `SELECT id, nickname, lower(email) AS email FROM users WHERE lower(email) = ANY($1) OR id = ANY($2)`,
		emails, userIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[account])
}

// ---------- Published credentials ----------

// countActiveAccountsOfDomain counts the accounts that are not locked and have a confirmed address of the domain. Only confirmed ones,
// because anybody can register with an address of that domain, but nobody can confirm it: mails to .test go nowhere. The sample
// accounts are created as confirmed.
func (s *Store) countActiveAccountsOfDomain(ctx context.Context, emailDomain string) (int, error) {
	var count int
	err := s.db.QueryRow(ctx, `
		SELECT count(*) FROM users
		WHERE is_active AND email_confirmed_at IS NOT NULL AND right(lower(email), length($1) + 1) = '@' || $1`, emailDomain).Scan(&count)
	return count, err
}

// ---------- Shared address ----------

// countRecentLoginAddresses looks at the accounts that logged in last since a moment, at most maxAccounts, each with its latest session.
// It returns their addresses, the most used one first. Sessions that somebody has ended are gone and do not count.
func (s *Store) countRecentLoginAddresses(ctx context.Context, since time.Time, maxAccounts int) ([]addressUsage, error) {
	rows, err := s.db.Query(ctx, `
		WITH latest_sessions AS (
			SELECT DISTINCT ON (user_id) user_id, ip, created_at FROM sessions
			WHERE created_at >= $1 ORDER BY user_id, created_at DESC
		), recent_logins AS (
			SELECT ip FROM latest_sessions ORDER BY created_at DESC, user_id DESC LIMIT $2
		)
		SELECT ip, count(*) FROM recent_logins GROUP BY ip ORDER BY count(*) DESC, ip`, since, maxAccounts)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[addressUsage])
}
