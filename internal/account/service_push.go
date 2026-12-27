// The devices of Web Push on Mein Konto: adding the browser the member is using and removing
// devices (internal/webpush). The block under the notification table lists the devices; the
// "Push" column of the table itself is part of service_notifications.go.
//
// A device belongs to the login it was added with (webpush ties it to the session), so a
// device list shows "dieses Gerät" for the one of the current session, and logging out removes
// the device. Adding is locked during an impersonation: the browser of the administrator would
// otherwise receive the messages of the impersonated account.

package account

import (
	"context"
	"errors"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/webpush"
	"respawn/web"
)

// pushDevice is one device in the list; nothing of the subscription itself (endpoint, keys)
// reaches the page.
type pushDevice struct {
	ID            int64
	Label         string
	CreatedAt     time.Time
	LastSuccessAt *time.Time
	// IsThisBrowser: the device was added with the login of this request.
	IsThisBrowser bool
}

// pushSection feeds the fragment account_push_devices (and the data attribute the script reads).
type pushSection struct {
	// PublicKey is the public VAPID key the browser subscribes with (public by design).
	PublicKey string
	Devices   []pushDevice
	// MaxDevices is the limit per account; IsLimitReached hides the add button.
	MaxDevices     int
	IsLimitReached bool
	// IsImpersonating: adding is locked, the page says so instead of showing the button.
	IsImpersonating bool
}

// loadPushSection builds the block of devices for the account of the request; nil while push
// is switched off (then the page has no block).
func (s *Service) loadPushSection(ctx context.Context, currentUser *auth.CurrentUser) (*pushSection, error) {
	if !s.push.IsEnabled() {
		return nil, nil
	}
	subscriptions, err := s.push.ListDevices(ctx, currentUser.ID)
	if err != nil {
		return nil, err
	}
	section := &pushSection{PublicKey: s.push.PublicKey(), MaxDevices: webpush.MaxDevicesPerAccount,
		IsLimitReached: len(subscriptions) >= webpush.MaxDevicesPerAccount, IsImpersonating: currentUser.IsImpersonating()}
	for _, subscription := range subscriptions {
		section.Devices = append(section.Devices, pushDevice{ID: subscription.ID, Label: subscription.DeviceLabel,
			CreatedAt: subscription.CreatedAt, LastSuccessAt: subscription.LastSuccessAt,
			IsThisBrowser: subscription.SessionTokenHash == currentUser.SessionTokenHash()})
	}
	return section, nil
}

// AddPushDevice registers the browser with the given subscription for currentUser and the login of the request.
// webpush checks the endpoint against the known push services and the keys. Errors (web.UserError): 404 while push
// is switched off or when the login ended meanwhile, 403 during an impersonation, 422 for an endpoint that is no
// push service, keys of the wrong form or too many devices.
func (s *Service) AddPushDevice(ctx context.Context, currentUser *auth.CurrentUser, subscription webpush.NewSubscription, userAgent string) error {
	// 1. Only while push is on, and never for a taken-over account
	if !s.push.IsEnabled() {
		return &web.UserError{Status: http.StatusNotFound, Message: messages.Text("push.unavailable")}
	}
	if currentUser.IsImpersonating() {
		return &web.UserError{Status: http.StatusForbidden, Message: messages.Text("push.locked_during_impersonation")}
	}

	// 2. Register
	_, err := s.push.AddDevice(ctx, currentUser.ID, currentUser.SessionTokenHash(), subscription, userAgent)
	switch {
	case errors.Is(err, webpush.ErrInvalidSubscription):
		return &web.UserError{Message: messages.Text("push.device_invalid")}
	case errors.Is(err, webpush.ErrTooManyDevices):
		return &web.UserError{Message: messages.TextWith("push.device_limit", webpush.MaxDevicesPerAccount)}
	case errors.Is(err, webpush.ErrNotConfigured), errors.Is(err, webpush.ErrNotFound):
		return &web.UserError{Status: http.StatusNotFound, Message: messages.Text("push.unavailable")}
	}
	return err
}

// errPushDeviceNotFound answers 404 for a device that does not exist or belongs to another account.
var errPushDeviceNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("push.device_not_found")}

// RemovePushDevice removes one device of currentUser; errPushDeviceNotFound for another account's device and
// unknown IDs. It works during an impersonation – removing only ever stops messages.
func (s *Service) RemovePushDevice(ctx context.Context, currentUser *auth.CurrentUser, deviceID int64) error {
	err := s.push.RemoveDevice(ctx, currentUser.ID, deviceID)
	if errors.Is(err, webpush.ErrNotFound) {
		return errPushDeviceNotFound
	}
	return err
}
