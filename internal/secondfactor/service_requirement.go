// Turning the requirement for an area on and off.

package secondfactor

import (
	"context"
	"net/http"
	"time"

	"respawn/internal/auth"
	"respawn/internal/detach"
	"respawn/internal/messages"
	"respawn/web"
)

// saveTimeout ends a save that hangs. It does not end with the request: if the browser is gone while PostgreSQL commits, the memory would keep the old
// switches, and an area would stay open that is closed according to the database.
const saveTimeout = 10 * time.Second

var (
	// errLockedDuringImpersonation: only the administrator in person decides who gets in.
	errLockedDuringImpersonation = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("second_factor.locked_during_impersonation")}
	// errReportDuringImpersonation: the numbers are closed then as well.
	errReportDuringImpersonation = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("second_factor.accounts_during_impersonation")}
	// errOwnFactorMissing: this session has no second factor.
	errOwnFactorMissing = &web.UserError{Status: http.StatusForbidden, Message: messages.Text("second_factor.own_factor_missing")}
	// errKeyMissing: without APP_SECRET_KEY nobody could set up a code.
	errKeyMissing = &web.UserError{Status: http.StatusUnprocessableEntity, Message: messages.Text("second_factor.key_missing")}
)

// requirementInput is the form with the two switches.
type requirementInput struct {
	IsRequiredForAdmin      bool
	IsRequiredForManagement bool
	LoadedVersion           time.Time // RequirementSettings.UpdatedAt of the loaded form
}

// canSave reports whether actor may turn the switches: in person and with a second factor proven for this session. Without one they would lock
// themselves out, and a stolen password would be enough to turn the protection off. That actor is an administrator checks the guard of the route.
func canSave(actor *auth.CurrentUser) bool {
	return !actor.IsImpersonating() && actor.HasSecondFactor()
}

// save writes the switches and applies them at once. Turning one off always works for whoever canSave, turning one on needs APP_SECRET_KEY. Errors:
// errLockedDuringImpersonation, errOwnFactorMissing, errKeyMissing, errRequirementChanged.
func (requirement *Requirement) save(ctx context.Context, actor *auth.CurrentUser, input requirementInput) error {
	// 1. Who
	if actor.IsImpersonating() {
		return errLockedDuringImpersonation
	}
	if !canSave(actor) {
		return errOwnFactorMissing
	}

	// 2. May it be turned on?
	requirement.updateMutex.Lock()
	defer requirement.updateMutex.Unlock()
	current := requirement.settings.Load()
	turnsOn := input.IsRequiredForAdmin && !current.IsRequiredForAdmin || input.IsRequiredForManagement && !current.IsRequiredForManagement
	if turnsOn && !requirement.codes.IsAvailable() {
		return errKeyMissing
	}

	// 3. Save and apply
	saveContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	saved, err := requirement.store.SaveRequirement(saveContext, input.IsRequiredForAdmin, input.IsRequiredForManagement, input.LoadedVersion)
	if err != nil {
		requirement.reload(ctx)
		return err
	}
	requirement.settings.Store(&saved)
	requirement.log.Info("second factor requirement saved", append(actor.LogAttributes(),
		"is_required_for_admin", saved.IsRequiredForAdmin, "is_required_for_management", saved.IsRequiredForManagement)...)
	requirement.warnWithoutKey(saved)
	return nil
}

// reload reads the switches back after a save that failed: the time limit may have passed in the middle of the commit, or somebody has changed them
// directly in the database, and then no form could ever be saved again. The caller holds updateMutex.
func (requirement *Requirement) reload(ctx context.Context) {
	loadContext, cancel := detach.FromRequest(ctx, saveTimeout)
	defer cancel()
	settings, err := requirement.store.LoadRequirement(loadContext)
	if err != nil {
		requirement.log.Warn("reading the requirement of the second factor back after a failed save failed as well", "error", err)
		return
	}
	requirement.settings.Store(&settings)
}
