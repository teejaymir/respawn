// Saving the block "Benachrichtigungen" on Mein Konto; its rules are in service_notifications.go.

package account

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// saveNotifications (POST /account/notifications, checkboxes is_enabled_<topic>_<channel>,
// logged in) stores the switches (Service.SaveNotifications); unknown fields are ignored. With HTMX: toast (the
// form stays as it is); without HTMX: flash and redirect to /account.
func (h *Handler) saveNotifications(w http.ResponseWriter, r *http.Request) {
	confirmation, err := h.service.SaveNotifications(r.Context(), auth.CurrentUserFrom(r.Context()), func(topic, channel string) bool {
		return r.PostFormValue(notificationFieldName(topic, channel)) != "" // an unchecked box is not sent = off
	})
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	kind, message := web.KindSuccess, messages.Text("account.notifications_saved")
	switch {
	case confirmation.SentTo != "":
		message = messages.TextWith("account.notifications_confirmation_sent", confirmation.SentTo)
	case confirmation.Failure != "":
		kind, message = web.KindError, messages.TextWith("account.notifications_confirmation_failed", confirmation.Failure)
	}
	if web.IsHTMX(r) {
		web.Toast(w, kind, message)
		w.WriteHeader(http.StatusOK)
		return
	}
	web.SetFlash(w, kind, message)
	http.Redirect(w, r, "/account", http.StatusSeeOther)
}
