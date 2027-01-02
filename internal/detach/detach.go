// Package detach separates work from the end of the request that started it. What follows a commit must not
// depend on the request: the change is saved, so if the browser is gone in that moment, the steps after it
// would be missing for good – tournament entries of somebody who may no longer take part, a hook that never
// fires, a memory that keeps the old value. The package uses only the standard library, so every area and
// every connection to the outside can import it.
package detach

import (
	"context"
	"time"
)

// FromRequest returns a context that keeps the values of ctx but does not end with it, only after timeout:
// without a limit, work that waits forever would hold up the save and the shutdown. Use it for what follows a
// commit, or for a commit together with taking the change over into the memory; not for steps before that, which
// an aborted request should still stop. The one exception is a new password or a new or enabled user in
// Keycloak (setPasswordInKeycloak, saveWithPasswordInKeycloak, createInKeycloakThenLocally and moveAccountToKeycloak in internal/credentials,
// createAndLink and LinkExistingAccount in internal/keycloaksync): there a request to the outside is itself the change everything else has to follow.
// And whoever checks a password lets Keycloak answer (keycloakQuestionTimeout in internal/credentials) and loads the hash (auth.Store.VerifyLocalPassword): whoever
// hangs up must not guess for free. The caller calls cancel when the work is done.
func FromRequest(ctx context.Context, timeout time.Duration) (detached context.Context, cancel context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}
