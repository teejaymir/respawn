// Package mail sends e-mails over SMTP (optional). It holds the settings of the mail server
// (maintained under Admin → E-Mail, admin.go; the password is stored encrypted with
// internal/secrets, key APP_SECRET_KEY, and only lives in memory in plain text), the Service
// that keeps them cached for the rest of the app, the SMTP client (smtp.go, standard library
// only), the message builder (message.go: multipart/alternative with text and HTML, encoded
// headers, no header injection) and the mail templates (templates.go, texts in
// web/templates/mail/).
//
// Other packages build on it without being imported here: a mail that goes out at once
// (confirmation of addresses, password links, test mail of a circular) is sent with
// Service.SendTemplate, the queue of internal/notifications (channel "email") with
// Service.SendTemplateWithin and a longer limit. Switching the mail server on moves the baseline of the
// notification core through a listener hook (SetSwitchedOnListener) that internal/app wires, so
// the dependency points from the core to this package and never back.
//
// Tests never talk to a real mail server: internal/mail/mailtest is a fake SMTP server in
// the process.
package mail

import (
	"errors"
	"net"
	netmail "net/mail"
	"strconv"
	"strings"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/messages"
)

// PermManage allows setting up the mail server and sending test mails (Admin → E-Mail). No
// role gets it by migration – the mail server sends in the name of the whole site, so only
// administrators (who have every permission) do.
var PermManage = auth.Define("mail.manage", messages.Text("mail.permission_group"),
	messages.Text("mail.permission_manage_label"), messages.Text("mail.permission_manage_description"))

// ---------- Errors ----------

// Errors that the callers translate into messages for the user. Errors of the SMTP client
// wrap them (%w), so errors.Is works and the log still shows the cause.
var (
	// ErrNotConfigured: the mail server is switched off or lacks host or sender address.
	ErrNotConfigured = errors.New("mail: not configured")
	// ErrSecretUnreadable: the stored password cannot be decrypted (APP_SECRET_KEY changed).
	ErrSecretUnreadable = errors.New("mail: stored password cannot be decrypted")
	// ErrInvalidMessage: a header value contains a line break or an address is malformed –
	// the message is refused before any connection is made (no header injection).
	ErrInvalidMessage = errors.New("mail: invalid message")
	// ErrTemplate: the template of the mail cannot be filled in. A programming error that says nothing about the
	// mail server, and trying again does not help.
	ErrTemplate = errors.New("mail: template cannot be rendered")
	// ErrConnection: the server cannot be reached (DNS, refused, timeout while connecting).
	ErrConnection = errors.New("mail: cannot connect to the mail server")
	// ErrStartTLSUnsupported: STARTTLS was chosen but the server does not offer it. The client
	// never falls back to plain text.
	ErrStartTLSUnsupported = errors.New("mail: server does not offer STARTTLS")
	// ErrTLS: the TLS handshake failed (certificate not trusted, wrong host name …).
	ErrTLS = errors.New("mail: TLS handshake failed")
	// ErrAuthentication: the server rejected user name or password, or does not offer AUTH.
	ErrAuthentication = errors.New("mail: authentication failed")
	// ErrRecipientRejected: the server refused the sender or the recipient.
	ErrRecipientRejected = errors.New("mail: sender or recipient rejected")
	// ErrTimeout: the conversation with the server took longer than allowed.
	ErrTimeout = errors.New("mail: timeout")
	// ErrDelivery: any other failure while talking to the server (unexpected answer, closed
	// connection, refused message data).
	ErrDelivery = errors.New("mail: delivery failed")
)

// ---------- Settings ----------

// Encryption of the connection to the mail server (column mail_settings.encryption).
const (
	// EncryptionNone is plain SMTP. User name and password, if set, travel unencrypted –
	// the administrator chose that explicitly (see plainAuth in smtp.go).
	EncryptionNone = "none"
	// EncryptionStartTLS starts plain and upgrades with STARTTLS; without the upgrade nothing is sent.
	EncryptionStartTLS = "starttls"
	// EncryptionTLS is TLS from the first byte (implicit TLS, usually port 465).
	EncryptionTLS = "tls"
)

// Maximum lengths of the settings in characters (the database checks the same limits).
const (
	maxHostLength     = 253
	maxUsernameLength = 254
	// maxPasswordLength keeps the ciphertext (base64 of nonce + text + tag) below the 2000
	// characters of mail_settings.password_encrypted.
	maxPasswordLength = 500
	maxAddressLength  = 254
	maxFromNameLength = 100
)

// defaultPort is the submission port, the usual port for STARTTLS.
const defaultPort = 587

// Settings is the mail server as the app uses it. Password is the decrypted value and lives
// only in memory – never in templates, never in logs.
type Settings struct {
	IsEnabled      bool
	Host           string
	Port           int
	Encryption     string // EncryptionNone, EncryptionStartTLS or EncryptionTLS
	Username       string // empty = no authentication
	Password       string
	FromAddress    string
	FromName       string
	ReplyToAddress string // empty = no Reply-To header
	// RequiresRegistrationConfirmation: new self-registered accounts must confirm their address
	// before they can log in. Only effective while the mail server is enabled.
	RequiresRegistrationConfirmation bool
}

// HasPassword reports whether a password is stored.
func (settings Settings) HasPassword() bool {
	return settings.Password != ""
}

// IsComplete reports whether a mail can be sent with these settings (host and sender set),
// regardless of the switch – the test mail works before the server is switched on.
func (settings Settings) IsComplete() bool {
	return settings.Host != "" && settings.Port > 0 && settings.FromAddress != ""
}

// IsUsable reports whether the mail server is switched on and complete.
func (settings Settings) IsUsable() bool {
	return settings.IsEnabled && settings.IsComplete()
}

// SettingsInput is the form of the settings. An empty Password keeps the stored one unless
// ShouldRemovePassword is set. Port is the raw text of the form field.
type SettingsInput struct {
	IsEnabled                        bool
	Host                             string
	Port                             string
	Encryption                       string
	Username                         string
	Password                         string
	ShouldRemovePassword             bool
	FromAddress                      string
	FromName                         string
	ReplyToAddress                   string
	RequiresRegistrationConfirmation bool
}

// Normalize trims spaces. The password is not trimmed: spaces could belong to it.
func (input *SettingsInput) Normalize() {
	input.Host = strings.TrimSpace(input.Host)
	input.Port = strings.TrimSpace(input.Port)
	input.Encryption = strings.TrimSpace(input.Encryption)
	input.Username = strings.TrimSpace(input.Username)
	input.FromAddress = strings.TrimSpace(input.FromAddress)
	input.FromName = strings.TrimSpace(input.FromName)
	input.ReplyToAddress = strings.TrimSpace(input.ReplyToAddress)
}

// Validate checks the (normalized) input and returns messages per form field (host, port,
// encryption, username, password, from_address, from_name, reply_to_address); empty means
// valid. hasStoredPassword tells whether a password is already stored, so that keeping it
// with an empty field is fine.
func (input SettingsInput) Validate(hasStoredPassword bool) map[string]string {
	fieldErrors := map[string]string{}

	// Host: a host name or an IP address, nothing that could smuggle in more
	switch {
	case input.Host == "":
		if input.IsEnabled {
			fieldErrors["host"] = messages.Text("mail.host_required")
		}
	case utf8.RuneCountInString(input.Host) > maxHostLength:
		fieldErrors["host"] = messages.TextWith("mail.too_long", maxHostLength)
	case !isValidHost(input.Host):
		fieldErrors["host"] = messages.Text("mail.host_invalid")
	}

	if _, isValid := parsePort(input.Port); !isValid {
		fieldErrors["port"] = messages.Text("mail.port_invalid")
	}

	switch input.Encryption {
	case EncryptionNone, EncryptionStartTLS, EncryptionTLS:
	default:
		fieldErrors["encryption"] = messages.Text("mail.encryption_invalid")
	}

	switch {
	case utf8.RuneCountInString(input.Username) > maxUsernameLength:
		fieldErrors["username"] = messages.TextWith("mail.too_long", maxUsernameLength)
	case hasLineBreak(input.Username):
		fieldErrors["username"] = messages.Text("mail.line_break")
	}

	// A user name without any password cannot log in (AUTH PLAIN needs both)
	willHavePassword := input.Password != "" || (hasStoredPassword && !input.ShouldRemovePassword)
	switch {
	case utf8.RuneCountInString(input.Password) > maxPasswordLength:
		fieldErrors["password"] = messages.TextWith("mail.too_long", maxPasswordLength)
	case input.Username != "" && !willHavePassword:
		fieldErrors["password"] = messages.Text("mail.password_required")
	}

	switch {
	case input.FromAddress == "":
		if input.IsEnabled {
			fieldErrors["from_address"] = messages.Text("mail.from_address_required")
		}
	case utf8.RuneCountInString(input.FromAddress) > maxAddressLength:
		fieldErrors["from_address"] = messages.TextWith("mail.too_long", maxAddressLength)
	case !IsValidAddress(input.FromAddress):
		fieldErrors["from_address"] = messages.Text("mail.address_invalid")
	}

	switch {
	case utf8.RuneCountInString(input.FromName) > maxFromNameLength:
		fieldErrors["from_name"] = messages.TextWith("mail.too_long", maxFromNameLength)
	case hasLineBreak(input.FromName):
		fieldErrors["from_name"] = messages.Text("mail.line_break")
	}

	switch {
	case input.ReplyToAddress == "":
	case utf8.RuneCountInString(input.ReplyToAddress) > maxAddressLength:
		fieldErrors["reply_to_address"] = messages.TextWith("mail.too_long", maxAddressLength)
	case !IsValidAddress(input.ReplyToAddress):
		fieldErrors["reply_to_address"] = messages.Text("mail.address_invalid")
	}
	return fieldErrors
}

// parsePort reads the port field: a whole number from 1 to 65535. An empty field means the
// default port (587).
func parsePort(rawPort string) (int, bool) {
	if rawPort == "" {
		return defaultPort, true
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil || port < 1 || port > 65535 {
		return 0, false
	}
	return port, true
}

// isValidHost accepts an IP address or a host name of letters, digits, hyphens and dots
// (labels of at most 63 characters, no empty label). Everything else – spaces, line breaks,
// ports, slashes – is refused, so the host can never carry anything into the connection.
func isValidHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	for label := range strings.SplitSeq(strings.TrimSuffix(host, "."), ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, character := range label {
			isAllowed := character == '-' || (character >= 'a' && character <= 'z') ||
				(character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9')
			if !isAllowed {
				return false
			}
		}
	}
	return true
}

// IsValidAddress reports whether address is a plain e-mail address (local@domain) as
// net/mail understands it – without display name, angle brackets or line breaks, at most
// 254 characters. Message checks its addresses with it; internal/emailconfirm and
// internal/notifications check a recipient before sending or queueing a mail.
func IsValidAddress(address string) bool {
	if address == "" || len(address) > maxAddressLength || hasLineBreak(address) {
		return false
	}
	parsed, err := netmail.ParseAddress(address)
	if err != nil || parsed.Name != "" || parsed.Address != address {
		return false
	}
	_, domain, hasAt := strings.Cut(address, "@")
	return hasAt && domain != ""
}

// hasLineBreak reports whether text contains CR or LF – the characters that would end a
// header line and start a new one (header injection). NUL is refused for the same reason.
func hasLineBreak(text string) bool {
	return strings.ContainsAny(text, "\r\n\x00")
}
