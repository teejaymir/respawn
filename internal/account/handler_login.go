// Login, logout and the initial setup.

package account

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"respawn/internal/auth"
	"respawn/internal/clientip"
	"respawn/internal/credentials"
	"respawn/internal/messages"
	"respawn/internal/ratelimit"
	"respawn/web"
)

// ---------- Login ----------

// loginData feeds the login page; ReturnTo is the page the user is redirected to after the
// login (form field "return_to").
type loginData struct {
	Email    string
	ReturnTo string
	Error    string
	// IsAwaitingConfirmation: the password was right, but the account has not confirmed its
	// address yet – the page offers to send the confirmation mail again.
	IsAwaitingConfirmation bool
	// IsPasswordResetAvailable shows the link "Passwort vergessen?": only with mail server and
	// public address, the same condition as internal/passwordreset (set by renderLogin).
	IsPasswordResetAvailable bool
}

// showLoginForm (GET /login) shows the login form. Users who are already logged in land on
// the home page; as long as there are no users, it goes straight to the initial setup.
func (h *Handler) showLoginForm(w http.ResponseWriter, r *http.Request) {
	if auth.CurrentUserFrom(r.Context()) != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if hasAccounts, err := h.service.HasAccounts(r.Context()); err == nil && !hasAccounts {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	h.renderLogin(w, r, http.StatusOK, loginData{ReturnTo: safeReturnPath(r.URL.Query().Get("return_to"))})
}

// login (POST /login) checks the credentials and starts a session (Service.LogIn). Too many failed attempts: 429.
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	data := loginData{
		Email:    strings.TrimSpace(r.PostFormValue("email")),
		ReturnTo: safeReturnPath(r.PostFormValue("return_to")),
	}

	// 1. Check the credentials and start the session
	user, err := h.service.LogIn(r.Context(), data.Email, r.PostFormValue("password"), clientip.From(r),
		func(userID int64, proof auth.PasswordProof) error { return h.sessions.Login(w, r, userID, proof) })

	// 2. Not logged in: say why
	if err != nil {
		status := describeLoginError(err, &data)
		if status == 0 {
			h.render.Fail(w, r, err)
			return
		}
		h.renderLogin(w, r, status, data)
		return
	}

	// 3. Redirect to the desired page – or to the profile completion if details are still missing (new
	//    Keycloak users)
	if !user.Profile.IsComplete() {
		http.Redirect(w, r, completeProfilePath, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, data.ReturnTo, http.StatusSeeOther)
}

// describeLoginError puts the message for a failed login into data and returns the status of the page; 0 for an
// internal error. An unknown address and a wrong password deliberately give the same message, so that one
// cannot find out who is registered.
func describeLoginError(err error, data *loginData) (status int) {
	switch {
	case errors.Is(err, ratelimit.ErrTooManyRunning): // before ErrTooManyAttempts, which it wraps
		data.Error = messages.Text("account.login_crowded")
		return http.StatusTooManyRequests
	case errors.Is(err, ratelimit.ErrTooManyAttempts):
		data.Error = messages.Text("account.too_many_attempts")
		return http.StatusTooManyRequests
	case errors.Is(err, credentials.ErrInvalidCredentials), errors.Is(err, credentials.ErrIncompleteIdentity),
		errors.Is(err, auth.ErrNotFound): // deleted while logging in: unknown by now
		data.Error = messages.Text("account.invalid_credentials")
		return http.StatusUnauthorized
	case errors.Is(err, credentials.ErrUserInactive):
		data.Error = messages.Text("account.user_inactive")
		return http.StatusUnauthorized
	case errors.Is(err, credentials.ErrEmailNotConfirmed):
		// Only reached with the right password, so it tells nothing to strangers
		data.Error = messages.Text("account.email_not_confirmed")
		data.IsAwaitingConfirmation = true
		return http.StatusForbidden
	case errors.Is(err, credentials.ErrUnavailable):
		data.Error = messages.Text("account.login_unavailable")
		return http.StatusServiceUnavailable
	case errors.Is(err, credentials.ErrBusy):
		data.Error = credentials.ErrBusy.Message
		return credentials.ErrBusy.Status
	}
	return 0
}

// renderLogin shows the login page with the given status (e.g. 401 for a wrong password).
func (h *Handler) renderLogin(w http.ResponseWriter, r *http.Request, status int, data loginData) {
	data.IsPasswordResetAvailable = h.service.IsPasswordResetAvailable()
	h.render.Page(w, r, status, "login", web.PageData{Title: messages.Text("account.login_title"), MenuItem: "login", Data: data})
}

// logout (POST /logout) ends the session. Only via POST, so that foreign pages cannot log anyone out by link.
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	h.sessions.Logout(w, r)
	web.SetFlash(w, web.KindInfo, messages.Text("account.logged_out"))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// safeReturnPath allows only paths of this site after the login – no redirect to foreign pages. The start of
// the address alone does not tell: browsers drop tabs and line breaks and read a backslash as a slash, so
// "/<tab>/evil.example" and "/\evil.example" are "//evil.example" to them, an address on another host.
func safeReturnPath(returnTo string) string {
	if !strings.HasPrefix(returnTo, "/") || strings.HasPrefix(returnTo, "//") ||
		strings.ContainsRune(returnTo, '\\') || strings.ContainsFunc(returnTo, unicode.IsControl) {
		return "/"
	}
	target, err := url.Parse(returnTo)
	if err != nil || target.Scheme != "" || target.Host != "" {
		return "/"
	}
	return returnTo
}

// ---------- Initial setup & registration ----------

// credentialsData feeds the forms for initial setup and registration.
type credentialsData struct {
	Values auth.UserInput
	Errors map[string]string
}

// readCredentials reads and checks the fields of setup/registration incl.
// repetition of email and password – a typo in the email address
// would otherwise mean that one cannot log in.
func readCredentials(r *http.Request) (auth.UserInput, map[string]string) {
	input := auth.UserInput{
		Profile:  auth.ReadProfileForm(r),
		Password: r.PostFormValue("password"),
		IsActive: true,
	}
	input.Normalize()
	fieldErrors := input.Validate(true)
	if _, hasEmailError := fieldErrors["email"]; !hasEmailError && !auth.IsSameEmail(input.Email, strings.TrimSpace(r.PostFormValue("email_confirm"))) {
		fieldErrors["email_confirm"] = emailsDifferMessage
	}
	if _, hasPasswordError := fieldErrors["password"]; !hasPasswordError && input.Password != r.PostFormValue("password_confirm") {
		fieldErrors["password_confirm"] = messages.Text("account.passwords_differ")
	}
	return input, fieldErrors
}

// showSetupForm (GET /setup) shows the form for the first administrator – only as long as there are no users.
func (h *Handler) showSetupForm(w http.ResponseWriter, r *http.Request) {
	if h.redirectIfSetupDone(w, r) {
		return
	}
	h.render.Page(w, r, http.StatusOK, "setup", web.PageData{Title: messages.Text("account.setup_title"), Data: credentialsData{}})
}

// setup (POST /setup) creates the first administrator and logs them in.
func (h *Handler) setup(w http.ResponseWriter, r *http.Request) {
	if h.redirectIfSetupDone(w, r) {
		return
	}
	input, fieldErrors := readCredentials(r)
	if len(fieldErrors) == 0 {
		userID, err := h.service.CreateFirstAdmin(r.Context(), input)
		switch {
		case errors.Is(err, auth.ErrSetupDone):
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		case err != nil:
			h.render.Fail(w, r, err)
			return
		}
		if err := h.sessions.Login(w, r, userID, auth.WaivedPasswordProof()); err != nil {
			h.render.Fail(w, r, err)
			return
		}
		web.SetFlash(w, web.KindSuccess, messages.Text("account.setup_done"))
		http.Redirect(w, r, "/admin", http.StatusSeeOther)
		return
	}
	// Never write the password back into the form
	input.Password = ""
	h.render.Page(w, r, http.StatusUnprocessableEntity, "setup", web.PageData{
		Title: messages.Text("account.setup_title"),
		Data:  credentialsData{Values: input, Errors: fieldErrors},
	})
}

// redirectIfSetupDone redirects to the login as soon as users already exist,
// and reports whether the response is thereby already written.
func (h *Handler) redirectIfSetupDone(w http.ResponseWriter, r *http.Request) bool {
	hasAccounts, err := h.service.HasAccounts(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return true
	}
	if hasAccounts {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return true
	}
	return false
}
