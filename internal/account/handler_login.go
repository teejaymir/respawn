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
	"respawn/internal/secondfactor"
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
	// AsksSharedCode shows the field for a one-time code of Keycloak, which answers a missing one like a wrong password. So it is there after every
	// refused login while Keycloak is on, whoever checks the password: it must not tell who needs a code. IsSharedCodeOpen: it is unfolded, because
	// the message asks for the next code.
	AsksSharedCode, IsSharedCodeOpen bool
	// IsPasswordResetAvailable shows the link "Passwort vergessen?": only with mail server and
	// public address, the same condition as internal/passwordreset (set by renderLogin).
	IsPasswordResetAvailable bool
}

// loginCodeData feeds the second step of the login, which asks for the one-time code of Respawn.
type loginCodeData struct {
	Email     string
	ReturnTo  string
	Error     string
	LoginStep string // address and password, encrypted (Service.SealLoginStep)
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

// login (POST /login) checks the credentials and starts a session (Service.LogIn). If only the one-time code of Respawn is missing or wrong, it
// answers with the second step, whose form comes back here: login_step then stands for address and password. Too many failed attempts: 429.
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	returnTo := safeReturnPath(r.PostFormValue("return_to"))
	submission := loginSubmission{Email: strings.TrimSpace(r.PostFormValue("email")), Password: r.PostFormValue("password"), Code: r.PostFormValue("code"),
		ClientIP: clientip.From(r), KnownDevices: readKnownDevicesCookie(r)}

	// 1. The second step: what was typed in the first one. Without a code there is nothing to check
	sealedStep, isSecondStep := r.PostFormValue("login_step"), r.PostForm.Has("login_step")
	if isSecondStep {
		var err error
		if submission, err = h.service.OpenLoginStep(sealedStep, submission); err != nil {
			h.renderLogin(w, r, http.StatusUnprocessableEntity, loginData{ReturnTo: returnTo, Error: messages.Text("account.login_step_expired")})
			return
		}
		if strings.TrimSpace(submission.Code) == "" {
			h.renderLoginCode(w, r, http.StatusUnprocessableEntity,
				loginCodeData{Email: submission.Email, ReturnTo: returnTo, Error: messages.Text("account.login_code_missing"), LoginStep: sealedStep})
			return
		}
	}

	// 2. Check the credentials and start the session
	login, err := h.service.LogIn(r.Context(), submission,
		func(login credentials.Login) error {
			return h.sessions.Login(w, r, login.User.ID, login.Proof, login.SecondFactor)
		})
	if err != nil {
		h.refuseLogin(w, r, err, submission, returnTo, sealedStep)
		return
	}

	// 3. The device is known from now on, and a recovery code is gone
	h.rememberDevice(w, r, submission.Email)
	if remaining, isKnown := h.service.CountRecoveryCodes(r.Context(), login); isKnown {
		web.SetFlash(w, web.KindInfo, messages.TextWith("account.recovery_code_used", remaining))
	}

	// 4. Redirect to the desired page – or to the profile completion if details are still missing (new Keycloak users)
	if !login.User.Profile.IsComplete() {
		http.Redirect(w, r, completeProfilePath, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, returnTo, http.StatusSeeOther)
}

// refuseLogin answers a login that has failed with err: with the second step if it is about the one-time code of Respawn, otherwise with the first
// one. sealedStep is the field of the second step the submission came from, "" = the first.
func (h *Handler) refuseLogin(w http.ResponseWriter, r *http.Request, err error, submission loginSubmission, returnTo, sealedStep string) {
	refusal := describeLoginError(err, h.service.IsKeycloakEnabled())
	if refusal.status == 0 {
		h.render.Fail(w, r, err)
		return
	}
	if !refusal.asksCode && (!refusal.keepsStep || sealedStep == "") {
		h.renderLogin(w, r, refusal.status, loginData{Email: submission.Email, ReturnTo: returnTo, Error: refusal.message,
			IsAwaitingConfirmation: refusal.isAwaitingConfirmation, IsSharedCodeOpen: refusal.status == http.StatusConflict})
		return
	}
	if sealedStep == "" { // an existing one stays: a wrong code must not extend its time
		if sealedStep, err = h.service.SealLoginStep(submission); err != nil {
			h.render.Fail(w, r, err)
			return
		}
	}
	h.renderLoginCode(w, r, refusal.status, loginCodeData{Email: submission.Email, ReturnTo: returnTo, Error: refusal.message, LoginStep: sealedStep})
}

// loginRefusal is how the login page answers a failed login.
type loginRefusal struct {
	status  int
	message string
	// asksCode: the password was right, so the second step is next.
	asksCode bool
	// keepsStep: nothing is wrong with the password as far as this login tells, so whoever is at the second step stays there.
	keepsStep              bool
	isAwaitingConfirmation bool
}

// describeLoginError returns the answer to a failed login; status 0 for an internal error. An unknown address, a wrong password and a wrong or
// missing one-time code of Keycloak deliberately give the same one, so that nobody can find out who is registered. The same goes for the time
// (loginGuard.waitForAnswerStep) and for an overload (credentials.Service.Authenticate). Everything that is only said after the right password
// comes after the one-time code of Respawn as well. isKeycloakEnabled is the same for every address, too.
func describeLoginError(err error, isKeycloakEnabled bool) loginRefusal {
	switch {
	case errors.Is(err, secondfactor.ErrCodeMissing):
		return loginRefusal{status: http.StatusOK, asksCode: true}
	case errors.Is(err, secondfactor.ErrWrongCode),
		errors.Is(err, auth.ErrSecondFactorChanged): // changed again at every check
		return loginRefusal{status: http.StatusUnauthorized, message: messages.Text("account.login_code_wrong"), asksCode: true}
	case errors.Is(err, ratelimit.ErrTooManyRunning): // before ErrTooManyAttempts, which it wraps
		return loginRefusal{status: http.StatusTooManyRequests, message: messages.Text("account.login_crowded"), keepsStep: true}
	case errors.Is(err, ratelimit.ErrTooManyBusy): // likewise
		return loginRefusal{status: http.StatusTooManyRequests, message: messages.Text("account.too_many_busy_attempts"), keepsStep: true}
	case errors.Is(err, ratelimit.ErrTooManyAttempts):
		return loginRefusal{status: http.StatusTooManyRequests, message: messages.Text("account.too_many_attempts"), keepsStep: true}
	case errors.Is(err, credentials.ErrChangedAfterCode): // before ErrInvalidCredentials, which it wraps; only after the right password
		return loginRefusal{status: http.StatusConflict, message: messages.Text("account.changed_after_code"), keepsStep: true}
	case errors.Is(err, credentials.ErrInvalidCredentials),
		errors.Is(err, auth.ErrNotFound): // deleted while logging in: unknown by now
		return loginRefusal{status: http.StatusUnauthorized, message: messages.TextWith("account.invalid_credentials", isKeycloakEnabled)}
	case errors.Is(err, credentials.ErrUserInactive):
		return loginRefusal{status: http.StatusUnauthorized, message: messages.Text("account.user_inactive")}
	case errors.Is(err, credentials.ErrEmailNotConfirmed):
		// Only reached with the right password, so it tells nothing to strangers
		return loginRefusal{status: http.StatusForbidden, message: messages.Text("account.email_not_confirmed"), isAwaitingConfirmation: true}
	case errors.Is(err, credentials.ErrAccountNotReady): // only after the right password as well
		return loginRefusal{status: http.StatusForbidden, message: messages.Text("account.not_ready")}
	case errors.Is(err, credentials.ErrUnavailable):
		return loginRefusal{status: http.StatusServiceUnavailable, message: messages.Text("account.login_unavailable"), keepsStep: true}
	case errors.Is(err, credentials.ErrBusy):
		return loginRefusal{status: credentials.ErrBusy.Status, message: credentials.ErrBusy.Message, keepsStep: true}
	}
	return loginRefusal{}
}

// renderLogin shows the login page with the given status (e.g. 401 for a wrong password).
func (h *Handler) renderLogin(w http.ResponseWriter, r *http.Request, status int, data loginData) {
	data.IsPasswordResetAvailable = h.service.IsPasswordResetAvailable()
	data.AsksSharedCode = data.Error != "" && h.service.IsKeycloakEnabled()
	h.render.Page(w, r, status, "login", web.PageData{Title: messages.Text("account.login_title"), MenuItem: "login", Data: data})
}

// renderLoginCode shows the second step of the login. No browser keeps the page: it is as good as the password until the step expires.
func (h *Handler) renderLoginCode(w http.ResponseWriter, r *http.Request, status int, data loginCodeData) {
	w.Header().Set("Cache-Control", "no-store")
	h.render.Page(w, r, status, "login_code", web.PageData{Title: messages.Text("account.login_code_title"), MenuItem: "login", Data: data})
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

// setupData feeds the page setup: the credential fields plus the code from the log.
type setupData struct {
	credentialsData
	SetupCode string // as typed
}

// showSetupForm (GET /setup) shows the form for the first administrator – only as long as there are no users.
func (h *Handler) showSetupForm(w http.ResponseWriter, r *http.Request) {
	if h.redirectIfSetupDone(w, r) {
		return
	}
	h.renderSetup(w, r, http.StatusOK, setupData{})
}

// setup (POST /setup) creates the first administrator and logs them in. It needs the setup code from the log of the app
// (Service.CreateFirstAdmin); a wrong one and every other field error show the form again (422).
func (h *Handler) setup(w http.ResponseWriter, r *http.Request) {
	if h.redirectIfSetupDone(w, r) {
		return
	}
	input, inputErrors := readCredentials(r)
	submission := firstAdminSubmission{Input: input, FieldErrors: inputErrors, SetupCode: r.PostFormValue("setup_code")}
	userID, err := h.service.CreateFirstAdmin(r.Context(), submission)
	var fieldErrors web.FieldErrors
	switch {
	case errors.As(err, &fieldErrors):
		// Never write the password back into the form
		input.Password = ""
		h.renderSetup(w, r, http.StatusUnprocessableEntity,
			setupData{credentialsData: credentialsData{Values: input, Errors: fieldErrors}, SetupCode: submission.SetupCode})
		return
	case errors.Is(err, auth.ErrSetupDone):
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	case err != nil:
		h.render.Fail(w, r, err)
		return
	}
	if err := h.sessions.Login(w, r, userID, auth.WaivedPasswordProof(), auth.SecondFactorProof{}); err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.rememberDevice(w, r, input.Email)
	web.SetFlash(w, web.KindSuccess, messages.Text("account.setup_done"))
	http.Redirect(w, r, "/admin", http.StatusSeeOther)
}

// renderSetup shows the page setup. No browser keeps it: after an error it carries the setup code and personal details.
func (h *Handler) renderSetup(w http.ResponseWriter, r *http.Request, status int, data setupData) {
	w.Header().Set("Cache-Control", "no-store")
	h.render.Page(w, r, status, "setup", web.PageData{Title: messages.Text("account.setup_title"), Data: data})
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
