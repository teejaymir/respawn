package account

import (
	"net/http"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// ---------- Colour mode (card "Farbschema") ----------
//
// The card is shown only while the page has a light and a dark mode (web.PageTheme.HasColorModes,
// internal/theme): the built-in look, or a theme folder's theme.css with rules for both. The choice
// itself is stored for the account and stays when the theme changes; without support it simply has
// no effect.

// saveColorMode (POST /account/color-mode, field color_mode, logged in) stores the colour mode of
// the own account – there is no field for another one. It changes no credentials, so like the other
// personal settings it also works while impersonating and then applies to the impersonated account.
// An unknown value: 422, nothing stored. Success: flash message and redirect to /account (HTMX:
// HX-Redirect), a full page load because the mode changes the whole page.
func (h *Handler) saveColorMode(w http.ResponseWriter, r *http.Request) {
	if err := h.service.SetColorMode(r.Context(), auth.CurrentUserFrom(r.Context()), r.PostFormValue("color_mode")); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	web.SetFlash(w, web.KindSuccess, messages.Text("account.color_mode_saved"))
	web.Redirect(w, r, "/account")
}
