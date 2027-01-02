// Keycloak users through the Admin REST API: find, list, create and change them.

package keycloak

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"respawn/internal/auth"
)

// AdminUser is the part of Keycloak's UserRepresentation that Respawn reads.
type AdminUser struct {
	ID              string `json:"id"`
	Email           string `json:"email"`
	IsEmailVerified bool   `json:"emailVerified"`
	IsEnabled       bool   `json:"enabled"`
	Username        string `json:"username"`
	FirstName       string `json:"firstName"`
	LastName        string `json:"lastName"`
}

// HasExactEmail reports whether email is the address of this user, apart from upper and lower case (auth.IsSameEmail). FindUserByEmail
// is not that strict, just like Keycloak itself (26.8.1): it puts both sides into lower case, which turns the Kelvin sign (U+212A) into a k.
// Those are two mailboxes, so whoever has proven one of them is not the owner of the other. Ask this before an account of
// Respawn is linked to the user or changes its password.
func (user AdminUser) HasExactEmail(email string) bool {
	return auth.IsSameEmail(user.Email, email)
}

// IsStoredAs reports whether an address in Keycloak is what it makes of email: it stores addresses in lower case (measured with
// 26.8.1). So it says whether there is anything to send or to take over, not whether both are the same mailbox (auth.IsSameEmail): the
// Kelvin sign (U+212A) is stored as k, and an account that holds one would otherwise differ for ever. strings.EqualFold does not fit
// either, it takes the long s (U+017F) for an s, and correcting such an address would never arrive.
func IsStoredAs(stored, email string) bool {
	stored, lowerEmail := strings.ToLower(stored), strings.ToLower(email)
	if stored == lowerEmail || !strings.ContainsRune(email, '\u03A3') {
		return stored == lowerEmail
	}
	// Java writes a capital sigma at the end of a word as final sigma, Go does not know about words, so either will do. Only for a
	// capital one: the two small ones are stored as they are and make two mailboxes
	const finalSigma, sigma = "\u03C2", "\u03C3"
	return strings.ReplaceAll(stored, finalSigma, sigma) == strings.ReplaceAll(lowerEmail, finalSigma, sigma)
}

// NewUser is a user to create. An empty Password creates the account without one
// (on purpose, later versions do that for users who set their password afterwards).
type NewUser struct {
	Email     string
	FirstName string
	LastName  string
	Password  string
	// IsEmailVerified: the address is confirmed in Respawn. Left out it is not: other apps take a verified address for proof
	// that the mailbox belongs to this person, and an account here may have any address that nobody has proven. Confirming
	// it later sets it in Keycloak as well (AccountChanges).
	IsEmailVerified bool
	// IsAwaitingEmailConfirmation creates the user disabled: a self-registration that must confirm its address first
	// (internal/emailconfirm) must not log in to other apps through Keycloak before. Confirming enables it.
	IsAwaitingEmailConfirmation bool
}

// FindUserByEmail returns the user with this e-mail address, or nil if none exists. Case does not matter, and some characters
// that only look alike count as equal: whoever takes the user for the owner of email asks AdminUser.HasExactEmail as well.
func (c *Client) FindUserByEmail(ctx context.Context, email string) (*AdminUser, error) {
	query := url.Values{"email": {email}, "exact": {"true"}}
	response, err := c.callAdmin(ctx, http.MethodGet, "/users", query, nil)
	if err != nil {
		return nil, err
	}
	if !response.isSuccess() {
		return nil, response.errorFor()
	}
	var foundUsers []AdminUser
	if err := json.Unmarshal(response.Body, &foundUsers); err != nil {
		return nil, fmt.Errorf("%w: reading user list: %w", ErrUnavailable, err)
	}
	for i := range foundUsers {
		if strings.EqualFold(foundUsers[i].Email, email) {
			return &foundUsers[i], nil
		}
	}
	return nil, nil
}

// ListUsers returns one page of the realm's users (GET /users?first=&max=), in Keycloak's
// order. Callers page through by raising first until a page is shorter than max.
func (c *Client) ListUsers(ctx context.Context, first, max int) ([]AdminUser, error) {
	query := url.Values{
		"first":               {strconv.Itoa(first)},
		"max":                 {strconv.Itoa(max)},
		"briefRepresentation": {"true"},
	}
	response, err := c.callAdmin(ctx, http.MethodGet, "/users", query, nil)
	if err != nil {
		return nil, err
	}
	if !response.isSuccess() {
		return nil, response.errorFor()
	}
	var users []AdminUser
	if err := json.Unmarshal(response.Body, &users); err != nil {
		return nil, fmt.Errorf("%w: reading user list: %w", ErrUnavailable, err)
	}
	return users, nil
}

// CreateUser creates an enabled user – a disabled one while the account awaits the confirmation of its address –
// and returns the new subject. The address counts as verified only if NewUser says so. ErrEmailTaken on a duplicate, *PasswordPolicyError if Keycloak refuses the password, ErrAccountRefused
// for another value (*NameRefusedError for a name). Keycloak checks the names before the password and creates nothing
// if it refuses anything.
func (c *Client) CreateUser(ctx context.Context, user NewUser) (string, error) {
	// The e-mail address doubles as user name, so logging in with it works in Keycloak as well
	representation := map[string]any{
		"username":      user.Email,
		"email":         user.Email,
		"firstName":     user.FirstName,
		"lastName":      user.LastName,
		"enabled":       !user.IsAwaitingEmailConfirmation,
		"emailVerified": user.IsEmailVerified,
	}
	if user.Password != "" {
		representation["credentials"] = []map[string]any{{"type": "password", "value": user.Password, "temporary": false}}
	}
	response, err := c.callAdmin(ctx, http.MethodPost, "/users", nil, representation)
	if err != nil {
		return "", err
	}
	switch {
	case response.isSuccess():
		location := response.Header.Get("Location")
		subject := path.Base(location)
		if location == "" || subject == "." || subject == "/" {
			return "", fmt.Errorf("%w: create user answered without Location", ErrUnavailable)
		}
		return subject, nil
	case response.Status == http.StatusConflict:
		return "", ErrEmailTaken
	}
	if policyError := response.passwordPolicyError(); policyError != nil {
		return "", policyError
	}
	if refusal := response.accountRefusal(); refusal != nil {
		return "", refusal
	}
	return "", response.errorFor()
}

// SetPassword replaces the user's password (not temporary). *PasswordPolicyError if Keycloak refuses it.
func (c *Client) SetPassword(ctx context.Context, subject, password string) error {
	body := map[string]any{"type": "password", "value": password, "temporary": false}
	response, err := c.callAdmin(ctx, http.MethodPut, userPathOf(subject)+"/reset-password", nil, body)
	if err != nil {
		return err
	}
	if response.isSuccess() {
		return nil
	}
	if policyError := response.passwordPolicyError(); policyError != nil {
		return policyError
	}
	return response.errorFor()
}

// LoginMethods is what a user has set up in Keycloak for logging in.
type LoginMethods struct {
	HasPassword bool
	HasCode     bool // a one-time code of an app. Whether a login through Respawn needs it depends on the flow in Keycloak
}

// LoginMethods returns what the user has set up in Keycloak for logging in. A password in a directory (LDAP) counts as well:
// Keycloak 26.8.1 lists it among the credentials of the user, 26.0.0 does not, so without one there it takes a second question. Both
// versions answer that one alike. Without it an outdated local copy would count as right and overwrite the password in the directory.
func (c *Client) LoginMethods(ctx context.Context, subject string) (LoginMethods, error) {
	response, err := c.callAdmin(ctx, http.MethodGet, userPathOf(subject)+"/credentials", nil, nil)
	if err != nil {
		return LoginMethods{}, err
	}
	if !response.isSuccess() {
		return LoginMethods{}, response.errorFor()
	}
	var credentials []struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(response.Body, &credentials); err != nil {
		return LoginMethods{}, fmt.Errorf("%w: reading credentials: %w", ErrUnavailable, err)
	}
	var methods LoginMethods
	for _, credential := range credentials {
		switch credential.Type {
		case "password":
			methods.HasPassword = true
		case "otp":
			methods.HasCode = true
		}
	}
	if !methods.HasPassword {
		if methods.HasPassword, err = c.hasPasswordInDirectory(ctx, subject); err != nil {
			return LoginMethods{}, err
		}
	}
	return methods, nil
}

// hasPasswordInDirectory reports whether the user comes from a directory (user storage) that has a password for it. For an ordinary
// account the answer is no, also for one with a password.
func (c *Client) hasPasswordInDirectory(ctx context.Context, subject string) (bool, error) {
	response, err := c.callAdmin(ctx, http.MethodGet, userPathOf(subject)+"/configured-user-storage-credential-types", nil, nil)
	if err != nil {
		return false, err
	}
	if !response.isSuccess() {
		return false, response.errorFor()
	}
	var types []string
	if err := json.Unmarshal(response.Body, &types); err != nil {
		return false, fmt.Errorf("%w: reading credential types of the directory: %w", ErrUnavailable, err)
	}
	return slices.Contains(types, "password"), nil
}

// StoredEmail is the e-mail address Keycloak has for a user and whether it is verified there.
type StoredEmail struct {
	Address    string
	IsVerified bool
}

// UpdateEmail changes the e-mail address of a user like UpdateAccount: a new one is not verified any more. isNewMailbox: it is
// not the one the account had in Respawn (auth.IsSameEmail). Then it is not verified either if Keycloak stores both as the same one,
// because only the other mailbox was proven. It returns what Keycloak had before, for a caller that has to put it back; that need not be the address Respawn has.
// ErrEmailTaken if another user has the address.
func (c *Client) UpdateEmail(ctx context.Context, subject, email string, isNewMailbox bool) (previous StoredEmail, err error) {
	changes := AccountChanges{Email: &email}
	if isNewMailbox {
		isEmailVerified := false
		changes.IsEmailVerified = &isEmailVerified
	}
	return c.updateAccount(ctx, subject, changes)
}

// ---------- Users: read and update ----------

// userPathOf is the Admin API path of a user.
func userPathOf(subject string) string {
	return "/users/" + url.PathEscape(subject)
}

// AccountChanges lists the fields of a Keycloak user to change; nil = leave unchanged.
type AccountChanges struct {
	// Email also sets the user name (Respawn uses the e-mail address as user name), which Keycloak only takes over if
	// the realm allows changing it. An address that really changes is no longer verified, unless IsEmailVerified
	// says otherwise.
	Email     *string
	FirstName *string
	LastName  *string
	IsEnabled *bool
	// IsEmailVerified sets Keycloak's emailVerified: true after the address was confirmed in Respawn, false when an
	// unproven one is put back.
	IsEmailVerified *bool
}

// isEmpty reports whether nothing is to be changed.
func (changes AccountChanges) isEmpty() bool {
	return changes.Email == nil && changes.FirstName == nil && changes.LastName == nil && changes.IsEnabled == nil &&
		changes.IsEmailVerified == nil
}

// GetUser returns one user by subject; ErrNotFound if Keycloak does not know it.
func (c *Client) GetUser(ctx context.Context, subject string) (*AdminUser, error) {
	response, err := c.callAdmin(ctx, http.MethodGet, userPathOf(subject), nil, nil)
	if err != nil {
		return nil, err
	}
	if response.Status == http.StatusNotFound {
		return nil, c.confirmNotFound(ctx, response)
	}
	if !response.isSuccess() {
		return nil, response.errorFor()
	}
	var user AdminUser
	if err := json.Unmarshal(response.Body, &user); err != nil {
		return nil, fmt.Errorf("%w: reading user: %w", ErrUnavailable, err)
	}
	return &user, nil
}

// UpdateAccount changes the given fields of a user. It reads the full user representation,
// sets only the changed keys and sends the whole object back: Keycloak 24+ (user profile)
// may clear attributes that a partial representation leaves out, so GET + PUT keeps
// everything else intact. Nothing to change means no request at all, and values that
// Keycloak already has mean no PUT – the periodic synchronisation passes all fields of every
// account and must not write each time.
// ErrNotFound for an unknown user, ErrEmailTaken if another user has the address, ErrAccountRefused if Keycloak does not
// take a value. It checks the whole object, so a stored value it would not take today refuses any other change as well.
func (c *Client) UpdateAccount(ctx context.Context, subject string, changes AccountChanges) error {
	if changes.isEmpty() {
		return nil
	}
	_, err := c.updateAccount(ctx, subject, changes)
	return err
}

// SetEnabled lets the user log in to Keycloak, or no longer; UpdateAccount with only this field.
func (c *Client) SetEnabled(ctx context.Context, subject string, isEnabled bool) error {
	return c.UpdateAccount(ctx, subject, AccountChanges{IsEnabled: &isEnabled})
}

// updateAccount is the body of UpdateAccount; previous is the e-mail address in Keycloak before the change.
func (c *Client) updateAccount(ctx context.Context, subject string, changes AccountChanges) (previous StoredEmail, err error) {
	userPath := userPathOf(subject)

	// 1. Read the full representation
	response, err := c.callAdmin(ctx, http.MethodGet, userPath, nil, nil)
	if err != nil {
		return StoredEmail{}, err
	}
	if response.Status == http.StatusNotFound {
		return StoredEmail{}, c.confirmNotFound(ctx, response)
	}
	if !response.isSuccess() {
		return StoredEmail{}, response.errorFor()
	}
	var representation map[string]any
	if err := json.Unmarshal(response.Body, &representation); err != nil || representation == nil {
		return StoredEmail{}, fmt.Errorf("%w: reading user", ErrUnavailable)
	}
	storedUsername := representation["username"]
	previous.Address, _ = representation["email"].(string)
	previous.IsVerified, _ = representation["emailVerified"].(bool)

	// 2. Set only the changed keys
	if !changes.applyTo(representation) {
		return previous, nil
	}

	// 3. Send the whole object back. The user name follows the e-mail address, but by default a realm does not let it
	// change ("Edit username"), and an address may be no valid name. Keycloak then refuses everything, so the name
	// stays; logging in with the new address works anyway
	response, err = c.callAdmin(ctx, http.MethodPut, userPath, nil, representation)
	if err == nil && response.refusesUsername() && representation["username"] != storedUsername {
		representation["username"] = storedUsername
		response, err = c.callAdmin(ctx, http.MethodPut, userPath, nil, representation)
	}
	if err != nil {
		return StoredEmail{}, err
	}
	switch {
	case response.isSuccess():
		return previous, nil
	case response.Status == http.StatusNotFound:
		return StoredEmail{}, c.confirmMissing(ctx, response, userPath)
	case response.Status == http.StatusConflict:
		return StoredEmail{}, ErrEmailTaken
	}
	if refusal := response.accountRefusal(); refusal != nil {
		return StoredEmail{}, refusal
	}
	return StoredEmail{}, response.errorFor()
}

// applyTo sets the changed keys in Keycloak's representation of a user and reports whether any value really differs.
func (changes AccountChanges) applyTo(representation map[string]any) (isChanged bool) {
	setValue := func(key string, value any) {
		if representation[key] != value {
			representation[key] = value
			isChanged = true
		}
	}
	if changes.Email != nil {
		// An address that differs only in case is the same and must not cause a PUT on every synchronisation
		currentEmail, _ := representation["email"].(string)
		if !IsStoredAs(currentEmail, *changes.Email) {
			setValue("email", *changes.Email)
			setValue("username", *changes.Email)
			// Keycloak itself would leave the new address verified, and other apps would take the person for its
			// owner. In the same request, so that it is never verified in between
			if changes.IsEmailVerified == nil {
				setValue("emailVerified", false)
			}
		}
	}
	if changes.FirstName != nil {
		setValue("firstName", *changes.FirstName)
	}
	if changes.LastName != nil {
		setValue("lastName", *changes.LastName)
	}
	if changes.IsEnabled != nil {
		setValue("enabled", *changes.IsEnabled)
	}
	if changes.IsEmailVerified != nil {
		setValue("emailVerified", *changes.IsEmailVerified)
	}
	return isChanged
}
