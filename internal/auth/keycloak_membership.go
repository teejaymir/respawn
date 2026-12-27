// Which accounts belong in Keycloak: only team members, because a Keycloak account also opens
// the other apps of the orga (Nextcloud …), where participants have no business. This is the
// one definition of that rule, as a method for loaded accounts and as SQL for lists, so that
// registration, creation, login, password reset and transfer (internal/credentials) can never
// disagree with each other or with the account synchronisation.

package auth

import (
	"slices"
)

// BelongsInKeycloak reports whether the account is meant to have a Keycloak account: it holds
// at least one team role (roles.is_team, the rule of the team page) and is not the first
// administrator, who always stays local. Whether the account is locked does not matter – a
// locked team member stays one. The roles must be loaded (GetUser, FindUserByEmail,
// FindUserByKeycloakSubject); an account from a list without roles is never a member.
func (user User) BelongsInKeycloak() bool {
	return !user.IsFirstAdmin && slices.ContainsFunc(user.Roles, func(role Role) bool { return role.IsTeam })
}
