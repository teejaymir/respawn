package web

import "respawn/internal/auth"

// ---------- The logged-in user as templates see them ----------

// Viewer is the logged-in user as the templates see them (PageData.User): only what the
// page frame needs about the own account. Address, birth date, LAN card, session and
// Keycloak link stay out – templates get only what the viewer may see, and the full
// account (auth.CurrentUser) would hand all of it, during an impersonation even the
// record of the real user, to every template, including one from a theme.
//
// nil means nobody is logged in; Can and IsImpersonating are nil-safe, so templates
// can write {{if .User.Can "…"}} without {{with .User}}.
type Viewer struct {
	ID       int64
	Nickname string
	Email    string
	// ImpersonatorNickname is the nickname of the real user while they have taken over
	// this account (Admin → Nutzer → Übernehmen); empty otherwise.
	ImpersonatorNickname string
	// ColorMode is the account's colour mode (auth.ColorMode...); the layout writes it into the page
	// while the page supports both modes (internal/theme).
	ColorMode string

	// currentUser decides Can; unexported, so that templates cannot reach the full account.
	currentUser *auth.CurrentUser
}

// NewViewer builds the template view of the logged-in user; nil without login.
func NewViewer(currentUser *auth.CurrentUser) *Viewer {
	if currentUser == nil {
		return nil
	}
	viewer := &Viewer{
		ID:          currentUser.ID,
		Nickname:    currentUser.Nickname,
		Email:       currentUser.Email,
		ColorMode:   currentUser.ColorMode,
		currentUser: currentUser,
	}
	if currentUser.Impersonator != nil {
		viewer.ImpersonatorNickname = currentUser.Impersonator.Nickname
	}
	return viewer
}

// Can reports whether the viewer has the permission (nil-safe). Templates use it only to
// show or hide controls – the routes check the permission themselves, and data the viewer
// may not see never reaches the template in the first place.
func (viewer *Viewer) Can(permission auth.Permission) bool {
	return viewer != nil && viewer.currentUser.Can(permission)
}

// IsImpersonating reports whether the viewer's session has taken over this account (nil-safe).
func (viewer *Viewer) IsImpersonating() bool {
	return viewer != nil && viewer.currentUser.IsImpersonating()
}
