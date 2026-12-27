// Status, names and e-mail address of the linked accounts (rule 3).

package keycloaksync

import (
	"context"
	"errors"
	"fmt"

	"respawn/internal/auth"
	"respawn/internal/keycloak"
	"respawn/internal/messages"
)

// accountPageSize is how many Keycloak users are fetched per request in the full run.
const accountPageSize = 100

// syncAccounts compares enabled flag, names and e-mail of every linked team member with
// Keycloak and updates the differences (rule 3). A linked subject Keycloak does not know is
// reported, not unlinked: the account may only be unreachable for a moment. An account Keycloak
// refuses to change is reported as well and does not hold up the others. If the Keycloak users cannot be read, the
// accounts are left out and the run goes on: with only some of them, all others would count as unknown to Keycloak.
func (s *Service) syncAccounts(ctx context.Context, client *keycloak.Client, report *Report) error {
	// 1. All Keycloak users, indexed by ID
	keycloakUsers, err := listKeycloakUsers(ctx, client)
	if err != nil {
		return s.skipFailedEntry(ctx, client, report, failedEntry{err: err, logMessage: "reading the keycloak users failed",
			describeProblem: func() string { return messages.Text("keycloaksync.problem_accounts_unreadable") }})
	}

	// 2. All linked team members (no paging: a LAN party has hundreds, not millions). A linked
	// account without team role must never be enabled here; it waits to be released
	linkedUsers, err := s.users.ListLinkedTeamMembers(ctx)
	if err != nil {
		return err
	}
	for _, user := range linkedUsers {
		if ctx.Err() != nil {
			return wrapUnavailable(ctx.Err())
		}
		keycloakUser, isKnown := keycloakUsers[user.KeycloakSubject]
		if !isKnown {
			report.addProblem(messages.TextWith("keycloaksync.problem_subject_unknown", user.Email))
			continue
		}
		if !accountDiffers(user, keycloakUser) {
			continue
		}
		err := updateAccount(ctx, client, user)
		switch {
		case err == nil:
			report.AccountsUpdated++
		case errors.Is(err, keycloak.ErrEmailTaken), errors.Is(err, keycloak.ErrNotFound):
			report.addProblem(messages.TextWith("keycloaksync.problem_account_update", user.Email))
		default:
			if err := s.skipFailedAccount(ctx, client, report, user, err); err != nil {
				return err
			}
		}
	}
	return nil
}

// listKeycloakUsers reads all users of the realm, page by page, and returns them by ID.
func listKeycloakUsers(ctx context.Context, client *keycloak.Client) (map[string]keycloak.AdminUser, error) {
	keycloakUsers := map[string]keycloak.AdminUser{}
	for first := 0; ; first += accountPageSize {
		page, err := client.ListUsers(ctx, first, accountPageSize)
		if err != nil {
			return nil, err
		}
		for _, keycloakUser := range page {
			keycloakUsers[keycloakUser.ID] = keycloakUser
		}
		if len(page) < accountPageSize {
			return keycloakUsers, nil
		}
	}
}

// errNameRefused: Keycloak does not take the first or last name of an account; everything else about it is up to date.
var errNameRefused = errors.New("keycloaksync: keycloak refuses the name")

// skipFailedAccount is skipFailedEntry for an account that updateAccount could not bring in line.
func (s *Service) skipFailedAccount(ctx context.Context, client keycloak.UserCounter, report *Report, user auth.User, err error) error {
	return s.skipFailedEntry(ctx, client, report, failedEntry{
		err: err, logMessage: "updating the account failed", logAttributes: []any{"user_id", user.ID},
		describeProblem: func() string {
			if errors.Is(err, errNameRefused) {
				return messages.TextWith("keycloaksync.problem_name_refused", user.Email)
			}
			return messages.TextWith("keycloaksync.problem_account_failed", user.Email)
		}})
}

// updateAccount brings status, names and e-mail address of one linked account in line with Respawn (rule 3). Keycloak
// takes all fields or none, and a name with a bracket is enough to refuse them. The lock must arrive all the same:
//   - A locked account is locked first (lockAccount). If Keycloak refuses that even with names it takes, it ends here:
//     another stored value is the reason, and because of it everything else would be refused as well. An address that
//     Keycloak does not take any more is one, although a new one might replace it: that is rare, the report
//     names the account, and somebody has to correct the value there.
//   - An account is enabled only together with its right address, never on its own. Otherwise one with the
//     address of somebody else could be used.
//   - If Keycloak refuses all fields together, they are sent once more without the names. If that works, the names were
//     the reason: errNameRefused.
//
// Other errors are those of keycloak.Client.UpdateAccount. ErrEmailTaken means that the lock has arrived.
func updateAccount(ctx context.Context, client *keycloak.Client, user auth.User) error {
	// 1. Lock
	if !isEnabledInKeycloak(user) {
		if err := lockAccount(ctx, client, user); err != nil {
			return fmt.Errorf("locking the account: %w", err)
		}
	}

	// 2. Everything together
	changes := changesFor(user)
	refusal := client.UpdateAccount(ctx, user.KeycloakSubject, changes)
	if !errors.Is(refusal, keycloak.ErrAccountRefused) {
		return refusal
	}

	// 3. Without the names
	changes.FirstName, changes.LastName = nil, nil
	if err := client.UpdateAccount(ctx, user.KeycloakSubject, changes); err != nil {
		return fmt.Errorf("without the names: %w; with them: %w", err, refusal)
	}
	return fmt.Errorf("%w: %w", errNameRefused, refusal)
}

// lockAccount disables an account in Keycloak, without anything that could be refused. Only if Keycloak does not take a
// name it has stored itself, the names of Respawn go along to replace it – still without the address, which may be taken.
// They usually have the same bracket, because Respawn has sent them, so they go without the characters Keycloak refuses: a
// door that stays open is worse than a name that lacks a bracket there. Respawn keeps its own. Shared by a lock,
// leaving the team and deleting an account.
func lockAccount(ctx context.Context, client *keycloak.Client, user auth.User) error {
	err := client.SetEnabled(ctx, user.KeycloakSubject, false)
	if !errors.Is(err, keycloak.ErrAccountRefused) {
		return err
	}
	isEnabled := false
	firstName, lastName := keycloak.MakeNameAcceptable(user.FirstName), keycloak.MakeNameAcceptable(user.LastName)
	return client.UpdateAccount(ctx, user.KeycloakSubject, keycloak.AccountChanges{
		FirstName: &firstName, LastName: &lastName, IsEnabled: &isEnabled,
	})
}

// accountDiffers reports whether Keycloak's account has other values than Respawn's. The
// e-mail is compared as Keycloak stores it (keycloak.IsStoredAs), in lower case; otherwise
// an address with capitals would be "repaired" on every run.
func accountDiffers(user auth.User, keycloakUser keycloak.AdminUser) bool {
	return keycloakUser.IsEnabled != isEnabledInKeycloak(user) ||
		(user.IsEmailConfirmed() && !keycloakUser.IsEmailVerified) ||
		keycloakUser.FirstName != user.FirstName ||
		keycloakUser.LastName != user.LastName ||
		!keycloak.IsStoredAs(keycloakUser.Email, user.Email)
}

// changesFor lists the Keycloak fields of an account as Respawn wants them. All fields are
// passed on purpose: Client.UpdateAccount skips the request when Keycloak has the values.
func changesFor(user auth.User) keycloak.AccountChanges {
	isEnabled := isEnabledInKeycloak(user)
	changes := keycloak.AccountChanges{
		Email: &user.Email, FirstName: &user.FirstName, LastName: &user.LastName, IsEnabled: &isEnabled,
	}
	if user.IsEmailConfirmed() {
		isEmailVerified := true
		changes.IsEmailVerified = &isEmailVerified
	}
	return changes
}

// isEnabledInKeycloak is Keycloak's "enabled" for a linked account (rule 3): active and not
// waiting for the confirmation of its address – such an account must not log in to other apps.
func isEnabledInKeycloak(user auth.User) bool {
	return user.IsActive && !user.IsAwaitingEmailConfirmation()
}
