// The way to set up a code for whoever may enter an area that asks for a second factor, but has proven none.

package account

import (
	"net/http"
	"net/url"

	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/web"
)

// requiredAreaParameter names the area somebody comes from, in the address of the page of the own code and in the form there. Only the values of auth.Area
// count (secondFactorNotice), nothing of it is shown or used as an address.
const requiredAreaParameter = "required"

// AskForSecondFactor answers whoever may enter area, but has proven no second factor in this session (auth.Guard.SecondFactorMissing): it leads
// to the page that sets up a code. During an impersonation nobody sets one up, and the code of the other account would not help, so that leads to the home page.
func AskForSecondFactor(w http.ResponseWriter, r *http.Request, area auth.Area) {
	if auth.CurrentUserFrom(r.Context()).IsImpersonating() {
		web.SetFlash(w, web.KindError, messages.Text("account.second_factor_required_impersonation"))
		sendAway(w, r, "/")
		return
	}
	sendAway(w, r, secondFactorPath+"?"+url.Values{requiredAreaParameter: {string(area)}}.Encode())
}

// sendAway leads somebody who may not see the requested page yet to another one. HTMX requests get HX-Redirect and 401 (like redirectToLogin in
// internal/auth), so the whole page changes.
func sendAway(w http.ResponseWriter, r *http.Request, target string) {
	if web.IsHTMX(r) {
		w.Header().Set("HX-Redirect", target)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// secondFactorNotice tells why somebody was led to the page of the own code (fragment second_factor_notice), and the way back.
type secondFactorNotice struct {
	Area auth.Area
	// CanNeedCode: the account may have a code in Keycloak that does not count here yet.
	CanNeedCode bool
	// HasOwnCode: the code is set up, but this session began without it.
	HasOwnCode bool
}

// newSecondFactorNotice returns the notice for requiredArea, the value of requiredAreaParameter. Nil unless the area really keeps currentUser out: whoever
// changes the address must not read a reason that is not true. Nothing else than an area is ever required (secondfactor.Service.IsRequired).
func (s *Service) newSecondFactorNotice(currentUser *auth.CurrentUser, requiredArea string) *secondFactorNotice {
	area, permission := auth.Area(requiredArea), auth.PermAdminAccess
	if area == auth.AreaManagement {
		permission = auth.PermManagementAccess
	}
	if !currentUser.Can(permission) || currentUser.HasSecondFactor() || !s.secondFactor.IsRequired(area) {
		return nil
	}
	return &secondFactorNotice{Area: area, CanNeedCode: s.CanNeedCode(currentUser.User)}
}
