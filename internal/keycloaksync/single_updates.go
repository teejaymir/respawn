// Single updates after a change in Respawn: an account, a role, or an account about to be deleted; the one
// after changed team roles (SyncTeamMembership) is in membership.go. All but the preparation of a deletion are
// best effort (rule 6).

package keycloaksync

import (
	"context"
	"errors"
	"fmt"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
)

// singleUpdateTimeout limits one queued single update; each Keycloak call has its own, shorter
// limit in the client, this one only stops an update with many calls.
const singleUpdateTimeout = time.Minute

// singleUpdate is a queued single update: exactly one of the fields is set. Comparable, so
// equal updates queued during a full run are applied once.
type singleUpdate struct {
	userID              int64 // SyncUser
	refusedDeletion     refusedDeletion
	isGroupsChanged     bool   // SyncRole: the role set changed (created or renamed)
	isMembershipChanged bool   // SyncTeamMembership: pendingUserIDs
	deletedGroupID      string // RemoveRoleGroup
	deletedAccount      deletedAccount
}

// refusedDeletion is an account that could not be deleted, for RestoreAfterRefusedDeletion.
type refusedDeletion struct {
	userID            int64
	shouldEnableAgain bool // see PrepareUserDeletion
}

// deletedAccount is an account that is gone from Respawn, for FinishUserDeletion.
type deletedAccount struct {
	userID  int64 // only for the log
	subject string
}

// SyncUser brings one account in line with Keycloak. Whenever the connection is usable it links
// a new team member or releases an account that left the team (membership.go); while the account
// synchronisation is on it also sets the group memberships of all roles, the enabled flag and
// the names/e-mail of a linked team member. The first administrator is never touched. Failures
// are warnings only (rule 6).
// Called from HTTP requests, so it never waits for a full run: during one it is queued and
// applied when the run is done (see Service).
func (s *Service) SyncUser(ctx context.Context, userID int64) {
	if !s.IsConnectionUsable() {
		return
	}
	s.gate.Submit(ctx, singleUpdate{userID: userID})
}

// SyncRole makes sure the Keycloak group of a role exists with the right name (created,
// adopted by name or renamed). Best effort and never waiting, like SyncUser.
func (s *Service) SyncRole(ctx context.Context, roleID int64) {
	if !s.isActive() {
		return
	}
	// The whole set is ensured, not only this role (see syncGroups), so the role ID does not
	// matter for the queue: changes to several roles during a full run need one update
	s.gate.Submit(ctx, singleUpdate{isGroupsChanged: true})
}

// RemoveRoleGroup deletes the Keycloak group of a deleted role. The caller reads the group
// ID before deleting the role, because afterwards it is gone from the database. Best effort
// and never waiting, like SyncUser.
func (s *Service) RemoveRoleGroup(ctx context.Context, groupID string) {
	if !s.isActive() || groupID == "" {
		return
	}
	s.gate.Submit(ctx, singleUpdate{deletedGroupID: groupID})
}

// applySingleUpdate carries out one queued single update; the gate is held.
func (s *Service) applySingleUpdate(ctx context.Context, update singleUpdate) {
	// Before the check below: a connection that cannot be used needs a warning here, not silence
	if update.deletedAccount.subject != "" {
		s.finishUserDeletion(ctx, update.deletedAccount)
		return
	}
	// The connection or the sync may have been switched off while the update waited
	if !s.IsConnectionUsable() {
		return
	}
	switch {
	case update.userID != 0:
		s.syncUser(ctx, update.userID)
	case update.refusedDeletion.userID != 0:
		s.restoreAfterRefusedDeletion(ctx, update.refusedDeletion)
	case update.isMembershipChanged:
		s.syncPendingMemberships(ctx)
	case update.isGroupsChanged && s.isActive():
		s.syncGroups(ctx)
	case update.deletedGroupID != "" && s.isActive():
		s.deleteRoleGroup(ctx, update.deletedGroupID)
	}
}

// syncUser is the body of SyncUser; the gate is held. The group IDs come from the database
// (stored by the last full run or SyncRole); only groups of roles without an ID are created.
// Anything else – a group deleted by hand in Keycloak, a stray subgroup – is left to the full
// run, which does the complete ensureGroups: doing it on every saved profile cost several
// Keycloak calls each time.
func (s *Service) syncUser(ctx context.Context, userID int64) {
	// 1. Load the account; leave Keycloak alone when there is nothing to do there
	user, err := s.users.GetUser(ctx, userID)
	if err != nil {
		s.log.Warn("keycloak sync: loading the account failed", "user_id", userID, "error", err)
		return
	}
	isMembershipDue := isDueToJoin(user) || isDueToLeave(user)
	isSyncDue := s.isActive() && !user.IsFirstAdmin && user.KeycloakSubject != ""
	if !isMembershipDue && !isSyncDue {
		return
	}
	client, err := s.client(ctx)
	if err != nil {
		s.log.Warn("keycloak sync: client not available", "user_id", userID, "error", err)
		return
	}

	// 2. Joining or leaving the team, then continue with the stored result
	if isMembershipDue {
		var report Report
		if err := s.reconcileMembership(ctx, client, userID, &report); err != nil {
			s.log.Warn("keycloak sync: updating the team membership failed", "user_id", userID, "error", err)
			return
		}
		if user, err = s.users.GetUser(ctx, userID); err != nil {
			s.log.Warn("keycloak sync: loading the account failed", "user_id", userID, "error", err)
			return
		}
	}
	if s.isActive() {
		s.syncLinkedMember(ctx, client, user)
	}
}

// syncLinkedMember sets status, names and group memberships of one account; the gate is
// held and the sync is on. Nothing happens for an account that is not a linked team member.
// Every step is tried, also when Keycloak refuses another one (skipFailedEntry): a role whose
// group cannot be created must not keep a locked account enabled.
func (s *Service) syncLinkedMember(ctx context.Context, client *keycloak.Client, user auth.User) {
	if user.KeycloakSubject == "" || !user.BelongsInKeycloak() {
		return
	}
	var report Report // nobody sees it; what fails is in the log

	// 1. Status and names, first because they close access (UpdateAccount sends nothing when Keycloak already has the values)
	if err := updateAccount(ctx, client, user); err != nil {
		if s.skipFailedAccount(ctx, client, &report, user, err) != nil {
			return
		}
	}

	// 2. The group of every role, created where none is stored yet
	roles, err := s.users.ListRoles(ctx)
	if err != nil {
		s.log.Warn("keycloak sync: loading the roles failed", "user_id", user.ID, "error", err)
		return
	}
	groupIDs, err := s.ensureMissingGroups(ctx, client, roles, &report)
	if err != nil {
		s.log.Warn("keycloak sync: preparing the groups failed", "user_id", user.ID, "error", err)
		return
	}

	// 3. Membership in every role group
	heldRoleIDs := map[int64]bool{}
	for _, role := range user.Roles {
		heldRoleIDs[role.ID] = true
	}
	for _, role := range roles {
		groupID := groupIDs[role.ID]
		if groupID == "" {
			continue
		}
		// Every role is handled, not only the changed ones: removing a non-member is fine,
		// and it spares us to know which roles the account had before
		shouldBeMember := user.IsActive && heldRoleIDs[role.ID]
		if shouldBeMember {
			err = client.AddUserToGroup(ctx, user.KeycloakSubject, groupID)
		} else {
			err = client.RemoveUserFromGroup(ctx, user.KeycloakSubject, groupID)
		}
		if errors.Is(err, keycloak.ErrNotFound) {
			// The stored group is gone (deleted by hand) or Keycloak lost the account: the
			// full run recreates the group or reports the account
			s.log.Warn("keycloak sync: group or account unknown to keycloak", "user_id", user.ID, "role", role.Name)
			continue
		}
		if err != nil && s.skipFailedEntry(ctx, client, &report, s.membershipFailed(ctx, err, user.KeycloakSubject, role, shouldBeMember)) != nil {
			return
		}
	}
}

// syncGroups is the body of SyncRole; the gate is held. The whole set is ensured, not only
// one role: it is one list call more and also keeps rule 1 (no stray subgroups) true after
// every role change.
func (s *Service) syncGroups(ctx context.Context) {
	client, err := s.client(ctx)
	if err != nil {
		s.log.Warn("keycloak sync: client not available", "error", err)
		return
	}
	if _, _, err := s.ensureGroups(ctx, client, s.keycloak.Current(), &Report{}); err != nil {
		s.log.Warn("keycloak sync: preparing the groups failed", "error", err)
	}
}

// deleteRoleGroup is the body of RemoveRoleGroup; the gate is held.
func (s *Service) deleteRoleGroup(ctx context.Context, groupID string) {
	client, err := s.client(ctx)
	if err != nil {
		s.log.Warn("keycloak sync: client not available", "error", err)
		return
	}
	err = client.DeleteGroup(ctx, groupID)
	if err != nil && !errors.Is(err, keycloak.ErrNotFound) {
		s.log.Warn("keycloak sync: deleting a role group failed", "group_id", groupID, "error", err)
	}
}

// ---------- Deleting an account ----------

// PrepareUserDeletion is the required step before an account is deleted (rule 4): the account
// is disabled in Keycloak and removed from all role groups, so it cannot reach other apps
// any more. It does nothing when the connection is switched off or the account is not linked (or
// is the first administrator). Any failure is ErrUnavailable and the caller must not delete; what was
// already changed in Keycloak is undone if the account was enabled there (undoFailedPreparation), otherwise the next full run
// puts it back into its groups. A connection that is switched on but
// cannot be used (client secret not readable) is a failure, too.
// An account Keycloak does not know any more counts as done.
// Unlike the other single updates this one waits for a running full run: the caller needs the
// result before deleting. Queueing is no option: whether Keycloak can be reached decides about the
// deletion, and FinishUserDeletion afterwards is only best effort.
//
// shouldEnableAgain is for RestoreAfterRefusedDeletion, if the account is not deleted after all: true if it could log in
// at Keycloak before. One that was disabled there stays as it is, whoever did it: by hand, by another deletion that is
// just going on, or by Respawn, because its new address belongs to somebody else in Keycloak. Only a registration that
// waits for its confirmation counts as enabled. Confirming it does not wait for the gate, so that may have
// enabled the account between the look and the lock.
func (s *Service) PrepareUserDeletion(ctx context.Context, user auth.User) (shouldEnableAgain bool, err error) {
	if s == nil || !s.keycloak.IsSwitchedOn() || user.KeycloakSubject == "" || user.IsFirstAdmin {
		return false, nil
	}
	if !s.IsConnectionUsable() {
		s.log.Warn("keycloak sync: a linked account cannot be disabled, the connection is switched on but incomplete", "user_id", user.ID)
		return false, ErrUnavailable
	}
	s.gate.Run(ctx, func() { shouldEnableAgain, err = s.prepareUserDeletion(ctx, user) })
	return shouldEnableAgain, err
}

// prepareUserDeletion is the body of PrepareUserDeletion; the gate is held.
func (s *Service) prepareUserDeletion(ctx context.Context, user auth.User) (shouldEnableAgain bool, err error) {
	// 1. What to go back to
	client, err := s.client(ctx)
	if err == nil {
		shouldEnableAgain, err = isAccountEnabled(ctx, client, user.KeycloakSubject)
		shouldEnableAgain = shouldEnableAgain || user.IsAwaitingEmailConfirmation()
	}

	// 2. Close the door
	if err == nil {
		err = s.disableAndLeaveGroups(ctx, client, user)
	}
	if err == nil {
		return shouldEnableAgain, nil
	}
	s.log.Warn("keycloak sync: disabling the account before deleting it failed", "user_id", user.ID, "error", err)
	if shouldEnableAgain {
		s.undoFailedPreparation(ctx, user.ID)
	}
	return false, ErrUnavailable
}

// isAccountEnabled reports whether the account can log in at Keycloak at the moment. One Keycloak does not know
// cannot, and that is no error: disableAndLeaveGroups counts it as done.
func isAccountEnabled(ctx context.Context, client *keycloak.Client, subject string) (bool, error) {
	account, err := client.GetUser(ctx, subject)
	if errors.Is(err, keycloak.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the account: %w", err)
	}
	return account.IsEnabled, nil
}

// undoFailedPreparation gives a team member back what a preparation took away before it failed: the account stays in
// Respawn, and without account synchronisation nobody else would enable it in Keycloak again. Only if it should be enabled
// again (PrepareUserDeletion). The gate is still held, so nothing comes in between. The end of the request does not stop it, it may
// even be the reason for the failure.
func (s *Service) undoFailedPreparation(ctx context.Context, userID int64) {
	undoContext, cancel := detach.FromRequest(ctx, singleUpdateTimeout)
	defer cancel()
	s.restoreAfterRefusedDeletion(undoContext, refusedDeletion{userID: userID, shouldEnableAgain: true})
}

// FinishUserDeletion is the last step after an account was deleted: it is disabled in Keycloak once more. Until the
// deletion the account was still active in Respawn, so a full run or SyncUser may have enabled it again after
// PrepareUserDeletion, or a team member without a link got one only then; and nobody else would ever disable an account without
// link. subject is the link the account had when it was deleted (auth.Store.DeleteUser), empty if there was none. Best effort and never
// waiting for a full run: the account is deleted, whatever happens here. The log line comes first: the queue is only in memory, so if
// the server ends before the update is applied, the line is the last place that names the Keycloak account.
func (s *Service) FinishUserDeletion(ctx context.Context, userID int64, subject string) {
	if s == nil || !s.keycloak.IsSwitchedOn() || subject == "" {
		return
	}
	s.log.Info("keycloak sync: disabling a deleted account once more", "user_id", userID, "subject", subject)
	s.gate.Submit(ctx, singleUpdate{deletedAccount: deletedAccount{userID: userID, subject: subject}})
}

// finishUserDeletion is the body of FinishUserDeletion; the gate is held. Keycloak is not touched if the connection
// is switched off, or if the Keycloak account belongs to another account by now (registered again with the same address and
// linked, see DisableUnlinked). The warning names the Keycloak account, so that an administrator can disable it by hand.
func (s *Service) finishUserDeletion(ctx context.Context, account deletedAccount) {
	if !s.keycloak.IsSwitchedOn() {
		return
	}
	client, err := s.client(ctx)
	if err == nil {
		_, err = DisableUnlinked(ctx, s.users, client, account.subject)
	}
	if err != nil {
		s.log.Warn("keycloak sync: a deleted account may still be enabled in keycloak", "user_id", account.userID,
			"subject", account.subject, "error", err)
	}
}

// RestoreAfterRefusedDeletion undoes PrepareUserDeletion when the account could not be deleted
// after all: a team member is enabled again (also without account synchronisation, which would
// not do it) if PrepareUserDeletion has said so with shouldEnableAgain, and the account is then brought up to date like
// by SyncUser. Best effort and never waiting for a full run.
func (s *Service) RestoreAfterRefusedDeletion(ctx context.Context, userID int64, shouldEnableAgain bool) {
	if !s.IsConnectionUsable() {
		return
	}
	s.gate.Submit(ctx, singleUpdate{refusedDeletion: refusedDeletion{userID: userID, shouldEnableAgain: shouldEnableAgain}})
}

// restoreAfterRefusedDeletion is the body of RestoreAfterRefusedDeletion; the gate is held.
func (s *Service) restoreAfterRefusedDeletion(ctx context.Context, deletion refusedDeletion) {
	user, err := s.users.GetUser(ctx, deletion.userID)
	if err != nil {
		s.log.Warn("keycloak sync: loading the account failed", "user_id", deletion.userID, "error", err)
		return
	}
	if deletion.shouldEnableAgain && user.KeycloakSubject != "" && user.BelongsInKeycloak() && isEnabledInKeycloak(user) {
		client, err := s.client(ctx)
		if err == nil {
			err = client.SetEnabled(ctx, user.KeycloakSubject, true)
		}
		if err != nil {
			s.log.Warn("keycloak sync: enabling the account again failed", "user_id", user.ID, "error", err)
		}
	}
	s.syncUser(ctx, user.ID)
}
