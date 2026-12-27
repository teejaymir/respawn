// Package keycloaksync makes Respawn the leading system for groups and accounts in
// Keycloak. Keycloak only provides the login for Nextcloud and other apps; who has an account
// there, who belongs to which group, whether an account is enabled and how a person is called
// is decided here and pushed one way: Respawn → Keycloak. Manual changes in Keycloak are
// reverted by the next full run.
//
// Team membership (membership.go) applies whenever the connection is usable: only team members
// (auth.User.BelongsInKeycloak) have a linked account. Whoever joins the team is linked, whoever
// leaves it is disabled in Keycloak, removed from the role groups and unlinked – never deleted.
//
// The rules of the account synchronisation (they apply when
// keycloak.Service.IsAccountSyncEnabled() is true):
//  1. Below a top-level group (setting "group parent name") there is exactly one subgroup
//     per role, named like the role – all roles, administrator included. The parent group
//     belongs to Respawn: subgroups without a role are deleted. Groups outside the parent
//     are never touched.
//  2. A role group contains exactly the accounts that are linked, active, team members and
//     hold the role. Everybody else is removed – also Keycloak users that Respawn does not
//     know.
//  3. For every linked team member Keycloak's "enabled" equals is_active – false as well while
//     a self-registration awaits the confirmation of its address
//     (users.requires_email_confirmation without email_confirmed_at) – and first name, last
//     name and e-mail equal Respawn's. A confirmed address is marked emailVerified in
//     Keycloak. For the same address that is never taken back (Keycloak may have verified it
//     itself); a new address starts unverified there (keycloak.Client.UpdateAccount). Keycloak
//     users no account is linked to are never changed, except right after a deletion (rule 4).
//     A lock is sent first and on its own, so that it arrives even if Keycloak refuses the name. If it refuses the
//     lock because of the name it has stored, the names of Respawn go along without the characters it does not take
//     (lockAccount, also for rule 4 and for leaving the team);
//     an account is enabled only together with its right address (updateAccount), except when Respawn
//     takes back a lock of its own: after a refused deletion (rule 4) if the account was enabled before, or because the account got its team
//     role or its link back while it was being released. Linking enables an account as well, right after its
//     address was compared (LinkExistingAccount).
//  4. Deleting a linked account first disables it in Keycloak and removes it from the groups
//     (PrepareUserDeletion); it is never deleted in Keycloak. If Keycloak cannot be reached or
//     its client secret cannot be read, the deletion is refused, otherwise the person could still
//     log in to other apps. The same if Keycloak refuses the lock although the names are fine.
//     Only a connection switched off on purpose does not stand in the way.
//     After the deletion the Keycloak account is disabled once more (FinishUserDeletion, best
//     effort), because an update in between may have enabled it again; if it is linked to another
//     account by then, it stays as it is.
//     This rule applies without account synchronisation as well: deleting is leaving the team.
//  5. A deleted role deletes its group; switching the sync off deletes the parent group with
//     all subgroups (account status stays as it is).
//  6. Except for the preparation in rule 4 the sync never blocks Respawn: the local change is saved first, the
//     Keycloak update is best effort (failures are warnings, never errors) and the periodic
//     full run (Synchronize) repairs whatever was missed. A single update never waits for a
//     running full run either: it is queued and the run applies it when done (syncgate).
//  7. An account, a membership or a group that Keycloak refuses is a problem in the report and
//     does not hold up the others (skipFailedEntry). A run ends early only when Keycloak does not
//     answer any more or on a database error; for joining and leaving the team even that concerns only the
//     one account. Accounts come before groups, so that a lock arrives even if a run ends early.
//
// Who calls it: internal/credentials (after accounts are linked, created or changed, after a
// confirmed address, and after the bulk transfer), internal/admin (roles, deleting accounts),
// internal/account (profile changes), internal/app (the setting was changed; the ticker in
// cmd/server runs Synchronize every few minutes). Import direction: keycloaksync imports auth
// and keycloak; nothing in those two imports it – keycloak.Service therefore only offers the
// hook SettingsChanged, to which internal/app adds Synchronize. internal/credentials uses its linking
// rules (LinkTeamMember).
//
// Files: service.go (when it runs at all, the button "Jetzt abgleichen"), full_run.go, single_updates.go,
// membership.go, groups.go (rules 1, 2 and 5) and accounts.go (rule 3).
package keycloaksync

import (
	"errors"

	"respawn/internal/keycloak"
)

// ErrUnavailable: Keycloak cannot be used right now (switched off, incomplete, unreachable
// or it answered with an error). The cause is logged.
var ErrUnavailable = errors.New("keycloaksync: keycloak unavailable")

// maxReportedProblems caps the problem list of a report so the log and pages stay readable.
const maxReportedProblems = 50

// Report counts what a full run changed. Problems are ready-to-show texts (capped at
// maxReportedProblems); ProblemCount is the real number.
type Report struct {
	GroupsCreated, GroupsRenamed, GroupsDeleted int
	MembersAdded, MembersRemoved                int
	AccountsUpdated                             int
	// AccountsLinked counts team members that got their link, AccountsReleased accounts that
	// left the team (disabled in Keycloak and unlinked).
	AccountsLinked, AccountsReleased int
	ProblemCount                     int
	Problems                         []string
	// outage tells a failed entry from a failed Keycloak (skipFailedEntry).
	outage keycloak.OutageCheck
}

// addProblem counts a problem and remembers its text while there is room.
func (report *Report) addProblem(text string) {
	report.ProblemCount++
	if len(report.Problems) < maxReportedProblems {
		report.Problems = append(report.Problems, text)
	}
}

// hasChanges reports whether the run changed anything in Keycloak.
func (report Report) hasChanges() bool {
	return report.GroupsCreated+report.GroupsRenamed+report.GroupsDeleted+
		report.MembersAdded+report.MembersRemoved+report.AccountsUpdated+
		report.AccountsLinked+report.AccountsReleased > 0
}
