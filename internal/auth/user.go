// Users, roles and effective permissions, plus validation of form input.

package auth

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/messages"
	"respawn/internal/textcheck"
)

// User is an account including its roles (if loaded). The
// personal details (nickname, name, address …) are in the embedded
// Profile – so user.Nickname works directly, also in templates.
type User struct {
	ID        int64
	Profile          // Login uses Profile.Email, display uses Profile.Nickname
	LANCardID string // RFID card for check-in ("LAN-Card"); empty = none, visible only in admin
	IsActive  bool
	// IsFirstAdmin marks the account from the initial setup: it is never deleted or locked and
	// keeps its superuser roles (see migration 0001_accounts.sql).
	IsFirstAdmin bool
	// HasLocalPassword: a bcrypt hash is stored (password_hash is not NULL).
	HasLocalPassword bool
	// KeycloakSubject is the linked Keycloak user ID; empty = not linked.
	KeycloakSubject string
	// EmailConfirmedAt is when the account confirmed its current e-mail address (link in a
	// confirmation mail, internal/emailconfirm); nil = not confirmed. Changing the address
	// empties it again.
	EmailConfirmedAt *time.Time
	// RequiresEmailConfirmation: the account registered itself while Admin → E-Mail asked
	// for a confirmation and may not log in before it confirmed its address.
	RequiresEmailConfirmation bool
	// ColorMode is how the account wants the site to look (Mein Konto -> Farbschema): one of the
	// ColorMode constants.
	ColorMode   string
	LastLoginAt *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Roles       []Role
}

// IsEmailConfirmed reports whether the current e-mail address is confirmed (only confirmed
// addresses receive notification mails).
func (user User) IsEmailConfirmed() bool {
	return user.EmailConfirmedAt != nil
}

// IsAwaitingEmailConfirmation reports whether the login stays locked until the address is
// confirmed: a self-registered account that has not confirmed yet.
func (user User) IsAwaitingEmailConfirmation() bool {
	return user.RequiresEmailConfirmation && user.EmailConfirmedAt == nil
}

// Source tells where the password of the account is checked: "local", "keycloak",
// "keycloak_with_local_copy" or "none" (no password and not linked – only an
// administrator can set one). The admin templates label the values.
func (user User) Source() string {
	switch {
	case user.KeycloakSubject != "" && user.HasLocalPassword:
		return "keycloak_with_local_copy"
	case user.KeycloakSubject != "":
		return "keycloak"
	case user.HasLocalPassword:
		return "local"
	}
	return "none"
}

// RoleIDs returns the IDs of all roles of the user.
func (user User) RoleIDs() []int64 {
	roleIDs := make([]int64, len(user.Roles))
	for index, role := range user.Roles {
		roleIDs[index] = role.ID
	}
	return roleIDs
}

// Access returns the effective permissions from the user's roles.
func (user User) Access() Access {
	return accessFromRoles(user.Roles)
}

// Role bundles permissions. Superuser roles (administrator) implicitly have all
// permissions, default roles are assigned at registration, system roles
// cannot be deleted, team roles make their users team members
// (internal/team), and only those get a Keycloak account (User.BelongsInKeycloak). UserCount is only filled in lists.
type Role struct {
	ID          int64
	Name        string
	Description string
	Color       string
	IsSuperuser bool
	IsDefault   bool
	IsSystem    bool
	IsTeam      bool
	// KeycloakGroupID is the ID of the role's group in Keycloak; empty = not created yet.
	KeycloakGroupID string
	Permissions     []Permission
	UserCount       int
	UpdatedAt       time.Time // version of the role form
}

// Grants reports whether the role grants a permission (superuser roles always).
func (role Role) Grants(permission Permission) bool {
	return role.IsSuperuser || slices.Contains(role.Permissions, permission)
}

// Access is the set of effective permissions (union of all roles).
type Access struct {
	isSuperuser bool
	permissions map[Permission]bool
}

// accessFromRoles unites the permissions of several roles.
func accessFromRoles(roles []Role) Access {
	access := Access{permissions: map[Permission]bool{}}
	for _, role := range roles {
		access.isSuperuser = access.isSuperuser || role.IsSuperuser
		for _, permission := range role.Permissions {
			access.permissions[permission] = true
		}
	}
	return access
}

// IsSuperuser reports whether at least one role grants all permissions.
func (access Access) IsSuperuser() bool { return access.isSuperuser }

// Can reports whether a specific permission is present.
func (access Access) Can(permission Permission) bool {
	return access.isSuperuser || access.permissions[permission]
}

// Covers reports whether access includes at least all permissions of other.
func (access Access) Covers(other Access) bool {
	if access.isSuperuser {
		return true
	}
	if other.isSuperuser {
		return false
	}
	for permission := range other.permissions {
		if !access.permissions[permission] {
			return false
		}
	}
	return true
}

// CurrentUser is the logged-in user of a request. During an impersonation
// this is the impersonated user (with their roles and permissions); the real,
// logged-in user is then in Impersonator.
type CurrentUser struct {
	User
	// Impersonator is the real user who has taken over this account (nil = no impersonation).
	Impersonator *User
	access       Access
	sessionHash  string
	// hasSecondFactor: the session has proven a second factor; during an impersonation that of the real user.
	hasSecondFactor bool
}

// NewCurrentUser builds the user of a request from a loaded account (roles included, they
// decide the permissions). impersonator is the real user during an impersonation, otherwise
// nil; sessionHash identifies the session. The store calls it for every request; the unit
// tests of other packages (admin) build users with given roles through it.
func NewCurrentUser(user User, impersonator *User, sessionHash string) *CurrentUser {
	return &CurrentUser{User: user, Impersonator: impersonator, access: user.Access(), sessionHash: sessionHash}
}

// HasSecondFactor reports whether a second factor was proven for this session, at the login or by setting up a code since then
// (nil-safe). It says nothing about whether the account has set one up.
func (currentUser *CurrentUser) HasSecondFactor() bool {
	return currentUser != nil && currentUser.hasSecondFactor
}

// IsImpersonating reports whether the session currently has taken over another account
// (nil-safe, for templates: {{if .User.IsImpersonating}}).
func (currentUser *CurrentUser) IsImpersonating() bool {
	return currentUser != nil && currentUser.Impersonator != nil
}

// LogAttributes says in a log line who acted: "by" with the account ID and, during an impersonation,
// "impersonator" with the ID of the real user. Only IDs, so no names or addresses get into the log.
// Nil-safe: without a login there is nothing to name. Use: log.Info("…", append(currentUser.LogAttributes(), …)...).
func (currentUser *CurrentUser) LogAttributes() []any {
	if currentUser == nil {
		return nil
	}
	attributes := []any{"by", currentUser.ID}
	if currentUser.Impersonator != nil {
		attributes = append(attributes, "impersonator", currentUser.Impersonator.ID)
	}
	return attributes
}

// SessionTokenHash identifies the login of the request: the SHA-256 hash of the session cookie,
// as the database holds it (sessions.token_hash). Devices for push messages are tied to it, so
// they end with the login. It is not the cookie itself – the token never leaves the session
// middleware – and it must not be shown to anybody or put into a page.
func (currentUser *CurrentUser) SessionTokenHash() string {
	return currentUser.sessionHash
}

// Can is nil-safe so that templates can use {{if .User.Can "…"}} even without login.
func (currentUser *CurrentUser) Can(permission Permission) bool {
	return currentUser != nil && currentUser.access.Can(permission)
}

// CanAny reports whether the user has at least one of the permissions.
func (currentUser *CurrentUser) CanAny(permissions ...Permission) bool {
	for _, permission := range permissions {
		if currentUser.Can(permission) {
			return true
		}
	}
	return false
}

// IsSuperuser reports whether the user is an administrator (nil-safe).
func (currentUser *CurrentUser) IsSuperuser() bool {
	return currentUser != nil && currentUser.access.isSuperuser
}

// CanManage: users may only manage accounts that do not have more permissions than themselves.
func (currentUser *CurrentUser) CanManage(target User) bool {
	return currentUser != nil && currentUser.access.Covers(target.Access())
}

// CanAssign: roles may only be assigned if one owns all their permissions oneself.
func (currentUser *CurrentUser) CanAssign(role Role) bool {
	return currentUser != nil && currentUser.access.Covers(accessFromRoles([]Role{role}))
}

// SessionHash identifies the current session – e.g. to end all other sessions
// on a password change but keep this one.
func (currentUser *CurrentUser) SessionHash() string {
	if currentUser == nil {
		return ""
	}
	return currentUser.sessionHash
}

// ---------- Input & validation ----------

// UserInput is the form data when creating/editing an account.
// LANCardID is only set by user management – registration and "Mein Konto"
// leave the field empty or do not touch it.
type UserInput struct {
	Profile
	LANCardID string
	// Password is the plain password as entered; empty = none or unchanged. Validate checks it, the store
	// ignores it: that takes a PasswordHash.
	Password string
	IsActive bool
	RoleIDs  []int64
	// KeycloakSubject links the new account to a Keycloak user; empty = not linked.
	KeycloakSubject string
	// RequiresEmailConfirmation locks the login of a new account until its address is
	// confirmed (only the self-registration sets it). Ignored when editing.
	RequiresEmailConfirmation bool
	// IsEmailConfirmed creates the account with a confirmed address (Keycloak said
	// email_verified, sample data). Ignored when editing.
	IsEmailConfirmed bool
}

// lanCardIDPattern: 1–64 characters from digits, uppercase letters, colons and
// hyphens – covers the usual output of RFID readers (decimal, hex,
// hex with separators such as "04:A1:B2:C3").
var lanCardIDPattern = regexp.MustCompile(`^[0-9A-Z][0-9A-Z:-]{0,63}$`)

// Normalize removes leading and trailing spaces from all input and writes
// the LAN card in uppercase – "04a1b2" and "04A1B2" are the same card.
func (input *UserInput) Normalize() {
	input.Profile.Normalize()
	input.LANCardID = NormalizeLANCardID(input.LANCardID)
}

// NormalizeLANCardID writes a LAN card number as it is stored: without surrounding spaces and in
// uppercase. A scanned or typed number must go through it before it is compared with the column.
func NormalizeLANCardID(cardID string) string {
	return strings.ToUpper(strings.TrimSpace(cardID))
}

// checkLANCardID returns the error message of a normalized LAN card number; "" means valid, also for
// no card at all.
func checkLANCardID(cardID string) string {
	if cardID != "" && !lanCardIDPattern.MatchString(cardID) {
		return messages.Text("auth.lan_card_id_invalid")
	}
	return ""
}

// Validate checks the input and returns error messages per field; an empty
// password is only allowed if isPasswordRequired is false (editing).
func (input UserInput) Validate(isPasswordRequired bool) map[string]string {
	fieldErrors := input.Profile.Validate()
	if message := checkLANCardID(input.LANCardID); message != "" {
		fieldErrors["lan_card_id"] = message
	}
	if isPasswordRequired || input.Password != "" {
		if err := ValidatePassword(input.Password); err != nil {
			fieldErrors["password"] = err.Error()
		}
	}
	return fieldErrors
}

// RoleInput is the form data of a role.
type RoleInput struct {
	Name        string
	Description string
	Color       string
	IsDefault   bool
	IsTeam      bool
	Permissions []Permission
}

// DefaultRoleColor is the neutral color of new roles.
const DefaultRoleColor = "#8f96ad"

// colorPattern: role color in the format #rrggbb (as delivered by <input type="color">).
var colorPattern = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// Normalize cleans up the input and sets a neutral default color.
func (input *RoleInput) Normalize() {
	input.Name = strings.TrimSpace(input.Name)
	input.Description = strings.TrimSpace(input.Description)
	input.Color = strings.ToLower(strings.TrimSpace(input.Color))
	if input.Color == "" {
		input.Color = DefaultRoleColor
	}
}

// Validate checks name, description and color; it returns error messages per field.
func (input RoleInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch nameLength := utf8.RuneCountInString(input.Name); {
	case nameLength < 2:
		fieldErrors["name"] = messages.Text("auth.role_name_too_short")
	case nameLength > 40:
		fieldErrors["name"] = messages.Text("auth.role_name_too_long")
	case !textcheck.IsName(input.Name):
		fieldErrors["name"] = messages.Text("common.invalid_characters")
	}
	switch {
	case utf8.RuneCountInString(input.Description) > 200:
		fieldErrors["description"] = messages.Text("auth.role_description_too_long")
	case !textcheck.IsLine(input.Description):
		fieldErrors["description"] = messages.Text("common.invalid_characters")
	}
	if !colorPattern.MatchString(input.Color) {
		fieldErrors["color"] = messages.Text("auth.role_color_invalid")
	}
	return fieldErrors
}
