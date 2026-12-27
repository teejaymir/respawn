// Keycloak accounts that belong to nobody any more. Two things leave one open that nobody manages: Respawn enables or creates an account
// before it links it, because a linked but disabled one could not log in, and then the link does not happen. Or the account is
// released while something else changes it: every change sends the whole account back to Keycloak, "enabled" included. Both are
// put right here at once. No later run would do it: a full run only looks at linked accounts.

package keycloaksync

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/keycloak"
)

// abandonLink cleans up after a link that did not happen although the Keycloak account was
// created or enabled for it: it is disabled again, so that nothing is left open that nobody manages,
// unless an account got this link on another path meanwhile (DisableUnlinked). linkError is the failure of the
// link statement or of enabling the account (nil if the Respawn account simply did not qualify any more), successResult what to
// report if the link exists after all.
func abandonLink(ctx context.Context, users *auth.Store, client *keycloak.Client, userID int64, subject string,
	successResult LinkResult, linkError error, log *slog.Logger) (LinkResult, error) {
	if errors.Is(linkError, auth.ErrKeycloakSubjectTaken) {
		// Another account owns it now: not ours to touch
		return LinkRefusedSubjectTaken, nil
	}
	ownerID, err := DisableUnlinked(ctx, users, client, subject)
	if err != nil {
		log.Warn("keycloak: cleaning up after a failed link failed", "user_id", userID, "subject", subject, "owner_id", ownerID, "error", err)
	}
	switch {
	case ownerID == userID:
		return successResult, nil
	case errors.Is(linkError, auth.ErrEmailChanged):
		return LinkRefusedEmailChanged, nil
	case linkError != nil:
		return 0, linkError
	case ownerID != 0:
		return LinkRefusedSubjectTaken, nil
	}
	return LinkNotNeeded, nil
}

// DisableIfReleased follows every change of a linked account in Keycloak that does not run under the gate of the synchronisation, also one that
// failed: its answer may be all that is missing. If user, as loaded before the change, was released or deleted meanwhile, the change may
// have enabled the Keycloak account again (DisableUnlinked). A failure is only logged, with the Keycloak account: an administrator has to
// look after it (docs/betrieb/keycloak.md).
func DisableIfReleased(ctx context.Context, users *auth.Store, client *keycloak.Client, user auth.User, log *slog.Logger) {
	if ownerID, err := DisableUnlinked(ctx, users, client, user.KeycloakSubject); err != nil {
		log.Warn("keycloak: an account that may have been released meanwhile was not checked, it may still be enabled in keycloak",
			"user_id", user.ID, "subject", user.KeycloakSubject, "owner_id", ownerID, "error", err)
	}
}

// disableTimeout limits DisableUnlinked: a token and two changes in Keycloak of two requests each, ten seconds per request.
const disableTimeout = time.Minute

// DisableUnlinked disables a Keycloak account that nobody is linked to: after a link that did not happen, or after a change that may have
// enabled it although its account was released. One that some Respawn account is linked to stays as it is: the address may have moved on
// to somebody else, who got the link meanwhile. An account that is linked in the very moment of the disabling is enabled again if it
// may log in, because without account synchronisation nobody else would. Returns the ID of the linked account, 0 if there is none; an
// account that is about to be released counts as none (findOwner). One that Keycloak does not know any more is no error.
//
// It has time of its own: that of the caller may be used up, which may be the very reason why something is left to clean up.
// Shared with internal/credentials.
func DisableUnlinked(ctx context.Context, users *auth.Store, client *keycloak.Client, subject string) (ownerID int64, err error) {
	ctx, cancel := detach.FromRequest(ctx, disableTimeout)
	defer cancel()

	// 1. Nobody's?
	owner, isOwned, err := findOwner(ctx, users, subject)
	if err != nil || isOwned {
		return owner.ID, err
	}
	err = client.SetEnabled(ctx, subject, false)
	if errors.Is(err, keycloak.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}

	// 2. Still nobody's?
	owner, isOwned, err = findOwner(ctx, users, subject)
	if err == nil && isOwned && isEnabledInKeycloak(owner) {
		err = client.SetEnabled(ctx, subject, true)
	}
	return owner.ID, err
}

// findOwner returns the account a Keycloak account belongs to; isOwned is false if there is none. An account that has left the team
// but is still linked counts as none: it is being released, the Keycloak account may be disabled already, and the link goes last.
func findOwner(ctx context.Context, users *auth.Store, subject string) (owner auth.User, isOwned bool, err error) {
	owner, err = users.FindUserByKeycloakSubject(ctx, subject)
	switch {
	case errors.Is(err, auth.ErrNotFound):
		return auth.User{}, false, nil
	case err != nil:
		return auth.User{}, false, err
	case isDueToLeave(owner):
		return auth.User{}, false, nil
	}
	return owner, true, nil
}
