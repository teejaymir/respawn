// The second factor of the fake realm: the one-time code of an app at the password grant. What it answers was measured with
// Keycloak 26.8.1. Also accounts whose password is in a directory (LDAP).

package keycloaktest

import "net/http"

// codeState is what the fake knows about the logins of its users, besides the password. The mutex of the server guards it.
type codeState struct {
	validCodes           map[string]map[string]bool // by user ID; present = a code is set up, each entry is valid once
	isOnlyAskedInBrowser bool                       // see SetAsksCodeOnlyInBrowser
	methodsClaim         func(isCodeChecked bool) any
	failedLogins         map[string]int // by user ID
	receivedLoginCodes   []string
	directoryUsers       map[string]bool // by user ID, see KeepPasswordInDirectory
}

// SetUpCode sets up a code for a user, as if done in Keycloak's own account page. Each of the given codes is valid exactly
// once; without any, every code is wrong. A second call replaces the codes.
func (server *Server) SetUpCode(id string, codes ...string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if server.codes.validCodes == nil {
		server.codes.validCodes = map[string]map[string]bool{}
	}
	server.codes.validCodes[id] = map[string]bool{}
	for _, code := range codes {
		server.codes.validCodes[id][code] = true
	}
}

// SetAsksCodeOnlyInBrowser takes the step with the code out of the flow for the password grant: a login through Respawn then needs no
// code and ignores one that is sent. By default the flow is the one Keycloak ships.
func (server *Server) SetAsksCodeOnlyInBrowser(isOnlyAskedInBrowser bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.codes.isOnlyAskedInBrowser = isOnlyAskedInBrowser
}

// SetMethodsClaim switches the mapper for "Authentication Method Reference (AMR)" on: claim returns what the ID token has as amr. For
// what Keycloak sends pass MethodsClaim. nil takes the mapper out again, as Keycloak ships: then amr is missing.
func (server *Server) SetMethodsClaim(claim func(isCodeChecked bool) any) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.codes.methodsClaim = claim
}

// MethodsClaim is the amr of Keycloak with the reference values pwd and otp at the steps of the flow. It names the code only if the
// login needed one.
func MethodsClaim(isCodeChecked bool) any {
	if isCodeChecked {
		return []string{"pwd", "otp"}
	}
	return []string{"pwd"}
}

// FailedLogins returns how many failed logins the brute force detection has counted for a user: a wrong password, a wrong code and
// also a missing one. The fake never locks anybody.
func (server *Server) FailedLogins(id string) int {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return server.codes.failedLogins[id]
}

// LoginCodes returns the code of every login with a password that has arrived, "" for one without. It counts also those that
// AnswerTokenRequests answered or that had an overlong field.
func (server *Server) LoginCodes() []string {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return append([]string{}, server.codes.receivedLoginCodes...)
}

// KeepPasswordInDirectory makes the user one of a directory (LDAP), as Keycloak 26.0.0 shows it: the password works for logging in and
// can be changed (edit mode WRITABLE), but the list of credentials leaves it out. Only the types of the user storage name it. 26.8.1 has it in both.
func (server *Server) KeepPasswordInDirectory(id string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if server.codes.directoryUsers == nil {
		server.codes.directoryUsers = map[string]bool{}
	}
	server.codes.directoryUsers[id] = true
}

// serveStorageCredentialTypes answers GET /users/{id}/configured-user-storage-credential-types: what a directory has for the user. It is
// empty for an ordinary account, also for one with a password.
func (server *Server) serveStorageCredentialTypes(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	user, found := server.users[r.PathValue("id")]
	if !found {
		writeNotFound(w, userNotFound)
		return
	}
	types := []string{}
	if server.codes.directoryUsers[r.PathValue("id")] && user.Password != "" {
		types = append(types, "password")
	}
	writeJSON(w, http.StatusOK, types)
}

// noteLogin remembers a login for LoginCodes. It must run before the fake answers.
func (server *Server) noteLogin(r *http.Request) {
	if r.PostForm.Get("grant_type") != "password" {
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.codes.receivedLoginCodes = append(server.codes.receivedLoginCodes, r.PostForm.Get("totp"))
}

// countFailedLoginLocked counts a failure of a user; an unknown one (id "") has no counter. The caller holds the mutex.
func (server *Server) countFailedLoginLocked(id string) {
	if id == "" {
		return
	}
	if server.codes.failedLogins == nil {
		server.codes.failedLogins = map[string]int{}
	}
	server.codes.failedLogins[id]++
}

// checkCodeLocked checks the code after the right password and uses it up. Without a code set up, or if the flow asks for it only in the browser,
// every login is let in and nothing was checked. The caller holds the mutex.
func (server *Server) checkCodeLocked(id, code string) (isAccepted, isChecked bool) {
	validCodes, isSetUp := server.codes.validCodes[id]
	if !isSetUp || server.codes.isOnlyAskedInBrowser {
		return true, false
	}
	if !validCodes[code] {
		return false, true
	}
	delete(validCodes, code)
	return true, true
}
