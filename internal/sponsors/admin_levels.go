// HTTP: management of the sponsorship levels (Verwaltung → Sponsoren → Stufen
// verwalten). The whole management is one fragment (admin_sponsor_levels_section):
// after every change HTMX replaces it completely, so that order and numbers
// match; field errors appear in the form they come from.

package sponsors

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"respawn/internal/messages"
	"respawn/web"
)

// levelListURL is the page of the level management.
const levelListURL = "/management/sponsor-levels"

// errLevelNotFound is the answer to an unknown or deleted level.
var errLevelNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("sponsors.level_not_found")}

// levelFormState holds inputs and errors of a level form that is shown again
// with errors.
type levelFormState struct {
	Name     string
	Position string
	Errors   map[string]string
}

// levelPageData feeds the page management_sponsor_levels and the fragment admin_sponsor_levels_section.
type levelPageData struct {
	Levels        []LevelSummary
	NewLevel      levelFormState // form "Stufe anlegen"
	EditedLevelID int64          // row with errors (0 = none)
	EditedLevel   levelFormState
}

// ValuesFor returns the inputs for the row of a level: after an error
// what was entered, otherwise the saved values.
func (data levelPageData) ValuesFor(level LevelSummary) levelFormState {
	if level.ID == data.EditedLevelID {
		return data.EditedLevel
	}
	return levelFormState{Name: level.Name, Position: strconv.Itoa(level.Position)}
}

// readLevelForm reads name and order (without spaces at the edges); an
// unreadable order stays nil and is reported by Validate.
func readLevelForm(r *http.Request) (LevelInput, levelFormState) {
	state := levelFormState{
		Name:     strings.TrimSpace(r.PostFormValue("name")),
		Position: strings.TrimSpace(r.PostFormValue("position")),
	}
	input := LevelInput{Name: state.Name}
	if position, err := strconv.Atoi(state.Position); err == nil {
		input.Position = &position
	}
	return input, state
}

// renderLevels shows the level management: with HTMX only the fragment
// (always 200 – also on errors, since HTMX does not swap 4xx), otherwise the whole
// page with status.
func (h *Handler) renderLevels(w http.ResponseWriter, r *http.Request, status int, data levelPageData) {
	levels, err := h.service.ListLevelsWithSponsorCounts(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	data.Levels = levels
	if web.IsHTMX(r) {
		h.render.Partial(w, http.StatusOK, "admin_sponsor_levels_section", data)
		return
	}
	h.render.ManagementPage(w, r, status, "management_sponsor_levels", messages.Text("sponsors.levels_title"), "sponsors", data)
}

// listLevels (GET /management/sponsor-levels) shows all levels with the number of
// sponsors, edit per row and "Stufe anlegen".
func (h *Handler) listLevels(w http.ResponseWriter, r *http.Request) {
	h.renderLevels(w, r, http.StatusOK, levelPageData{})
}

// createLevel (POST /management/sponsor-levels) creates a level. Success: with
// HTMX new fragment + toast, otherwise flash and back to the page. Field errors
// in the form "Stufe anlegen" (HTMX 200, otherwise 422).
func (h *Handler) createLevel(w http.ResponseWriter, r *http.Request) {
	input, state := readLevelForm(r)
	err := h.service.CreateLevel(r.Context(), input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		state.Errors = fieldErrors
		h.renderLevels(w, r, http.StatusUnprocessableEntity, levelPageData{NewLevel: state})
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.confirmLevelChange(w, r, messages.TextWith("sponsors.level_created", input.Name))
}

// updateLevel (POST /management/sponsor-levels/{id}) saves the name and
// order of a level. Success and errors as with createLevel, field errors
// in the row of the level; unknown level → 404.
func (h *Handler) updateLevel(w http.ResponseWriter, r *http.Request) {
	levelID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, errLevelNotFound)
		return
	}
	input, state := readLevelForm(r)
	err := h.service.UpdateLevel(r.Context(), levelID, input)
	var fieldErrors web.FieldErrors
	if errors.As(err, &fieldErrors) {
		state.Errors = fieldErrors
		h.renderLevels(w, r, http.StatusUnprocessableEntity, levelPageData{EditedLevelID: levelID, EditedLevel: state})
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errLevelNotFound))
		return
	}
	h.confirmLevelChange(w, r, messages.TextWith("sponsors.level_saved", input.Name))
}

// deleteLevel (DELETE /management/sponsor-levels/{id}) deletes a level; its
// sponsors remain without a level. Empty response with toast – HTMX removes the row.
func (h *Handler) deleteLevel(w http.ResponseWriter, r *http.Request) {
	levelID, found := web.PathID(r, "id")
	if !found {
		h.render.Fail(w, r, errLevelNotFound)
		return
	}
	level, err := h.service.DeleteLevel(r.Context(), levelID)
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errLevelNotFound))
		return
	}
	web.Toast(w, web.KindSuccess, messages.TextWith("sponsors.level_deleted", level.Name))
	w.WriteHeader(http.StatusOK)
}

// confirmLevelChange reports a saved change: with HTMX toast and the
// freshly loaded fragment, otherwise flash and redirect to the page.
func (h *Handler) confirmLevelChange(w http.ResponseWriter, r *http.Request, message string) {
	if web.IsHTMX(r) {
		web.Toast(w, web.KindSuccess, message)
		h.renderLevels(w, r, http.StatusOK, levelPageData{})
		return
	}
	web.SetFlash(w, web.KindSuccess, message)
	web.Redirect(w, r, levelListURL)
}
