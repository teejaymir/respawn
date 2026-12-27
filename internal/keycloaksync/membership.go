// Joining and leaving the team. Only team members (auth.User.BelongsInKeycloak) have a linked
// Keycloak account, because that account also opens the other apps of the orga. This file keeps
// that true, whether or not Respawn controls groups and accounts in Keycloak:
//
//   - Joining: an unlinked, active team member gets a Keycloak account or is linked to the
//     existing one with its address (LinkTeamMember, shared with the transfer and the import of
//     internal/credentials).
//   - Leaving: a linked account without team role is disabled in Keycloak, removed from all role
//     groups and only then unlinked. It is never deleted there. If a step fails the link stays,
//     so the next full run tries again.
//
// Nobody is released on guesswork: the candidates come from one query, every account is loaded
// again right before, the unlink statement checks the condition once more, and without a
// successful answer of Keycloak nothing is unlinked.

package keycloaksync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
	"respawn/internal/messages"
)

// ---------- Linking ----------

// LinkResult says what LinkTeamMember did with an account.
type LinkResult int

// The results of LinkTeamMember and LinkExistingAccount.
const (
	// LinkCreated: a new Keycloak account without password was created and linked.
	LinkCreated LinkResult = iota + 1
	// LinkAdopted: the existing Keycloak account with the address was linked.
	LinkAdopted
	// LinkRefusedUnverified: the address is not verified in Keycloak. The same if the account there has one that only looks alike
	// (keycloak.AdminUser.HasExactEmail): the address of the Respawn account is then not verified there either.
	LinkRefusedUnverified
	// LinkRefusedUnconfirmed: the address of the Respawn account is not confirmed.
	LinkRefusedUnconfirmed
	// LinkRefusedSubjectTaken: the Keycloak account belongs to another Respawn account.
	LinkRefusedSubjectTaken
	// LinkNotNeeded: the account was linked or left the team while Keycloak was asked.
	LinkNotNeeded
	// LinkRefusedLocked: no new Keycloak account for a locked member.
	LinkRefusedLocked
	// LinkRefusedEmailChanged: the account got another address while Keycloak was asked for the old one. It is still
	// unlinked; the next run or login looks for the new one.
	LinkRefusedEmailChanged
	// LinkRefusedName: Keycloak does not take the name of the member for a new account, for example because of a bracket.
	LinkRefusedName
)

// LinkTeamMember gives an unlinked team member a Keycloak account without password, or links it
// to the existing Keycloak account with exactly the same address – only if that address is verified in
// Keycloak and confirmed in Respawn, otherwise either side could hand the account to a stranger.
// No password is ever set here: the local one moves at the next login (login rule, step 3c).
// An error means nothing was linked; errors of Keycloak stay recognisable with errors.Is.
func LinkTeamMember(ctx context.Context, users *auth.Store, client *keycloak.Client, user auth.User, log *slog.Logger) (LinkResult, error) {
	existing, err := client.FindUserByEmail(ctx, user.Email)
	if err != nil {
		return 0, fmt.Errorf("looking up the keycloak account: %w", err)
	}
	if existing == nil {
		return createAndLink(ctx, users, client, user, log)
	}
	return LinkExistingAccount(ctx, users, client, user, *existing, log)
}

// linkTimeout limits createAndLink and LinkExistingAccount from the new or enabled Keycloak account on: a token and the change there,
// ten seconds each, and 30 seconds for the row of the account here if somebody else holds it.
const linkTimeout = 50 * time.Second

// createAndLink is the branch of LinkTeamMember for an address Keycloak does not know.
func createAndLink(ctx context.Context, users *auth.Store, client *keycloak.Client, user auth.User, log *slog.Logger) (LinkResult, error) {
	// Nothing new is opened for a locked member: without account synchronisation nobody would
	// disable the new Keycloak account. The member joins once unlocked. (An existing Keycloak
	// account is still linked, see LinkExistingAccount: only a linked one can be disabled.)
	if !user.IsActive {
		return LinkRefusedLocked, nil
	}
	// From here on it runs to its end without the browser as well: a Keycloak account that stays unlinked has an unverified address
	// if it is unconfirmed here, and then nothing would link it later
	ctx, cancel := detach.FromRequest(ctx, linkTimeout)
	defer cancel()

	// An address that is not confirmed here is not verified there either, and a self-registration that still waits
	// for its confirmation stays disabled as well, both until it is confirmed (credentials.ConfirmEmailInKeycloak)
	subject, err := client.CreateUser(ctx, keycloak.NewUser{
		Email: user.Email, FirstName: user.FirstName, LastName: user.LastName,
		IsEmailVerified: user.IsEmailConfirmed(), IsAwaitingEmailConfirmation: user.IsAwaitingEmailConfirmation(),
	})
	var nameRefusal *keycloak.NameRefusedError
	if errors.As(err, &nameRefusal) {
		return LinkRefusedName, nil
	}
	if err != nil {
		return 0, fmt.Errorf("creating the keycloak account: %w", err)
	}
	isLinked, err := users.LinkTeamMember(ctx, user, subject)
	if err == nil && isLinked {
		passOnConfirmation(ctx, users, client, user, log)
		return LinkCreated, nil
	}
	return abandonLink(ctx, users, client, user.ID, subject, LinkCreated, err, log)
}

// passOnConfirmation follows the link to a new Keycloak account: was the address confirmed after user had been read, the account
// is unverified there, maybe disabled, and whoever confirmed found no link to change that. Without the account
// synchronisation nobody would do it later. The link is saved already, so a confirmation from now on finds it. A failure is only
// logged: the next login makes up for it, except for an account that is still disabled there.
func passOnConfirmation(ctx context.Context, users *auth.Store, client *keycloak.Client, user auth.User, log *slog.Logger) {
	if user.IsEmailConfirmed() {
		return
	}
	current, err := users.GetUser(ctx, user.ID)
	if err == nil && current.IsEmailConfirmed() && current.KeycloakSubject != "" && current.BelongsInKeycloak() {
		err = updateAccount(ctx, client, current)
		DisableIfReleased(ctx, users, client, current, log)
	}
	if err != nil {
		log.Warn("keycloak: passing the confirmed e-mail address on failed", "user_id", user.ID, "error", err)
	}
}

// LinkExistingAccount links an unlinked team member to a known Keycloak account under the rules
// of LinkTeamMember. A disabled Keycloak account is enabled for a member that may log in:
// usually Respawn disabled it itself when the person left the team, and without account
// synchronisation nobody else would enable it again – the member could not even log in to
// Respawn.
func LinkExistingAccount(ctx context.Context, users *auth.Store, client *keycloak.Client, user auth.User,
	existing keycloak.AdminUser, log *slog.Logger) (LinkResult, error) {
	// 1. Both sides must have proven the same address
	if !existing.IsEmailVerified || !existing.HasExactEmail(user.Email) {
		return LinkRefusedUnverified, nil
	}
	if !user.IsEmailConfirmed() {
		log.Warn("keycloak: e-mail address of the local account is not confirmed, not linking", "user_id", user.ID)
		return LinkRefusedUnconfirmed, nil
	}

	// 2. Not somebody else's account; checked before anything is changed on it
	owner, err := users.FindUserByKeycloakSubject(ctx, existing.ID)
	switch {
	case err == nil && owner.ID != user.ID:
		return LinkRefusedSubjectTaken, nil
	case err == nil:
		return LinkNotNeeded, nil
	case !errors.Is(err, auth.ErrNotFound):
		return 0, err
	}

	// 3. Enable before linking: a linked but disabled account could not log in at all. From here on without the browser as well, or
	// an account that nobody manages would stay open
	ctx, cancel := detach.FromRequest(ctx, linkTimeout)
	defer cancel()
	isEnabledNow := false
	if !existing.IsEnabled && isEnabledInKeycloak(user) {
		if err := client.SetEnabled(ctx, existing.ID, true); err != nil {
			// Maybe only the answer is missing
			return abandonLink(ctx, users, client, user.ID, existing.ID, LinkAdopted, fmt.Errorf("enabling the keycloak account: %w", err), log)
		}
		isEnabledNow = true
		log.Info("keycloak account enabled for a team member", "user_id", user.ID)
	}

	// 4. Link
	isLinked, err := users.LinkTeamMember(ctx, user, existing.ID)
	switch {
	case err == nil && isLinked:
		// Keycloak verified this address before
		if _, err := users.MarkEmailConfirmed(ctx, user.ID, user.Email); err != nil {
			log.Warn("marking the e-mail address as confirmed failed", "user_id", user.ID, "error", err)
		}
		return LinkAdopted, nil
	case isEnabledNow:
		return abandonLink(ctx, users, client, user.ID, existing.ID, LinkAdopted, err, log)
	case errors.Is(err, auth.ErrKeycloakSubjectTaken):
		return LinkRefusedSubjectTaken, nil
	case errors.Is(err, auth.ErrEmailChanged):
		return LinkRefusedEmailChanged, nil
	case err != nil:
		return 0, err
	}
	return LinkNotNeeded, nil
}

// ---------- One account ----------

// isDueToJoin reports whether the account should be linked now: an unlinked team member that
// may log in. A locked or unconfirmed account gets nothing new in Keycloak; it joins once it is
// unlocked or confirmed.
func isDueToJoin(user auth.User) bool {
	return user.KeycloakSubject == "" && user.BelongsInKeycloak() && isEnabledInKeycloak(user)
}

// isDueToLeave reports whether the account is linked although it does not belong in Keycloak.
// A locked team member does belong there; the first administrator is never touched.
func isDueToLeave(user auth.User) bool {
	return user.KeycloakSubject != "" && !user.IsFirstAdmin && !user.BelongsInKeycloak()
}

// reconcileMembership releases or links one account, whatever its stored state asks for; the
// gate is held. The account is loaded here, right before acting, and a failure to load it (or
// its roles) changes nothing.
func (s *Service) reconcileMembership(ctx context.Context, client *keycloak.Client, userID int64, report *Report) error {
	user, err := s.users.GetUser(ctx, userID)
	if errors.Is(err, auth.ErrNotFound) {
		return nil // deleted meanwhile
	}
	if err != nil {
		return fmt.Errorf("loading the account: %w", err)
	}
	switch {
	case isDueToLeave(user):
		return s.release(ctx, client, user, report)
	case isDueToJoin(user):
		return s.join(ctx, client, user, report)
	}
	return nil
}

// join links a team member and counts or explains the outcome; the gate is held.
func (s *Service) join(ctx context.Context, client *keycloak.Client, user auth.User, report *Report) error {
	result, err := LinkTeamMember(ctx, s.users, client, user, s.log)
	if err != nil {
		return err
	}
	switch result {
	case LinkCreated, LinkAdopted:
		report.AccountsLinked++
		s.log.Info("team member linked to keycloak", "user_id", user.ID, "is_new_keycloak_account", result == LinkCreated)
	case LinkRefusedUnverified:
		s.logLinkRefused(user, "no keycloak account with exactly this e-mail address, verified")
		report.addProblem(messages.TextWith("keycloaksync.problem_join_unverified", user.Email))
	case LinkRefusedUnconfirmed:
		report.addProblem(messages.TextWith("keycloaksync.problem_join_unconfirmed", user.Email))
	case LinkRefusedSubjectTaken:
		s.logLinkRefused(user, "keycloak account linked to another account")
		report.addProblem(messages.TextWith("keycloaksync.problem_join_subject_taken", user.Email))
	case LinkRefusedEmailChanged:
		s.logLinkRefused(user, "e-mail address changed meanwhile")
	case LinkRefusedName:
		s.logLinkRefused(user, "name refused by keycloak")
		report.addProblem(messages.TextWith("keycloaksync.problem_join_name_refused", user.Email))
	}
	return nil
}

// logLinkRefused logs why a team member was not linked. The report is only shown for a full run, and without account
// synchronisation no full run links anybody. LinkExistingAccount logs an unconfirmed address itself.
func (s *Service) logLinkRefused(user auth.User, reason string) {
	s.log.Warn("keycloak sync: team member not linked", "user_id", user.ID, "reason", reason)
}

// release is leaving the team; the gate is held: disable in Keycloak, remove from the role
// groups, then forget the link. An error leaves the link in place for the next full run.
func (s *Service) release(ctx context.Context, client *keycloak.Client, user auth.User, report *Report) error {
	// 1. Close the door in Keycloak
	if err := s.disableAndLeaveGroups(ctx, client, user); err != nil {
		return err
	}

	// 2. Only now forget the link
	isUnlinked, err := s.users.UnlinkFormerMember(ctx, user.ID, user.KeycloakSubject)
	if err != nil {
		return fmt.Errorf("unlinking the account: %w", err)
	}
	if isUnlinked {
		report.AccountsReleased++
		s.log.Info("account released from keycloak", "user_id", user.ID, "has_local_password", user.HasLocalPassword)
		return nil
	}

	// 3. The account got a team role again while Keycloak was called: it stays linked, so undo
	// the disabling – without account synchronisation nobody else would
	current, err := s.users.GetUser(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("loading the account: %w", err)
	}
	if current.KeycloakSubject == user.KeycloakSubject && isEnabledInKeycloak(current) {
		if err := client.SetEnabled(ctx, current.KeycloakSubject, true); err != nil {
			return fmt.Errorf("enabling the account again: %w", err)
		}
	}
	return nil
}

// disableAndLeaveGroups disables a linked account in Keycloak and removes it from every role
// group that exists (no groups are created for this). An account Keycloak does not know any more
// counts as done. Shared by leaving the team and deleting an account.
func (s *Service) disableAndLeaveGroups(ctx context.Context, client *keycloak.Client, user auth.User) error {
	// 1. Disable first: this is what closes the door, the groups are secondary
	err := lockAccount(ctx, client, user)
	if errors.Is(err, keycloak.ErrNotFound) {
		s.log.Warn("keycloak sync: the linked account is unknown to keycloak", "user_id", user.ID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("disabling the account: %w", err)
	}

	// 2. The groups
	roles, err := s.users.ListRoles(ctx)
	if err != nil {
		return err
	}
	for _, role := range roles {
		if role.KeycloakGroupID == "" {
			continue
		}
		if err := client.RemoveUserFromGroup(ctx, user.KeycloakSubject, role.KeycloakGroupID); err != nil {
			return fmt.Errorf("removing the account from the group of role %q: %w", role.Name, err)
		}
	}
	return nil
}

// ---------- Many accounts ----------

// reconcileMemberships reconciles one account after the other; the gate is held. A failure of
// one account (Keycloak refuses to change it) does not stop the others, but when Keycloak does
// not answer at all the loop ends with ErrUnavailable instead of waiting for every account
// (skipFailedEntry). A database error of one account counts the same.
func (s *Service) reconcileMemberships(ctx context.Context, client *keycloak.Client, userIDs []int64, report *Report) error {
	for _, userID := range userIDs {
		if ctx.Err() != nil {
			return wrapUnavailable(ctx.Err())
		}
		err := s.reconcileMembership(ctx, client, userID, report)
		if err == nil {
			continue
		}
		if err := s.skipFailedEntry(ctx, client, report, failedEntry{
			err: err, logMessage: "updating the team membership failed", logAttributes: []any{"user_id", userID},
			describeProblem: func() string {
				return messages.TextWith("keycloaksync.problem_membership_failed", s.describeAccount(ctx, userID))
			}}); err != nil {
			return err
		}
	}
	return nil
}

// releaseFormerMembers releases every linked account without team role (part of the full run,
// with and without account synchronisation).
func (s *Service) releaseFormerMembers(ctx context.Context, client *keycloak.Client, report *Report) error {
	userIDs, err := s.users.ListFormerTeamMemberIDs(ctx)
	if err != nil {
		return err
	}
	return s.reconcileMemberships(ctx, client, userIDs, report)
}

// joinMissingMembers links every team member that has no Keycloak account yet (part of the full
// run, only while Respawn controls accounts in Keycloak – without that, switching the connection
// on must not create accounts by itself; the transfer is there for it).
func (s *Service) joinMissingMembers(ctx context.Context, client *keycloak.Client, report *Report) error {
	unlinkedMembers, err := s.users.ListUnlinkedTeamMembers(ctx)
	if err != nil {
		return err
	}
	var userIDs []int64
	for _, user := range unlinkedMembers {
		// Locked and unconfirmed ones are left out without a request; their roles, which these
		// rows lack, were part of the query
		if isEnabledInKeycloak(user) {
			userIDs = append(userIDs, user.ID)
		}
	}
	return s.reconcileMemberships(ctx, client, userIDs, report)
}

// ---------- Changed roles ----------

// SyncTeamMembership links or releases the accounts whose team membership may have changed
// because a role gained or lost the property "team" or was deleted. It works whenever the
// connection is usable, with or without account synchronisation. Best effort and never waiting
// for a full run, like SyncUser.
func (s *Service) SyncTeamMembership(ctx context.Context, userIDs []int64) {
	if !s.IsConnectionUsable() || len(userIDs) == 0 {
		return
	}
	// Collected in the service because queued updates must be comparable: whatever piles up
	// during a full run is applied as one batch
	s.pendingMutex.Lock()
	s.pendingUserIDs = append(s.pendingUserIDs, userIDs...)
	s.pendingMutex.Unlock()
	s.gate.Submit(ctx, singleUpdate{isMembershipChanged: true})
}

// syncPendingMemberships is the body of SyncTeamMembership; the gate is held. Memberships come
// first for all accounts, then, with the account synchronisation on, the groups and status of
// those who are linked.
func (s *Service) syncPendingMemberships(ctx context.Context) {
	s.pendingMutex.Lock()
	userIDs := s.pendingUserIDs
	s.pendingUserIDs = nil
	s.pendingMutex.Unlock()
	slices.Sort(userIDs)
	userIDs = slices.Compact(userIDs)
	if len(userIDs) == 0 {
		return
	}

	client, err := s.client(ctx)
	if err != nil {
		s.log.Warn("keycloak sync: client not available", "error", err)
		return
	}
	var report Report
	if err := s.reconcileMemberships(ctx, client, userIDs, &report); err != nil {
		s.log.Warn("keycloak sync: updating team memberships stopped", "error", err)
		return
	}
	if !s.isActive() {
		return
	}
	for _, userID := range userIDs {
		if ctx.Err() != nil {
			s.log.Warn("keycloak sync: updating the accounts of changed team members stopped, the next full run continues", "error", ctx.Err())
			return
		}
		user, err := s.users.GetUser(ctx, userID)
		if err != nil {
			s.log.Warn("keycloak sync: loading the account failed", "user_id", userID, "error", err)
			continue
		}
		s.syncLinkedMember(ctx, client, user)
	}
}
