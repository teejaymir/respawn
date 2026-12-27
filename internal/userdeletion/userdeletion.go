// Package userdeletion deletes accounts the safe way: the single sequence that every deletion
// goes through, whether an administrator deletes an account (internal/admin) or the ticker
// removes accounts that never confirmed their e-mail address (internal/app).
//
// The sequence touches the external systems before the local row goes away: a linked Keycloak
// account is disabled and the Discord member loses its roles and nickname. Afterwards the Keycloak
// account is disabled once more, because an update in between may have enabled it again. The package imports
// auth, keycloaksync, discordsync and discord, and the areas whose rows must be locked before the
// account (locks.go); none of them imports it – only admin and app do.
package userdeletion

import "errors"

// ErrKeycloakUnavailable means the linked Keycloak account could not be disabled; nothing was
// deleted because the person could otherwise still log in to other apps through Keycloak.
var ErrKeycloakUnavailable = errors.New("keycloak account could not be disabled")

// errNoLongerExpired keeps an account that the clean-up had selected: meanwhile it was confirmed,
// registered for an event or given a role – or it is gone.
var errNoLongerExpired = errors.New("account is no longer an expired unconfirmed one")
