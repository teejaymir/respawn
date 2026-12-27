// Package webpush sends push messages to the devices of members: the third channel of the
// notification core (internal/notifications), next to Discord and e-mail. A member allows
// Respawn to send messages in the browser or the installed app (Mein Konto → Benachrichtigungen);
// the browser then hands out a subscription – an address at the push service of its vendor
// (Google, Mozilla, Apple, Microsoft) plus two keys – and Respawn sends the messages there,
// encrypted so that only that browser can read them.
//
// The package holds
//   - the settings (Admin → Web-Push, admin.go: switch, contact, the VAPID key pair; the private
//     key is stored encrypted with internal/secrets, key APP_SECRET_KEY),
//   - the Service that keeps them in memory and does the work for the rest of the app (service.go),
//   - the devices of the members (store.go, table push_subscriptions), each bound to the login it was
//     made with, so it ends with the session,
//   - the sending: encryption after RFC 8291 (encrypt.go), the proof of identity to the push
//     service after RFC 8292 "VAPID" (vapid.go), the HTTP client (client.go), and the check that an
//     endpoint really is a push service (hosts.go) – the endpoint comes from the browser and is
//     therefore input.
//
// Everything is standard library; there is no push dependency. Like the mail server, the channel is
// wired without imports back: internal/notifications imports this package, and switching push on
// moves the baseline of the core through a listener hook (SetSwitchedOnListener) that
// internal/app connects.
//
// Push needs HTTPS in the browser (a service worker only runs on secure connections, except on
// localhost) and internet access on the server and the phone. Tests never talk to a push service:
// internal/webpush/webpushtest is a fake in the process that also decrypts and checks what arrives.
package webpush

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"respawn/internal/auth"
	"respawn/internal/database"
	"respawn/internal/mail"
	"respawn/internal/messages"
)

// PermManage allows setting up push messages (Admin → Web-Push): switch them on and off, set
// the contact, create new keys and send a test message. No role gets it by migration – push
// sends in the name of the whole site, so only administrators (who have every permission) do.
var PermManage = auth.Define("push.manage", messages.Text("push.permission_group"),
	messages.Text("push.permission_manage_label"), messages.Text("push.permission_manage_description"))

// ---------- Errors ----------

// Errors of the package; the callers translate them into messages for the user.
var (
	// ErrNotConfigured: push is switched off or has no contact or keys yet.
	ErrNotConfigured = errors.New("webpush: not configured")
	// ErrSecretUnreadable: the stored private key cannot be decrypted (APP_SECRET_KEY changed).
	ErrSecretUnreadable = errors.New("webpush: stored private key cannot be decrypted")
	// ErrInvalidSubscription: the endpoint or the keys of a new device are not valid.
	ErrInvalidSubscription = errors.New("webpush: invalid subscription")
	// ErrTooManyDevices: the account has reached the limit of devices.
	ErrTooManyDevices = errors.New("webpush: too many devices")
	// ErrNotFound: there is no such device (for this account), or the login it should belong to has ended.
	ErrNotFound = fmt.Errorf("webpush: device: %w", database.ErrNotFound)
	// ErrSubscriptionGone: the push service says the subscription no longer exists (404 or 410) –
	// the device was removed or the browser cancelled it. The row is deleted.
	ErrSubscriptionGone = errors.New("webpush: subscription is gone")
	// ErrTemporary: the push service asks to try again later (429, 5xx).
	ErrTemporary = errors.New("webpush: push service temporarily unavailable")
	// ErrConnection: the push service cannot be reached (no internet, DNS, timeout).
	ErrConnection = errors.New("webpush: cannot reach the push service")
	// ErrDeviceHostUnreachable: the host of a device cannot be reached, and only the device says that it is a push
	// service (see endpointPolicy.isKnownHost). It wraps ErrConnection, but it is a problem of this one device.
	ErrDeviceHostUnreachable = fmt.Errorf("webpush: host of the device: %w", ErrConnection)
	// ErrRejected: the push service refuses the message for good (other 4xx); trying again is useless.
	ErrRejected = errors.New("webpush: push service rejected the message")
)

// ---------- Limits ----------

// Limits of devices and settings.
const (
	// MaxDevicesPerAccount is how many devices one account may register: a phone, a laptop and a
	// tablet, with room to spare. The limit keeps one account from filling the table.
	MaxDevicesPerAccount = 10
	// maxContactLength is the length of push_settings.contact (the database checks the same).
	maxContactLength = 254
	// maxDeviceLabelLength is the length of push_subscriptions.device_label.
	maxDeviceLabelLength = 100
)

// ---------- Settings ----------

// Options replaces defaults of the package; the zero value is the production behaviour. Only
// the integration tests set it.
type Options struct {
	// AllowedHosts replaces DefaultAllowedHosts (the fake push service listens on 127.0.0.1).
	AllowedHosts []string
	// AreInsecureEndpointsAllowed also accepts http and any port – the fake push service has no TLS.
	AreInsecureEndpointsAllowed bool
}

// Settings is the configuration as the app uses it. PrivateKey is the decrypted value and lives
// only in memory – never in templates, never in logs.
type Settings struct {
	IsEnabled  bool
	Contact    string // the VAPID "sub": mailto: or https: address
	PublicKey  string // base64url, 65 bytes; handed to the browsers
	PrivateKey string // base64url, 32 bytes; "" = none or not readable
}

// HasKeys reports whether a usable key pair exists.
func (settings Settings) HasKeys() bool {
	return settings.PublicKey != "" && settings.PrivateKey != ""
}

// IsComplete reports whether a message can be signed and sent with these settings (contact and
// keys set), regardless of the switch – the test message works before push is switched on.
func (settings Settings) IsComplete() bool {
	return settings.Contact != "" && settings.HasKeys()
}

// IsUsable reports whether push is switched on and complete.
func (settings Settings) IsUsable() bool {
	return settings.IsEnabled && settings.IsComplete()
}

// SettingsInput is the form of the settings.
type SettingsInput struct {
	IsEnabled bool
	Contact   string
}

// Normalize trims spaces.
func (input *SettingsInput) Normalize() {
	input.Contact = strings.TrimSpace(input.Contact)
}

// Validate checks the (normalized) input and returns messages per form field (contact); empty
// means valid. The contact is required once push is switched on, and it must be an address
// the push services can use to reach the operator: mailto:<address> or an https:// address.
func (input SettingsInput) Validate() map[string]string {
	fieldErrors := map[string]string{}
	switch {
	case input.Contact == "":
		if input.IsEnabled {
			fieldErrors["contact"] = messages.Text("push.contact_required")
		}
	case utf8.RuneCountInString(input.Contact) > maxContactLength:
		fieldErrors["contact"] = messages.TextWith("push.too_long", maxContactLength)
	case !isValidContact(input.Contact):
		fieldErrors["contact"] = messages.Text("push.contact_invalid")
	}
	return fieldErrors
}

// isValidContact accepts "mailto:" with a plain e-mail address or an "https://" address with a
// host – the two forms RFC 8292 names for the "sub" claim.
func isValidContact(contact string) bool {
	if address, isMailto := strings.CutPrefix(contact, "mailto:"); isMailto {
		return mail.IsValidAddress(address)
	}
	contactURL, err := url.Parse(contact)
	return err == nil && contactURL.Scheme == "https" && contactURL.Host != "" && contactURL.User == nil &&
		!strings.ContainsAny(contact, " \r\n\x00")
}

// ---------- Devices ----------

// Subscription is one device of a member as the database holds it. The keys are sent with the
// message (never to a browser); the other fields feed the list on Mein Konto.
type Subscription struct {
	ID               int64
	UserID           int64
	SessionTokenHash string // the login the device was made with
	Endpoint         string
	PublicKey        string // p256dh, base64url
	AuthSecret       string // auth, base64url
	DeviceLabel      string
	CreatedAt        time.Time
	LastSuccessAt    *time.Time
}

// NewSubscription is what the browser reports when a member activates push on a device.
type NewSubscription struct {
	Endpoint    string
	PublicKey   string // p256dh
	AuthSecret  string // auth
	DeviceLabel string
}
