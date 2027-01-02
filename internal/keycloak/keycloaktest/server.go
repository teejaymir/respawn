// Package keycloaktest is a fake Keycloak realm for tests: discovery, JWKS, the token
// endpoint (password and client_credentials grant, ID tokens signed with RS256) and the
// parts of the Admin REST API that internal/keycloak uses. It is a normal package, not
// a _test.go file, so the integration tests under test/e2e can use it too.
package keycloaktest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// RealmName is the name of the one realm the fake serves.
const RealmName = "test"

// keyID is the kid of the signing key in the JWKS.
const keyID = "test-key"

// User is a user of the fake realm.
type User struct {
	Email           string
	Username        string // empty = the e-mail address at that time (as Respawn creates users)
	Password        string
	FirstName       string
	LastName        string
	IsEnabled       bool
	IsEmailVerified bool
	RequiredActions []string // not empty: login answers "Account is not fully set up"
}

// signingKeys are generated once per process: generating RSA keys is slow.
var (
	keyOnce          sync.Once
	realmKey         *rsa.PrivateKey // published in the JWKS
	foreignKey       *rsa.PrivateKey // for tokens that must be rejected
	keyGenerateError error
)

// loadKeys generates the two RSA keys on first use.
func loadKeys() {
	keyOnce.Do(func() {
		var err error
		if realmKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			keyGenerateError = err
			return
		}
		foreignKey, keyGenerateError = rsa.GenerateKey(rand.Reader, 2048)
	})
	if keyGenerateError != nil {
		panic(keyGenerateError)
	}
}

// Server is the fake Keycloak. All methods are safe for concurrent use.
type Server struct {
	httpServer *httptest.Server

	mutex                sync.Mutex
	clientID             string
	clientSecret         string
	users                map[string]*User // by ID
	userOrder            []string         // IDs in creation order
	nextUserNumber       int
	minimumPasswordLen   int
	isUnavailable        bool
	isAdminUnavailable   bool
	hiddenAdminMethods   map[string]bool                  // see HideAdminAPI
	hiddenAdminPath      string                           // see HideAdminPath
	failAdminRequest     func(method, apiPath string) int // see FailAdminRequests
	losesPasswordAnswers bool
	allowsNewUsernames   bool   // see SetAllowsUsernameChanges
	beforePasswordReset  func() // see BeforePasswordReset
	beforeGroupRemoval   func() // see BeforeGroupRemoval
	advertisedIssuer     string // empty: the real address of the server
	signsWithForeignKey  bool
	serviceAccountTokens map[string]bool
	tokenRequestCount    int
	groups               map[string]*group // by ID
	nextGroupNumber      int
	updateRequestCount   int // PUT /users/{id} requests that arrived
	// userListBlock holds paged GET /users requests while set (see BlockUserList)
	userListBlock *requestBlock
	// tokenAnswer replaces the answer of the token endpoint while set (see AnswerTokenRequests)
	tokenAnswer http.HandlerFunc
	codes       codeState // see codes.go
}

// requestBlock holds requests until released: reached is closed when the first one arrives.
type requestBlock struct {
	reached   chan struct{}
	isReached bool
	released  chan struct{}
}

// group is a Keycloak group; ParentID "" = top level.
type group struct {
	Name     string
	ParentID string
	Members  map[string]bool // user IDs
}

// TestGroup is a group as the tests see it. Path is computed from the parents (/Respawn/Orga).
type TestGroup struct {
	ID        string
	Name      string
	Path      string
	ParentID  string
	MemberIDs []string // sorted
}

// NewServer starts the fake. Default client: id "respawn", secret "respawn-secret".
func NewServer() *Server {
	loadKeys()
	server := &Server{
		clientID:             "respawn",
		clientSecret:         "respawn-secret",
		users:                map[string]*User{},
		serviceAccountTokens: map[string]bool{},
		groups:               map[string]*group{},
	}
	mux := http.NewServeMux()
	realmPath := "/realms/" + RealmName
	adminPath := "/admin/realms/" + RealmName
	mux.HandleFunc("GET "+realmPath+"/.well-known/openid-configuration", server.serveDiscovery)
	mux.HandleFunc("GET "+realmPath+"/protocol/openid-connect/certs", server.serveKeys)
	mux.HandleFunc("POST "+realmPath+"/protocol/openid-connect/token", server.serveToken)
	mux.HandleFunc("GET "+adminPath+"/users/count", server.requireServiceAccount(server.serveCountUsers))
	mux.HandleFunc("GET "+adminPath+"/users", server.requireServiceAccount(server.serveListUsers))
	mux.HandleFunc("POST "+adminPath+"/users", server.requireServiceAccount(server.serveCreateUser))
	mux.HandleFunc("GET "+adminPath+"/users/{id}", server.requireServiceAccount(server.serveGetUser))
	mux.HandleFunc("GET "+adminPath+"/groups", server.requireServiceAccount(server.serveSearchGroups))
	mux.HandleFunc("POST "+adminPath+"/groups", server.requireServiceAccount(server.serveCreateTopLevelGroup))
	mux.HandleFunc("GET "+adminPath+"/groups/{id}", server.requireServiceAccount(server.serveGetGroup))
	mux.HandleFunc("PUT "+adminPath+"/groups/{id}", server.requireServiceAccount(server.serveRenameGroup))
	mux.HandleFunc("DELETE "+adminPath+"/groups/{id}", server.requireServiceAccount(server.serveDeleteGroup))
	mux.HandleFunc("GET "+adminPath+"/groups/{id}/children", server.requireServiceAccount(server.serveListChildGroups))
	mux.HandleFunc("POST "+adminPath+"/groups/{id}/children", server.requireServiceAccount(server.serveCreateChildGroup))
	mux.HandleFunc("GET "+adminPath+"/groups/{id}/members", server.requireServiceAccount(server.serveListGroupMembers))
	mux.HandleFunc("PUT "+adminPath+"/users/{uid}/groups/{gid}", server.requireServiceAccount(server.serveAddUserToGroup))
	mux.HandleFunc("DELETE "+adminPath+"/users/{uid}/groups/{gid}", server.requireServiceAccount(server.serveRemoveUserFromGroup))
	mux.HandleFunc("PUT "+adminPath+"/users/{id}", server.requireServiceAccount(server.serveUpdateUser))
	mux.HandleFunc("PUT "+adminPath+"/users/{id}/reset-password", server.requireServiceAccount(server.serveResetPassword))
	mux.HandleFunc("GET "+adminPath+"/users/{id}/credentials", server.requireServiceAccount(server.serveCredentials))
	mux.HandleFunc("GET "+adminPath+"/users/{id}/configured-user-storage-credential-types", server.requireServiceAccount(server.serveStorageCredentialTypes))

	// Every endpoint, or only the Admin API, answers 503 while the fake is switched to unavailable;
	// a hidden Admin API answers 404
	server.httpServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.mutex.Lock()
		isAdminRequest := strings.HasPrefix(r.URL.Path, adminPath)
		isUnavailable := server.isUnavailable || server.isAdminUnavailable && isAdminRequest
		isHidden := isAdminRequest && (server.hiddenAdminMethods[r.Method] ||
			server.hiddenAdminPath != "" && strings.HasPrefix(r.URL.Path, adminPath+server.hiddenAdminPath))
		failAdminRequest := server.failAdminRequest
		server.mutex.Unlock()
		switch {
		case isUnavailable:
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		case isHidden:
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "<html><body><h1>404 Not Found</h1></body></html>")
			return
		}
		if failAdminRequest != nil && isAdminRequest {
			if status := failAdminRequest(r.Method, strings.TrimPrefix(r.URL.Path, adminPath)); status != 0 {
				writeJSON(w, status, map[string]string{"error": "unknown_error",
					"error_description": "For more on this error consult the server log."})
				return
			}
		}
		mux.ServeHTTP(w, r)
	}))
	return server
}

// ---------- Test API ----------

// IssuerURL returns the realm address as an application would configure it.
func (server *Server) IssuerURL() string {
	return server.httpServer.URL + "/realms/" + RealmName
}

// Close shuts the fake down.
func (server *Server) Close() {
	server.httpServer.Close()
}

// SetClient sets the client ID and secret the token endpoint accepts.
func (server *Server) SetClient(id, secret string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.clientID, server.clientSecret = id, secret
}

// SetAdvertisedIssuer makes the discovery document and the ID tokens name another
// issuer (with the public address behind a reverse proxy in mind). Empty = the real address.
func (server *Server) SetAdvertisedIssuer(issuerURL string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.advertisedIssuer = issuerURL
}

// SetSignsWithForeignKey makes ID tokens carry a signature of a key that is not in the JWKS.
func (server *Server) SetSignsWithForeignKey(signsWithForeignKey bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.signsWithForeignKey = signsWithForeignKey
}

// SetMinimumPasswordLength sets the password policy: shorter passwords answer 400.
func (server *Server) SetMinimumPasswordLength(length int) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.minimumPasswordLen = length
}

// SetUnavailable makes every endpoint answer 503 (or works again).
func (server *Server) SetUnavailable(isUnavailable bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.isUnavailable = isUnavailable
}

// SetAdminUnavailable makes only the Admin API answer 503 (or work again); logins and the token of the
// service account go on. A service account without rights looks the same to Respawn.
func (server *Server) SetAdminUnavailable(isUnavailable bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.isAdminUnavailable = isUnavailable
}

// HideAdminAPI makes Admin API requests with one of these methods answer 404 with an HTML page, like a proxy in front of
// Keycloak that lost its route or does not let the method through; tokens and logins go on. Without methods
// everything works again.
func (server *Server) HideAdminAPI(methods ...string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.hiddenAdminMethods = map[string]bool{}
	for _, method := range methods {
		server.hiddenAdminMethods[method] = true
	}
}

// HideAdminPath makes every Admin API request below apiPath ("/users/<id>") answer the HTML page of a proxy with 404
// while the rest works, like a proxy that fails for a moment. An empty path ends it.
func (server *Server) HideAdminPath(apiPath string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.hiddenAdminPath = apiPath
}

// FailAdminRequests asks fail about every Admin API request, by method and path below the realm ("/users/<id>"). A status
// other than 0 is the answer, with the body Keycloak 26.8.1 sends for an error of its own; 0 lets the request through. So
// a single user or group can fail while everything else works. nil ends it.
func (server *Server) FailAdminRequests(fail func(method, apiPath string) int) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.failAdminRequest = fail
}

// RemoveUser deletes a user with its memberships directly, as if done in Keycloak's console.
func (server *Server) RemoveUser(id string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	delete(server.users, id)
	server.userOrder = slices.DeleteFunc(server.userOrder, func(userID string) bool { return userID == id })
	for _, group := range server.groups {
		delete(group.Members, id)
	}
}

// SetLosesPasswordAnswers makes PUT /users/{id}/reset-password store the password and then drop the
// connection without an answer, as when it times out at the wrong moment.
func (server *Server) SetLosesPasswordAnswers(losesAnswers bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.losesPasswordAnswers = losesAnswers
}

// SetAllowsUsernameChanges switches the realm setting "Edit username". It is off by default, as in Keycloak: a PUT
// with another user name is refused as a whole (400 naming the field, checked with 26.8.1), one that keeps the name
// may change the e-mail address, and logging in with that works.
func (server *Server) SetAllowsUsernameChanges(allowsChanges bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.allowsNewUsernames = allowsChanges
}

// BeforePasswordReset runs action whenever PUT /users/{id}/reset-password arrives, before it is answered. Lets tests
// act between two changes of one request. nil ends it.
func (server *Server) BeforePasswordReset(action func()) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.beforePasswordReset = action
}

// BeforeGroupRemoval runs action whenever DELETE /users/{id}/groups/{id} arrives, before it is answered. Lets tests act
// after an account was disabled and before it has left its groups. nil ends it.
func (server *Server) BeforeGroupRemoval(action func()) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.beforeGroupRemoval = action
}

// AddUser adds a user and returns its ID.
func (server *Server) AddUser(user User) string {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return server.addUserLocked(user)
}

// User returns a copy of the user with this ID.
func (server *Server) User(id string) (User, bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	user, found := server.users[id]
	if !found {
		return User{}, false
	}
	return *user, true
}

// UserIDByEmail returns the ID of the user with an e-mail address, as it stands in Keycloak's console; "" if there is none.
func (server *Server) UserIDByEmail(email string) string {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	id, _ := server.findByEmailLocked(email)
	return id
}

// Users returns copies of all users in creation order.
func (server *Server) Users() []User {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	users := make([]User, 0, len(server.userOrder))
	for _, id := range server.userOrder {
		users = append(users, *server.users[id])
	}
	return users
}

// SetPassword changes the password of a user directly, as if the user had done it in
// Keycloak's own account page. Unknown IDs are ignored.
func (server *Server) SetPassword(id, password string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if user, found := server.users[id]; found {
		user.Password = password
	}
}

// SetEmailVerified sets whether the e-mail address of a user counts as verified, as if done in Keycloak's console.
// Unknown IDs are ignored.
func (server *Server) SetEmailVerified(id string, isVerified bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if user, found := server.users[id]; found {
		user.IsEmailVerified = isVerified
	}
}

// SetEmail changes the e-mail address of a user directly, as if it had been changed in
// Keycloak; whether it counts as verified stays. Unknown IDs are ignored.
func (server *Server) SetEmail(id, email string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if user, found := server.users[id]; found {
		user.Email = email
	}
}

// SetUserEnabled enables or disables a user directly, as if done in Keycloak's console.
// Unknown IDs are ignored.
func (server *Server) SetUserEnabled(id string, isEnabled bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if user, found := server.users[id]; found {
		user.IsEnabled = isEnabled
	}
}

// SetUserNames changes first and last name of a user directly, also to one the Admin API refuses: such a name may be older
// than the rule. Unknown IDs are ignored.
func (server *Server) SetUserNames(id, firstName, lastName string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if user, found := server.users[id]; found {
		user.FirstName, user.LastName = firstName, lastName
	}
}

// UserUpdateRequests returns how many PUT /users/{id} requests the fake received (also the
// refused ones), so tests can check that "nothing to change" sends nothing.
func (server *Server) UserUpdateRequests() int {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return server.updateRequestCount
}

// AddGroup creates a group below parentID ("" = top level) and returns its ID. It simulates
// a manual change in Keycloak and does not check for duplicate names.
func (server *Server) AddGroup(parentID, name string) string {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return server.addGroupLocked(parentID, name)
}

// AddGroupMember makes a user a member of a group. Unknown IDs are ignored.
func (server *Server) AddGroupMember(groupID, userID string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	_, isKnownUser := server.users[userID]
	if found, exists := server.groups[groupID]; exists && isKnownUser {
		found.Members[userID] = true
	}
}

// Groups returns all groups sorted by path.
func (server *Server) Groups() []TestGroup {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	testGroups := make([]TestGroup, 0, len(server.groups))
	for id := range server.groups {
		testGroups = append(testGroups, server.testGroupLocked(id))
	}
	sort.Slice(testGroups, func(i, j int) bool { return testGroups[i].Path < testGroups[j].Path })
	return testGroups
}

// GroupByPath returns the group with this path (/Respawn/Orga).
func (server *Server) GroupByPath(groupPath string) (TestGroup, bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	for id := range server.groups {
		if server.pathLocked(id) == groupPath {
			return server.testGroupLocked(id), true
		}
	}
	return TestGroup{}, false
}

// testGroupLocked builds the test view of a group; the caller holds the mutex.
func (server *Server) testGroupLocked(id string) TestGroup {
	stored := server.groups[id]
	memberIDs := make([]string, 0, len(stored.Members))
	for memberID := range stored.Members {
		memberIDs = append(memberIDs, memberID)
	}
	sort.Strings(memberIDs)
	return TestGroup{ID: id, Name: stored.Name, Path: server.pathLocked(id), ParentID: stored.ParentID, MemberIDs: memberIDs}
}

// TokenRequests returns how many requests the token endpoint received so far.
func (server *Server) TokenRequests() int {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	return server.tokenRequestCount
}

// addUserLocked stores a user; the caller holds the mutex.
func (server *Server) addUserLocked(user User) string {
	server.nextUserNumber++
	id := fmt.Sprintf("user-%04d", server.nextUserNumber)
	stored := user
	if stored.Username == "" {
		stored.Username = stored.Email
	}
	server.users[id] = &stored
	server.userOrder = append(server.userOrder, id)
	return id
}

// addGroupLocked stores a group; the caller holds the mutex.
func (server *Server) addGroupLocked(parentID, name string) string {
	server.nextGroupNumber++
	id := fmt.Sprintf("group-%04d", server.nextGroupNumber)
	server.groups[id] = &group{Name: name, ParentID: parentID, Members: map[string]bool{}}
	return id
}

// pathLocked computes the path (/Respawn/Orga) from the parents; the caller holds the mutex.
func (server *Server) pathLocked(id string) string {
	stored := server.groups[id]
	if stored.ParentID == "" {
		return "/" + stored.Name
	}
	return server.pathLocked(stored.ParentID) + "/" + stored.Name
}

// hasSiblingNamedLocked reports whether a group other than exceptID on the level of parentID
// has this name (case-insensitive like Keycloak); the caller holds the mutex.
func (server *Server) hasSiblingNamedLocked(parentID, name, exceptID string) bool {
	for id, other := range server.groups {
		if id != exceptID && other.ParentID == parentID && strings.EqualFold(other.Name, name) {
			return true
		}
	}
	return false
}

// childIDsLocked returns the IDs of the direct subgroups sorted by name; the caller holds the mutex.
func (server *Server) childIDsLocked(parentID string) []string {
	childIDs := []string{}
	for id, other := range server.groups {
		if other.ParentID == parentID {
			childIDs = append(childIDs, id)
		}
	}
	sort.Slice(childIDs, func(i, j int) bool { return server.groups[childIDs[i]].Name < server.groups[childIDs[j]].Name })
	return childIDs
}

// equalsInLowerCase compares addresses and user names like Keycloak: both sides in lower case. The Kelvin sign (U+212A) is then a k, but
// the long s (U+017F) stays different from s (search by e-mail address, measured with 26.8.1). strings.EqualFold takes both as equal.
func equalsInLowerCase(first, second string) bool {
	first, second = strings.ToLower(first), strings.ToLower(second)
	return first == second
}

// storedEmail is the address Keycloak keeps of one that was sent to its Admin API: in lower case, letters outside ASCII as well (measured
// with 26.8.1: Ümit@… becomes ümit@…, the Kelvin sign k, the Angstrom sign å). AddUser and SetEmail store what the test gives them.
func storedEmail(email string) string {
	return strings.ToLower(email)
}

// findByEmailLocked finds a user by e-mail address (case-insensitive); the caller holds the mutex.
func (server *Server) findByEmailLocked(email string) (string, *User) {
	for _, id := range server.userOrder {
		if equalsInLowerCase(server.users[id].Email, email) {
			return id, server.users[id]
		}
	}
	return "", nil
}

// findByLoginLocked finds the user of a login as Keycloak does with "Login with email": by e-mail address, then by user
// name. The user name stays when the address changes, so the old address goes on working. The caller holds the mutex.
func (server *Server) findByLoginLocked(login string) (string, *User) {
	if id, user := server.findByEmailLocked(login); user != nil {
		return id, user
	}
	for _, id := range server.userOrder {
		if equalsInLowerCase(server.users[id].Username, login) {
			return id, server.users[id]
		}
	}
	return "", nil
}

// ---------- Discovery and keys ----------

// issuerLocked returns the issuer the fake announces; the caller holds the mutex.
func (server *Server) issuerLocked() string {
	if server.advertisedIssuer != "" {
		return server.advertisedIssuer
	}
	return server.IssuerURL()
}

// serveDiscovery answers GET .../.well-known/openid-configuration.
func (server *Server) serveDiscovery(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	issuer := server.issuerLocked()
	server.mutex.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                issuer + "/protocol/openid-connect/auth",
		"token_endpoint":                        issuer + "/protocol/openid-connect/token",
		"jwks_uri":                              issuer + "/protocol/openid-connect/certs",
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

// serveKeys answers GET .../protocol/openid-connect/certs with the public key.
func (server *Server) serveKeys(w http.ResponseWriter, r *http.Request) {
	publicKey := realmKey.PublicKey
	writeJSON(w, http.StatusOK, map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": keyID,
		"n": base64.RawURLEncoding.EncodeToString(publicKey.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(publicKey.E)).Bytes()),
	}}})
}

// ---------- Token endpoint ----------

// serveToken answers POST .../protocol/openid-connect/token for the grants password and
// client_credentials. Client credentials come from basic auth (URL-encoded, as oauth2 sends them) or the form.
func (server *Server) serveToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "unreadable form")
		return
	}
	server.noteLogin(r)
	server.mutex.Lock()
	tokenAnswer := server.tokenAnswer
	server.mutex.Unlock()
	if tokenAnswer != nil {
		tokenAnswer(w, r)
		return
	}
	if hasOverlongField(r.PostForm) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	clientID, clientSecret := r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	if basicID, basicSecret, hasBasic := r.BasicAuth(); hasBasic {
		clientID, _ = url.QueryUnescape(basicID)
		clientSecret, _ = url.QueryUnescape(basicSecret)
	}

	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.tokenRequestCount++
	if clientID != server.clientID || clientSecret != server.clientSecret {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "Invalid client or Invalid client credentials")
		return
	}

	switch r.PostForm.Get("grant_type") {
	case "client_credentials":
		token := fmt.Sprintf("service-account-token-%d", server.tokenRequestCount)
		server.serviceAccountTokens[token] = true
		writeJSON(w, http.StatusOK, map[string]any{"access_token": token, "token_type": "Bearer", "expires_in": 300})
	case "password":
		server.servePasswordGrantLocked(w, clientID, r.PostForm)
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "grant type not supported")
	}
}

// MaxFormFieldLength is how many characters Keycloak takes in one field of a form (Quarkus, measured with 26.8.1). It answers
// a longer one with 413 before it looks at client or user.
const MaxFormFieldLength = 131072

// hasOverlongField reports whether a field of the form is longer than Keycloak takes.
func hasOverlongField(form url.Values) bool {
	for _, values := range form {
		for _, value := range values {
			if len(value) > MaxFormFieldLength {
				return true
			}
		}
	}
	return false
}

// servePasswordGrantLocked checks the user and answers with an access and an ID token. The order is that of the real Keycloak, measured
// with 26.8.1, also with its brute force detection: only the right password learns that the account is disabled or not fully set up.
// A wrong or missing code gets the answer of a wrong password. The caller holds the mutex.
func (server *Server) servePasswordGrantLocked(w http.ResponseWriter, clientID string, form url.Values) {
	id, user := server.findByLoginLocked(form.Get("username"))
	if user == nil || user.Password == "" || user.Password != form.Get("password") {
		server.countFailedLoginLocked(id)
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Invalid user credentials")
		return
	}
	if !user.IsEnabled {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Account disabled")
		return
	}
	isCodeAccepted, isCodeChecked := server.checkCodeLocked(id, form.Get("totp"))
	if !isCodeAccepted {
		server.countFailedLoginLocked(id)
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Invalid user credentials")
		return
	}
	if len(user.RequiredActions) > 0 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "Account is not fully set up")
		return
	}
	now := time.Now()
	claims := map[string]any{
		"iss": server.issuerLocked(), "sub": id, "aud": clientID,
		"exp": now.Add(5 * time.Minute).Unix(), "iat": now.Unix(),
		"email": user.Email, "email_verified": user.IsEmailVerified, "preferred_username": user.Username,
		"given_name": user.FirstName, "family_name": user.LastName,
	}
	if server.codes.methodsClaim != nil {
		claims["amr"] = server.codes.methodsClaim(isCodeChecked)
	}
	idToken, err := server.signIDTokenLocked(claims)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": "user-access-token", "token_type": "Bearer", "expires_in": 300, "id_token": idToken,
	})
}

// signIDTokenLocked builds a JWT signed with RS256 using only the standard library.
func (server *Server) signIDTokenLocked(claims map[string]any) (string, error) {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": keyID})
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	key := realmKey
	if server.signsWithForeignKey {
		key = foreignKey
	}
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// ---------- Admin REST API ----------

// requireServiceAccount lets a request through only with a Bearer token that the
// client_credentials grant handed out; otherwise 401.
func (server *Server) requireServiceAccount(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, hasBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		server.mutex.Lock()
		isKnownToken := hasBearer && server.serviceAccountTokens[token]
		server.mutex.Unlock()
		if !isKnownToken {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "HTTP 401 Unauthorized"})
			return
		}
		next(w, r)
	}
}

// userRepresentation is the JSON of a user in the Admin API.
func userRepresentation(id string, user *User) map[string]any {
	return map[string]any{
		"id": id, "username": user.Username, "email": user.Email, "firstName": user.FirstName,
		"lastName": user.LastName, "enabled": user.IsEnabled, "emailVerified": user.IsEmailVerified,
	}
}

// serveCountUsers answers GET /users/count with a plain number.
func (server *Server) serveCountUsers(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	count := len(server.userOrder)
	server.mutex.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(strconv.Itoa(count)))
}

// AnswerTokenRequests lets answer reply to every token request instead of the fake: with a status Keycloak or a
// proxy in front of it would send, or not at all until the request ends. nil brings the normal answers back.
func (server *Server) AnswerTokenRequests(answer http.HandlerFunc) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.tokenAnswer = answer
}

// BlockUserList holds every paged user list (GET /users?first=&max=, the account step of a
// full run) until release is called; searches by e-mail pass. reached is closed once the
// first list request waits. Lets tests act while a full run is busy.
func (server *Server) BlockUserList() (reached <-chan struct{}, release func()) {
	block := &requestBlock{reached: make(chan struct{}), released: make(chan struct{})}
	server.mutex.Lock()
	server.userListBlock = block
	server.mutex.Unlock()
	var releaseOnce sync.Once
	return block.reached, func() {
		releaseOnce.Do(func() {
			server.mutex.Lock()
			server.userListBlock = nil
			server.mutex.Unlock()
			close(block.released)
		})
	}
}

// waitForUserListBlock waits while a paged user list is blocked (or the request ends).
func (server *Server) waitForUserListBlock(r *http.Request) {
	server.mutex.Lock()
	block := server.userListBlock
	if block != nil && !block.isReached {
		block.isReached = true
		close(block.reached)
	}
	server.mutex.Unlock()
	if block == nil {
		return
	}
	select {
	case <-block.released:
	case <-r.Context().Done():
	}
}

// serveListUsers answers GET /users?email=&exact=true and GET /users?first=&max=.
func (server *Server) serveListUsers(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if query.Get("email") == "" {
		server.waitForUserListBlock(r)
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()

	found := []map[string]any{}
	if email := query.Get("email"); email != "" {
		for _, id := range server.userOrder {
			user := server.users[id]
			isMatch := strings.Contains(strings.ToLower(user.Email), strings.ToLower(email))
			if query.Get("exact") == "true" {
				isMatch = equalsInLowerCase(user.Email, email)
			}
			if isMatch {
				found = append(found, userRepresentation(id, user))
			}
		}
		writeJSON(w, http.StatusOK, found)
		return
	}
	first, _ := strconv.Atoi(query.Get("first"))
	maximum, err := strconv.Atoi(query.Get("max"))
	if err != nil {
		maximum = 100
	}
	for position, id := range server.userOrder {
		if position >= first && len(found) < maximum {
			found = append(found, userRepresentation(id, server.users[id]))
		}
	}
	writeJSON(w, http.StatusOK, found)
}

// passwordTooShortLocked reports whether the password violates the policy; the caller holds the mutex.
func (server *Server) passwordTooShortLocked(password string) bool {
	return len(password) < server.minimumPasswordLen
}

// writePasswordPolicyError answers like Keycloak when a password violates the policy (measured with 26.0.0 and 26.8.1): other
// than for a refused name (writeRefusals) there is no errorMessage.
func (server *Server) writePasswordPolicyError(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, map[string]string{
		"error":             "invalidPasswordMinLengthMessage",
		"error_description": fmt.Sprintf("Invalid password: minimum length %d.", server.minimumPasswordLen),
	})
}

// isUsernameTakenLocked reports whether another user than exceptID has this user name, for example as the address it had
// before a change. The caller holds the mutex.
func (server *Server) isUsernameTakenLocked(username, exceptID string) bool {
	for id, user := range server.users {
		if id != exceptID && equalsInLowerCase(user.Username, username) {
			return true
		}
	}
	return false
}

// refusedNameCharacters are the characters Keycloak does not take in a first or last name (validator
// person-name-prohibited-characters of the default user profile, measured with 26.8.1), besides control characters.
const refusedNameCharacters = "<>&\"$%!#?§;*~/\\|^=[]{}()"

// refusedNames returns the refusals of a first and a last name Keycloak does not take, none for good ones.
func refusedNames(firstName, lastName string) []map[string]any {
	var refusals []map[string]any
	for _, name := range []struct{ field, value string }{{"lastName", lastName}, {"firstName", firstName}} {
		if strings.ContainsAny(name.value, refusedNameCharacters) || strings.ContainsFunc(name.value, unicode.IsControl) {
			refusals = append(refusals, map[string]any{"field": name.field,
				"errorMessage": "error-person-name-invalid-character", "params": []string{name.field}})
		}
	}
	return refusals
}

// writeRefusals answers 400 like Keycloak: a single refusal is the body itself, several are a list.
func writeRefusals(w http.ResponseWriter, refusals []map[string]any) {
	if len(refusals) == 1 {
		writeJSON(w, http.StatusBadRequest, refusals[0])
		return
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{"errors": refusals})
}

// serveCreateUser answers POST /users: 201 with Location, 409 for a duplicate e-mail address or user name, 400 for a
// refused name or a weak password.
func (server *Server) serveCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username      string `json:"username"`
		Email         string `json:"email"`
		FirstName     string `json:"firstName"`
		LastName      string `json:"lastName"`
		Enabled       bool   `json:"enabled"`
		EmailVerified bool   `json:"emailVerified"`
		Credentials   []struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"credentials"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "invalid body"})
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if _, existing := server.findByEmailLocked(body.Email); existing != nil || server.isUsernameTakenLocked(body.Username, "") {
		writeJSON(w, http.StatusConflict, map[string]string{"errorMessage": "User exists with same username"})
		return
	}
	if refusals := refusedNames(body.FirstName, body.LastName); len(refusals) > 0 {
		writeRefusals(w, refusals)
		return
	}
	password := ""
	for _, credential := range body.Credentials {
		if credential.Type == "password" {
			password = credential.Value
			if server.passwordTooShortLocked(password) {
				server.writePasswordPolicyError(w)
				return
			}
		}
	}
	id := server.addUserLocked(User{
		Username: body.Username, Email: storedEmail(body.Email), Password: password, FirstName: body.FirstName, LastName: body.LastName,
		IsEnabled: body.Enabled, IsEmailVerified: body.EmailVerified,
	})
	w.Header().Set("Location", server.httpServer.URL+"/admin/realms/"+RealmName+"/users/"+id)
	w.WriteHeader(http.StatusCreated)
}

// serveGetUser answers GET /users/{id} with the full representation.
func (server *Server) serveGetUser(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	user, found := server.users[r.PathValue("id")]
	if !found {
		writeNotFound(w, userNotFound)
		return
	}
	writeJSON(w, http.StatusOK, userRepresentation(r.PathValue("id"), user))
}

// serveUpdateUser answers PUT /users/{id}: applies e-mail address, names, enabled and emailVerified, and the user
// name if the realm allows it (SetAllowsUsernameChanges), otherwise another one is refused. A name with characters
// Keycloak does not take is refused as well, also one that is stored already, and nothing is changed then. A changed address alone
// leaves emailVerified as it was (409 if the e-mail address or user name is taken by another user). Like Keycloak with a user profile it
// does not accept a partial representation: a missing key answers 400, which keeps the client
// honest about "GET the whole user, change, PUT it back".
func (server *Server) serveUpdateUser(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "invalid body"})
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	server.updateRequestCount++
	user, found := server.users[r.PathValue("id")]
	if !found {
		writeNotFound(w, userNotFound)
		return
	}
	var representation struct {
		Username  string `json:"username"`
		Email     string `json:"email"`
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		Enabled   bool   `json:"enabled"`
	}
	for _, key := range []string{"username", "email", "firstName", "lastName", "enabled"} {
		if _, hasKey := body[key]; !hasKey {
			writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "incomplete representation"})
			return
		}
	}
	rawBody, _ := json.Marshal(body)
	if json.Unmarshal(rawBody, &representation) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "invalid body"})
		return
	}
	refusals := refusedNames(representation.FirstName, representation.LastName)
	if !server.allowsNewUsernames && !strings.EqualFold(representation.Username, user.Username) {
		writeRefusals(w, append([]map[string]any{{"field": "username", "errorMessage": "error-user-attribute-read-only",
			"params": []string{"username"}}}, refusals...))
		return
	}
	if server.isUsernameTakenLocked(representation.Username, r.PathValue("id")) {
		writeJSON(w, http.StatusConflict, map[string]string{"errorMessage": "User exists with same username"})
		return
	}
	if otherID, other := server.findByEmailLocked(representation.Email); other != nil && otherID != r.PathValue("id") {
		writeJSON(w, http.StatusConflict, map[string]string{"errorMessage": "User exists with same email"})
		return
	}
	if len(refusals) > 0 {
		writeRefusals(w, refusals)
		return
	}
	user.Username, user.Email = representation.Username, storedEmail(representation.Email)
	user.FirstName, user.LastName, user.IsEnabled = representation.FirstName, representation.LastName, representation.Enabled
	// emailVerified is optional in the representation; applied when present
	if rawVerified, hasVerified := body["emailVerified"]; hasVerified {
		var isEmailVerified bool
		if json.Unmarshal(rawVerified, &isEmailVerified) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "invalid body"})
			return
		}
		user.IsEmailVerified = isEmailVerified
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveResetPassword answers PUT /users/{id}/reset-password (400 on a weak password). Like Keycloak (measured with 26.8.1) it takes the
// password of a disabled user as well: 204, the user stays disabled. Not imitated: with the policy passwordHistory
// Keycloak refuses the same password the second time (400, invalidPasswordHistoryMessage), so the app must not send it twice.
func (server *Server) serveResetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Value string `json:"value"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "invalid body"})
		return
	}
	server.mutex.Lock()
	beforePasswordReset := server.beforePasswordReset
	server.mutex.Unlock()
	if beforePasswordReset != nil {
		beforePasswordReset()
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	user, found := server.users[r.PathValue("id")]
	if !found {
		writeNotFound(w, userNotFound)
		return
	}
	if server.passwordTooShortLocked(body.Value) {
		server.writePasswordPolicyError(w)
		return
	}
	user.Password = body.Value
	if server.losesPasswordAnswers {
		panic(http.ErrAbortHandler) // net/http closes the connection without logging anything
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveCredentials answers GET /users/{id}/credentials: one entry each for a password and a code that is set up.
// A password in a directory is missing (KeepPasswordInDirectory).
func (server *Server) serveCredentials(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	user, found := server.users[r.PathValue("id")]
	if !found {
		writeNotFound(w, userNotFound)
		return
	}
	credentials := []map[string]any{}
	if user.Password != "" && !server.codes.directoryUsers[r.PathValue("id")] {
		credentials = append(credentials, map[string]any{"id": "credential-1", "type": "password"})
	}
	if _, isSetUp := server.codes.validCodes[r.PathValue("id")]; isSetUp {
		credentials = append(credentials, map[string]any{"id": "credential-2", "type": "otp"})
	}
	writeJSON(w, http.StatusOK, credentials)
}

// ---------- Admin REST API: groups ----------

// groupRepresentation is the JSON of a group in the Admin API.
func (server *Server) groupRepresentationLocked(id string) map[string]any {
	return map[string]any{"id": id, "name": server.groups[id].Name, "path": server.pathLocked(id)}
}

// The texts of Keycloak 26.8.1 for an unknown ID. A membership names the missing group differently.
const (
	userNotFound            = "User not found"
	groupNotFound           = "Could not find group by id"
	membershipGroupNotFound = "Group not found"
)

// writeNotFound answers 404 like Keycloak does for an unknown ID.
func writeNotFound(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusNotFound, map[string]string{"error": message})
}

// pageBounds reads first and max from the query (defaults 0 and 100).
func pageBounds(r *http.Request) (first, maximum int) {
	first, _ = strconv.Atoi(r.URL.Query().Get("first"))
	maximum, err := strconv.Atoi(r.URL.Query().Get("max"))
	if err != nil {
		maximum = 100
	}
	return first, maximum
}

// serveSearchGroups answers GET /groups?search=&exact=true: top-level groups whose name
// matches, plus – like Keycloak – the top-level parent of a matching subgroup. Without
// search it lists all top-level groups.
func (server *Server) serveSearchGroups(w http.ResponseWriter, r *http.Request) {
	search := r.URL.Query().Get("search")
	isExact := r.URL.Query().Get("exact") == "true"
	server.mutex.Lock()
	defer server.mutex.Unlock()

	matches := func(name string) bool {
		switch {
		case search == "":
			return true
		case isExact:
			return name == search
		}
		return strings.Contains(strings.ToLower(name), strings.ToLower(search))
	}
	topLevelIDs := map[string]bool{}
	for id, stored := range server.groups {
		if !matches(stored.Name) {
			continue
		}
		topLevelID := id
		for server.groups[topLevelID].ParentID != "" {
			topLevelID = server.groups[topLevelID].ParentID
		}
		topLevelIDs[topLevelID] = true
	}
	sortedIDs := make([]string, 0, len(topLevelIDs))
	for id := range topLevelIDs {
		sortedIDs = append(sortedIDs, id)
	}
	sort.Strings(sortedIDs)
	found := []map[string]any{}
	for _, id := range sortedIDs {
		found = append(found, server.groupRepresentationLocked(id))
	}
	writeJSON(w, http.StatusOK, found)
}

// createGroupFromRequest creates a group below parentID ("" = top level) from the request body:
// 201 with Location, 409 for a sibling with the same name, 400 if the body names an id.
func (server *Server) createGroupFromRequest(w http.ResponseWriter, r *http.Request, parentID string) {
	var body map[string]any
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "invalid body"})
		return
	}
	// An id would make Keycloak move an existing group below the parent instead of creating one
	if _, hasID := body["id"]; hasID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "id not allowed when creating a group"})
		return
	}
	name, _ := body["name"].(string)
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if parentID != "" {
		if _, found := server.groups[parentID]; !found {
			writeNotFound(w, groupNotFound)
			return
		}
	}
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "name required"})
		return
	}
	if server.hasSiblingNamedLocked(parentID, name, "") {
		writeJSON(w, http.StatusConflict, map[string]string{"errorMessage": "Sibling group exists with the same name"})
		return
	}
	id := server.addGroupLocked(parentID, name)
	w.Header().Set("Location", server.httpServer.URL+"/admin/realms/"+RealmName+"/groups/"+id)
	w.WriteHeader(http.StatusCreated)
}

// serveCreateTopLevelGroup answers POST /groups.
func (server *Server) serveCreateTopLevelGroup(w http.ResponseWriter, r *http.Request) {
	server.createGroupFromRequest(w, r, "")
}

// serveCreateChildGroup answers POST /groups/{id}/children.
func (server *Server) serveCreateChildGroup(w http.ResponseWriter, r *http.Request) {
	server.createGroupFromRequest(w, r, r.PathValue("id"))
}

// serveGetGroup answers GET /groups/{id}.
func (server *Server) serveGetGroup(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if _, found := server.groups[r.PathValue("id")]; !found {
		writeNotFound(w, groupNotFound)
		return
	}
	writeJSON(w, http.StatusOK, server.groupRepresentationLocked(r.PathValue("id")))
}

// serveRenameGroup answers PUT /groups/{id}: renames the group (409 on a sibling with the name).
func (server *Server) serveRenameGroup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body) != nil || body.Name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"errorMessage": "invalid body"})
		return
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	stored, found := server.groups[r.PathValue("id")]
	if !found {
		writeNotFound(w, groupNotFound)
		return
	}
	if server.hasSiblingNamedLocked(stored.ParentID, body.Name, r.PathValue("id")) {
		writeJSON(w, http.StatusConflict, map[string]string{"errorMessage": "Sibling group exists with the same name"})
		return
	}
	stored.Name = body.Name
	w.WriteHeader(http.StatusNoContent)
}

// serveDeleteGroup answers DELETE /groups/{id}: removes the group with all subgroups and memberships.
func (server *Server) serveDeleteGroup(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if _, found := server.groups[r.PathValue("id")]; !found {
		writeNotFound(w, groupNotFound)
		return
	}
	var deleteSubtree func(id string)
	deleteSubtree = func(id string) {
		for _, childID := range server.childIDsLocked(id) {
			deleteSubtree(childID)
		}
		delete(server.groups, id)
	}
	deleteSubtree(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// serveListChildGroups answers GET /groups/{id}/children?first=&max=.
func (server *Server) serveListChildGroups(w http.ResponseWriter, r *http.Request) {
	first, maximum := pageBounds(r)
	server.mutex.Lock()
	defer server.mutex.Unlock()
	if _, found := server.groups[r.PathValue("id")]; !found {
		writeNotFound(w, groupNotFound)
		return
	}
	found := []map[string]any{}
	for position, childID := range server.childIDsLocked(r.PathValue("id")) {
		if position >= first && len(found) < maximum {
			found = append(found, server.groupRepresentationLocked(childID))
		}
	}
	writeJSON(w, http.StatusOK, found)
}

// serveListGroupMembers answers GET /groups/{id}/members?first=&max=, ordered by user ID.
func (server *Server) serveListGroupMembers(w http.ResponseWriter, r *http.Request) {
	first, maximum := pageBounds(r)
	server.mutex.Lock()
	defer server.mutex.Unlock()
	stored, found := server.groups[r.PathValue("id")]
	if !found {
		writeNotFound(w, groupNotFound)
		return
	}
	memberIDs := make([]string, 0, len(stored.Members))
	for memberID := range stored.Members {
		memberIDs = append(memberIDs, memberID)
	}
	sort.Strings(memberIDs)
	members := []map[string]any{}
	for position, memberID := range memberIDs {
		if position >= first && len(members) < maximum {
			members = append(members, userRepresentation(memberID, server.users[memberID]))
		}
	}
	writeJSON(w, http.StatusOK, members)
}

// membershipGroupLocked returns the group of a membership request; if it or the user is unknown it answers 404 and
// returns nil. The caller holds the mutex.
func (server *Server) membershipGroupLocked(w http.ResponseWriter, r *http.Request) *group {
	if _, userFound := server.users[r.PathValue("uid")]; !userFound {
		writeNotFound(w, userNotFound)
		return nil
	}
	stored, groupFound := server.groups[r.PathValue("gid")]
	if !groupFound {
		writeNotFound(w, membershipGroupNotFound)
		return nil
	}
	return stored
}

// serveAddUserToGroup answers PUT /users/{uid}/groups/{gid} (204; 404 for an unknown user or group).
func (server *Server) serveAddUserToGroup(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	defer server.mutex.Unlock()
	stored := server.membershipGroupLocked(w, r)
	if stored == nil {
		return
	}
	stored.Members[r.PathValue("uid")] = true
	w.WriteHeader(http.StatusNoContent)
}

// serveRemoveUserFromGroup answers DELETE /users/{uid}/groups/{gid} (204 also for a non-member;
// 404 for an unknown user or group).
func (server *Server) serveRemoveUserFromGroup(w http.ResponseWriter, r *http.Request) {
	server.mutex.Lock()
	beforeGroupRemoval := server.beforeGroupRemoval
	server.mutex.Unlock()
	if beforeGroupRemoval != nil {
		beforeGroupRemoval()
	}
	server.mutex.Lock()
	defer server.mutex.Unlock()
	stored := server.membershipGroupLocked(w, r)
	if stored == nil {
		return
	}
	delete(stored.Members, r.PathValue("uid"))
	w.WriteHeader(http.StatusNoContent)
}

// ---------- Helpers ----------

// writeJSON answers with a JSON body.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeOAuthError answers like the token endpoint of Keycloak does.
func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}
