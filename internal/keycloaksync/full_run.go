// The full run (Synchronize): everything in Keycloak brought in line with Respawn, with a report.

package keycloaksync

import (
	"context"
	"errors"
	"strconv"
	"time"

	"respawn/internal/keycloak"
	"respawn/internal/messages"
)

// newSyncRun converts a finished run into the record shown on the admin page. A failed run
// carries the generic failure marker as its only problem text.
func newSyncRun(report Report, runErr error) keycloak.SyncRun {
	run := keycloak.SyncRun{
		FinishedAt:    time.Now(),
		GroupsCreated: report.GroupsCreated, GroupsRenamed: report.GroupsRenamed, GroupsDeleted: report.GroupsDeleted,
		MembersAdded: report.MembersAdded, MembersRemoved: report.MembersRemoved,
		AccountsUpdated: report.AccountsUpdated,
		AccountsLinked:  report.AccountsLinked, AccountsReleased: report.AccountsReleased,
		Problems: report.Problems,
	}
	if runErr != nil {
		run.IsFailed = true
		run.Problems = append(append([]string(nil), run.Problems...), messages.Text("keycloaksync.run_failed"))
	}
	return run
}

// Synchronize is the full run: it releases every linked account without team role, links team
// members that are missing in Keycloak, brings groups, memberships, status and names in line
// with Respawn and reports what it changed. With the account synchronisation switched off it
// only releases former members and removes the groups (rule 5). ErrUnavailable if Keycloak is not usable or an
// infrastructure error stopped the run; nothing is rolled back then, the next run continues.
func (s *Service) Synchronize(ctx context.Context) (Report, error) {
	if s == nil {
		return Report{}, nil
	}
	// The gate also applies the single updates that came in meanwhile, after the run and
	// before the next one can start – also when the run failed
	var report Report
	var err error
	s.gate.Run(ctx, func() {
		report, err = s.synchronize(ctx)
		s.keycloak.RecordSyncRun(newSyncRun(report, err))
	})

	if err != nil {
		return report, err
	}
	// A run without changes happens every few minutes and would only fill the log
	if !report.hasChanges() && report.ProblemCount == 0 {
		return report, nil
	}
	s.log.Info("keycloak sync finished",
		"groups_created", report.GroupsCreated, "groups_renamed", report.GroupsRenamed, "groups_deleted", report.GroupsDeleted,
		"members_added", report.MembersAdded, "members_removed", report.MembersRemoved,
		"accounts_updated", report.AccountsUpdated, "accounts_linked", report.AccountsLinked,
		"accounts_released", report.AccountsReleased, "problems", report.ProblemCount)
	return report, nil
}

// synchronize is the body of Synchronize; the gate is held.
func (s *Service) synchronize(ctx context.Context) (Report, error) {
	var report Report

	// 1. Not usable: nothing to compare with
	if !s.keycloak.IsEnabled() {
		return report, ErrUnavailable
	}
	client, err := s.client(ctx)
	if err != nil {
		return report, err
	}
	settings := s.keycloak.Current()

	// 2. Former team members leave Keycloak – first, because it closes access, and also
	// without account synchronisation
	if err := s.releaseFormerMembers(ctx, client, &report); err != nil {
		return report, err
	}

	// 3. Switched off: remove what we created and stop
	if !settings.IsAccountSyncEnabled {
		return report, s.removeAllGroups(ctx, client, settings, &report)
	}

	// 4. Missing team members, 5. accounts, 6. groups, 7. group members. The accounts come before the groups, because a
	// lock closes access: a run ends when Keycloak stops answering or after some timeouts (skipFailedEntry), and a group
	// that hangs in every run must not keep a lock from arriving. In return an unlocked account may be back in Keycloak
	// before it has left a group, if the run ends in between; the next run goes on there. Joining stays first, so that a
	// newly linked account gets its names and status in the same run
	if err := s.joinMissingMembers(ctx, client, &report); err != nil {
		return report, err
	}
	if err := s.syncAccounts(ctx, client, &report); err != nil {
		return report, err
	}
	roles, groupIDs, err := s.ensureGroups(ctx, client, settings, &report)
	if err != nil {
		return report, err
	}
	return report, s.syncMembers(ctx, client, roles, groupIDs, &report)
}

// ---------- One entry fails ----------

// failedEntry is one account, membership or group that a request to Keycloak failed for.
type failedEntry struct {
	err           error
	logMessage    string // without the prefix "keycloak sync: "
	logAttributes []any
	// describeProblem returns the text for the report. It is a function, because it may have to read an address first.
	describeProblem func() string
}

// skipFailedEntry decides what follows after a request to Keycloak failed for one entry: nil means that it is in the
// report and in the log and the next one can go on. So one entry that always fails cannot hold up all others, run after run.
// ErrUnavailable means that the operation has to stop: the context has ended, Keycloak does not answer a simple request
// either, or too many requests have timed out. Database errors do not belong here, they stop a run; only
// reconcileMemberships, whose steps change both sides, goes on to the next account after one.
func (s *Service) skipFailedEntry(ctx context.Context, client keycloak.UserCounter, report *Report, entry failedEntry) error {
	// 1. An ended context says nothing about the entry. If the server is shutting down, that is all; if a time limit has
	// passed, the log must say what was left undone, because a single update has no report
	if !errors.Is(ctx.Err(), context.Canceled) {
		s.log.Warn("keycloak sync: "+entry.logMessage, append(entry.logAttributes, "error", entry.err)...)
	}
	if ctx.Err() != nil {
		return wrapUnavailable(ctx.Err())
	}

	// 2. Is it Keycloak as a whole?
	if report.outage.IsOutage(ctx, client, entry.err) {
		return wrapUnavailable(entry.err)
	}

	// 3. Only this entry
	report.addProblem(entry.describeProblem())
	return nil
}

// describeAccount names an account in the report by its address, or by its number if it was deleted meanwhile.
func (s *Service) describeAccount(ctx context.Context, userID int64) string {
	user, err := s.users.GetUser(ctx, userID)
	if err != nil {
		return strconv.FormatInt(userID, 10)
	}
	return user.Email
}

// describeSubject names a Keycloak user in the report by the address of its account, or by its Keycloak ID if no
// account is linked to it.
func (s *Service) describeSubject(ctx context.Context, subject string) string {
	user, err := s.users.FindUserByKeycloakSubject(ctx, subject)
	if err != nil {
		return subject
	}
	return user.Email
}
