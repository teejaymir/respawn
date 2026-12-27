// Adding and removing the devices of Web Push on Mein Konto; the rules are in service_push.go.

package account

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/webpush"
	"respawn/web"
)

// addPushDevice (POST /account/push/subscriptions, fields endpoint, p256dh and auth, logged in)
// registers the browser that sent the request: the script on Mein Konto asks the browser for
// a subscription and posts it here (Service.AddPushDevice). Success: a flash message and 204 – the script reloads
// the page. The script sends the HX-Request header, so errors arrive as plain text for a toast (render.Fail).
func (h *Handler) addPushDevice(w http.ResponseWriter, r *http.Request) {
	err := h.service.AddPushDevice(r.Context(), auth.CurrentUserFrom(r.Context()), webpush.NewSubscription{
		Endpoint:   r.PostFormValue("endpoint"),
		PublicKey:  r.PostFormValue("p256dh"),
		AuthSecret: r.PostFormValue("auth"),
	}, r.UserAgent())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("push.device_added"))
	w.WriteHeader(http.StatusNoContent)
}

// removePushDevice (POST /account/push/subscriptions/{id}/delete, logged in) removes one device
// of the own account (Service.RemovePushDevice). With HTMX the answer is the refreshed list (fragment
// account_push_devices) and a toast; without HTMX a flash message and a redirect to Mein Konto.
func (h *Handler) removePushDevice(w http.ResponseWriter, r *http.Request) {
	currentUser := auth.CurrentUserFrom(r.Context())
	deviceID, isFound := web.PathID(r, "id")
	if !isFound {
		h.render.Fail(w, r, errPushDeviceNotFound)
		return
	}
	if err := h.service.RemovePushDevice(r.Context(), currentUser, deviceID); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	if !web.IsHTMX(r) {
		web.SetFlash(w, web.KindSuccess, messages.Text("push.device_removed"))
		http.Redirect(w, r, "/account", http.StatusSeeOther)
		return
	}
	section, err := h.service.loadPushSection(r.Context(), currentUser)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.Toast(w, web.KindSuccess, messages.Text("push.device_removed"))
	h.render.Partial(w, http.StatusOK, "account_push_devices", section)
}
