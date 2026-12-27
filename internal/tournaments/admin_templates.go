// HTTP: management of tournament templates in the management area (list, page,
// form with Markdown editor, versions, deletion). Every change creates a
// new, immutable version; tournaments refer to a version.

package tournaments

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"respawn/internal/auth"
	"respawn/internal/markdown"
	"respawn/internal/media"
	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// Messages of the template management.
var (
	errTemplateNotFound = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("tournaments.template_not_found")}
	errVersionNotFound  = &web.UserError{Status: http.StatusNotFound, Message: messages.Text("tournaments.template_version_not_found")}
	errTemplateInUse    = &web.UserError{Status: http.StatusConflict,
		Message: messages.Text("tournaments.template_in_use")}
)

// templateNameTakenMessage is the field error for an already taken name.
var templateNameTakenMessage = messages.Text("tournaments.template_name_taken")

// ---------- Display helpers ----------

// TeamSizeLabel describes the team size: "1 Spieler" or "5er-Teams".
func (version TemplateVersion) TeamSizeLabel() string { return teamSizeLabel(version.TeamSize) }

// TeamSizeLabel describes the team size like that of a TemplateVersion.
func (version NewerVersion) TeamSizeLabel() string { return teamSizeLabel(version.TeamSize) }

// teamSizeLabel puts a team size into words.
func teamSizeLabel(teamSize int) string {
	return messages.TextWith("tournaments.team_size_label", teamSize)
}

// formatOptions returns the modes with their names, in the order of the form.
func formatOptions() []struct{ Format, Label string } {
	var options []struct{ Format, Label string }
	for _, format := range []string{competition.FormatSingleElimination, competition.FormatDoubleElimination,
		competition.FormatSwiss, competition.FormatGroups, competition.FormatHighscore} {
		options = append(options, struct{ Format, Label string }{format, formatName(format)})
	}
	return options
}

// formatName is the name of a mode as text, e.g. "Schweizer System"; an unknown
// mode is returned unchanged.
func formatName(format string) string {
	switch format {
	case competition.FormatSingleElimination:
		return messages.Text("tournaments.format_single_elimination")
	case competition.FormatDoubleElimination:
		return messages.Text("tournaments.format_double_elimination")
	case competition.FormatSwiss:
		return messages.Text("tournaments.format_swiss")
	case competition.FormatGroups:
		return messages.Text("tournaments.format_groups")
	case competition.FormatHighscore:
		return messages.Text("tournaments.format_highscore")
	}
	return format
}

// FormatLabel is the mode as text, e.g. "Schweizer System".
func (settings FormatSettings) FormatLabel() string {
	return formatName(settings.Format)
}

// FormatDetailsLabel describes the parameters of the mode in one sentence, e.g.
// "Gruppen à 4, die besten 2 kommen weiter, danach K.-o. Unentschieden erlaubt."
// Go decides which parts apply (third-place match, draws); the message only
// puts them into words.
func (settings FormatSettings) FormatDetailsLabel() string {
	// Third-place match exists in single elimination, groups and Swiss system with a knockout stage
	hasThirdPlaceMatch := settings.Format == competition.FormatSingleElimination || settings.Format == competition.FormatGroups ||
		(settings.Format == competition.FormatSwiss && settings.PlayoffTeamCount > 0)
	// Draws exist only in group and Swiss matches (competition.CanEndInDraw)
	areDrawsShown := settings.AllowsDraws && (settings.Format == competition.FormatGroups || settings.Format == competition.FormatSwiss)
	return messages.TextWith("tournaments.format_details", map[string]any{
		"Format":                  settings.Format,
		"GroupSize":               settings.GroupSize,
		"AdvancingPerGroup":       settings.AdvancingPerGroup,
		"SwissRoundCount":         settings.SwissRoundCount,
		"PlayoffTeamCount":        settings.PlayoffTeamCount,
		"IsTimeScore":             settings.ScoreKind == competition.ScoreKindTime,
		"SubmissionMinutes":       settings.SubmissionMinutes,
		"HasThirdPlaceMatch":      hasThirdPlaceMatch,
		"IsThirdPlaceBeforeFinal": settings.IsThirdPlaceBeforeFinal,
		"AreDrawsShown":           areDrawsShown,
	})
}

// RulesHTML renders the rules (Markdown without raw HTML).
func (version VersionWithRules) RulesHTML() template.HTML { return markdown.Render(version.Rules) }

// ---------- List ----------

// templateListData feeds the list of all templates (management_tournament_templates).
type templateListData struct {
	Templates []Template
}

// listTemplates (GET /management/tournament-templates) shows all templates with
// key facts of the newest version and the number of their tournaments.
func (h *Handler) listTemplates(w http.ResponseWriter, r *http.Request) {
	allTemplates, err := h.service.ListTemplates(r.Context())
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_tournament_templates", messages.Text("tournaments.templates_title"), "tournaments", templateListData{Templates: allTemplates})
}

// ---------- Page of a template ----------

// templatePageData feeds the page of a template (management_tournament_template).
type templatePageData struct {
	Template    TemplateDetails
	Tournaments []TemplateTournament // tournaments with a version of this template
}

// loadTemplate loads the template from the path; on errors the response is already written.
func (h *Handler) loadTemplate(w http.ResponseWriter, r *http.Request) (TemplateDetails, bool) {
	return web.LoadByPathID(h.render, w, r, "id", errTemplateNotFound, h.service.GetTemplate)
}

// showTemplate (GET /management/tournament-templates/{id}) shows the newest version
// (key facts, rules), all versions, the tournaments with this template and deletion.
func (h *Handler) showTemplate(w http.ResponseWriter, r *http.Request) {
	tournamentTemplate, found := h.loadTemplate(w, r)
	if !found {
		return
	}
	templateTournaments, err := h.service.ListTournamentsOfTemplate(r.Context(), tournamentTemplate.ID)
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_tournament_template", tournamentTemplate.Latest.Name, "tournaments", templatePageData{
		Template: tournamentTemplate, Tournaments: templateTournaments,
	})
}

// templateVersionPageData feeds the view of a version (management_tournament_template_version).
type templateVersionPageData struct {
	Template Template
	Version  VersionWithRules
}

// showTemplateVersion (GET /management/tournament-templates/{id}/versions/{version})
// shows a single version (immutable); 404 if there is no such number.
func (h *Handler) showTemplateVersion(w http.ResponseWriter, r *http.Request) {
	tournamentTemplate, found := h.loadTemplate(w, r)
	if !found {
		return
	}
	versionNumber, err := strconv.ParseInt(r.PathValue("version"), 10, 32)
	if err != nil {
		h.render.Fail(w, r, errVersionNotFound)
		return
	}
	version, err := h.service.GetVersionOfTemplate(r.Context(), tournamentTemplate.ID, int32(versionNumber))
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	h.render.ManagementPage(w, r, http.StatusOK, "management_tournament_template_version",
		messages.TextWith("tournaments.template_version_page_title", map[string]any{"Name": version.Name, "Version": version.Version}),
		"tournaments", templateVersionPageData{Template: tournamentTemplate.Template, Version: version})
}

// ---------- Form ----------

// templateFormData feeds the form (fragment admin_tournament_template_form).
type templateFormData struct {
	IsNew         bool
	Template      Template                         // saved template (empty when IsNew)
	FormatOptions []struct{ Format, Label string } // modes for the radio group
	Values        templateFormValues
	Errors        map[string]string
	Editor        web.MarkdownEditor // rules with toolbar and preview
	// FormVersion is the state of the template the form was loaded with, created_at of its latest version
	// (web.FormatFormVersion); "" when IsNew
	FormVersion string
}

// templateFormValues are the fields as entered (numbers as text, so that
// invalid input reappears unchanged on errors).
type templateFormValues struct {
	Name, Rules, TeamSize, RoundMinutes string
	Format                              string
	AllowsDraws                         bool
	IsThirdPlaceBeforeFinal             bool
	GroupSize, AdvancingPerGroup        string
	SwissRoundCount, PlayoffTeamCount   string
	ScoreKind, SubmissionMinutes        string
}

// setFormatSettings fills the mode fields of the form from settings.
func (values *templateFormValues) setFormatSettings(settings FormatSettings) {
	values.Format, values.AllowsDraws = settings.Format, settings.AllowsDraws
	values.IsThirdPlaceBeforeFinal = settings.IsThirdPlaceBeforeFinal
	values.GroupSize, values.AdvancingPerGroup = strconv.Itoa(settings.GroupSize), strconv.Itoa(settings.AdvancingPerGroup)
	values.SwissRoundCount, values.PlayoffTeamCount = strconv.Itoa(settings.SwissRoundCount), strconv.Itoa(settings.PlayoffTeamCount)
	values.ScoreKind, values.SubmissionMinutes = settings.ScoreKind, strconv.Itoa(settings.SubmissionMinutes)
}

// templateEditPageData feeds the page management_tournament_template_edit.
type templateEditPageData struct {
	Form templateFormData
}

// Routes of the rules editor: live preview and image upload.
const (
	rulesPreviewURL = "/management/tournament-templates/preview"
	rulesUploadURL  = "/management/tournament-templates/upload"
)

// newTemplateFormData builds the form data including the Markdown editor for the rules.
func newTemplateFormData(r *http.Request, tournamentTemplate *Template, values templateFormValues, fieldErrors map[string]string) templateFormData {
	currentUser := auth.CurrentUserFrom(r.Context())
	form := templateFormData{IsNew: tournamentTemplate == nil, FormatOptions: formatOptions(), Values: values, Errors: fieldErrors}
	if tournamentTemplate != nil {
		form.Template = *tournamentTemplate
		form.FormVersion = web.FormatFormVersion(tournamentTemplate.Latest.CreatedAt)
	}
	form.Editor = web.NewMarkdownEditor("tournament-template-rules", "rules", values.Rules, rulesPreviewURL, rulesUploadURL,
		currentUser.Can(media.PermUpload))
	form.Editor.IsRequired = true
	return form
}

// readTemplateForm reads name, rules, team_size, round_minutes, format,
// allows_draws and the mode parameters (all of them, also the hidden ones of the mode not
// chosen); returns the raw values for the form and the input (number nil = invalid).
func readTemplateForm(r *http.Request) (templateFormValues, TemplateInput) {
	field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	values := templateFormValues{
		Name: field("name"), Rules: field("rules"), TeamSize: field("team_size"), RoundMinutes: field("round_minutes"),
		Format: field("format"), AllowsDraws: r.PostFormValue("allows_draws") != "",
		IsThirdPlaceBeforeFinal: r.PostFormValue("is_third_place_before_final") == "1",
		GroupSize:               field("group_size"), AdvancingPerGroup: field("advancing_per_group"),
		SwissRoundCount: field("swiss_round_count"), PlayoffTeamCount: field("playoff_team_count"),
		ScoreKind: field("score_kind"), SubmissionMinutes: field("submission_minutes"),
	}
	return values, TemplateInput{
		Name: values.Name, Rules: values.Rules,
		TeamSize: web.ParseFormNumber(values.TeamSize), RoundMinutes: web.ParseFormNumber(values.RoundMinutes),
		Format: values.Format, AllowsDraws: values.AllowsDraws, IsThirdPlaceBeforeFinal: values.IsThirdPlaceBeforeFinal,
		GroupSize: web.ParseFormNumber(values.GroupSize), AdvancingPerGroup: web.ParseFormNumber(values.AdvancingPerGroup),
		SwissRoundCount: web.ParseFormNumber(values.SwissRoundCount), PlayoffTeamCount: web.ParseFormNumber(values.PlayoffTeamCount),
		ScoreKind: values.ScoreKind, SubmissionMinutes: web.ParseFormNumber(values.SubmissionMinutes),
	}
}

// renderFormWithErrors shows the form with errors: with HTMX only the
// fragment (always 200, since HTMX does not swap 4xx), otherwise the whole page with 422. It keeps the
// submitted state: with the current one, the next attempt would overwrite what somebody else saved.
func (h *Handler) renderFormWithErrors(w http.ResponseWriter, r *http.Request, form templateFormData) {
	form.FormVersion = web.FormatFormVersion(web.ReadFormVersion(r))
	if web.IsHTMX(r) {
		h.render.Partial(w, http.StatusOK, "admin_tournament_template_form", form)
		return
	}
	title := messages.Text("tournaments.template_create_title")
	if !form.IsNew {
		title = form.Template.Latest.Name
	}
	h.render.ManagementPage(w, r, http.StatusUnprocessableEntity, "management_tournament_template_edit", title, "tournaments", templateEditPageData{Form: form})
}

// showNewTemplateForm (GET /management/tournament-templates/new) shows the empty
// form (team size 1, round time 30 minutes, single elimination and the
// default parameters of the other modes pre-filled).
func (h *Handler) showNewTemplateForm(w http.ResponseWriter, r *http.Request) {
	values := templateFormValues{TeamSize: "1", RoundMinutes: "30"}
	values.setFormatSettings(DefaultFormatSettings())
	form := newTemplateFormData(r, nil, values, nil)
	h.render.ManagementPage(w, r, http.StatusOK, "management_tournament_template_edit", messages.Text("tournaments.template_create_title"), "tournaments", templateEditPageData{Form: form})
}

// createTemplate (POST /management/tournament-templates) creates a template with
// version 1 and opens its page (flash; with HTMX via HX-Redirect).
// Errors show the form again.
func (h *Handler) createTemplate(w http.ResponseWriter, r *http.Request) {
	// 1. Read and validate input
	values, input := readTemplateForm(r)
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		h.renderFormWithErrors(w, r, newTemplateFormData(r, nil, values, fieldErrors))
		return
	}

	// 2. Save; a duplicate name only shows up here (checked under lock)
	templateID, err := h.service.CreateTemplate(r.Context(), input, auth.CurrentUserFrom(r.Context()).ID)
	if errors.Is(err, ErrNameTaken) {
		h.renderFormWithErrors(w, r, newTemplateFormData(r, nil, values, map[string]string{"name": templateNameTakenMessage}))
		return
	}
	if err != nil {
		h.render.Fail(w, r, err)
		return
	}

	// 3. To the template's page
	web.SetFlash(w, web.KindSuccess, messages.TextWith("tournaments.template_created", input.Name))
	web.Redirect(w, r, managementTemplateURL(templateID))
}

// showEditTemplateForm (GET /management/tournament-templates/{id}/edit) shows the
// form with the values of the newest version.
func (h *Handler) showEditTemplateForm(w http.ResponseWriter, r *http.Request) {
	tournamentTemplate, found := h.loadTemplate(w, r)
	if !found {
		return
	}
	latest := tournamentTemplate.Latest
	values := templateFormValues{Name: latest.Name, Rules: latest.Rules,
		TeamSize: strconv.Itoa(latest.TeamSize), RoundMinutes: strconv.Itoa(latest.RoundMinutes)}
	values.setFormatSettings(latest.FormatSettings)
	form := newTemplateFormData(r, &tournamentTemplate.Template, values, nil)
	h.render.ManagementPage(w, r, http.StatusOK, "management_tournament_template_edit", latest.Name, "tournaments", templateEditPageData{Form: form})
}

// updateTemplate (POST /management/tournament-templates/{id}) creates a new version
// if something has changed, otherwise only the message "Keine Änderung".
// Then back to the page (flash; with HTMX via HX-Redirect). Errors show the
// form again; if somebody has saved the template since the form was loaded, 409.
func (h *Handler) updateTemplate(w http.ResponseWriter, r *http.Request) {
	tournamentTemplate, found := h.loadTemplate(w, r)
	if !found {
		return
	}
	// 1. Read and validate input
	values, input := readTemplateForm(r)
	if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
		h.renderFormWithErrors(w, r, newTemplateFormData(r, &tournamentTemplate.Template, values, fieldErrors))
		return
	}

	// 2. Save new version (the store compares with the newest)
	isCreated, err := h.service.SaveTemplateVersion(r.Context(), tournamentTemplate.ID, web.ReadFormVersion(r), input, auth.CurrentUserFrom(r.Context()).ID)
	if errors.Is(err, ErrNameTaken) {
		h.renderFormWithErrors(w, r, newTemplateFormData(r, &tournamentTemplate.Template, values, map[string]string{"name": templateNameTakenMessage}))
		return
	}
	if err != nil {
		h.render.Fail(w, r, web.TranslateStoreError(err, errTemplateNotFound))
		return
	}

	// 3. Back to the template's page
	if isCreated {
		web.SetFlash(w, web.KindSuccess, messages.TextWith("tournaments.template_version_saved", tournamentTemplate.Latest.Version+1))
	} else {
		web.SetFlash(w, web.KindInfo, messages.Text("tournaments.template_unchanged"))
	}
	web.Redirect(w, r, managementTemplateURL(tournamentTemplate.ID))
}

// ---------- Deletion ----------

// deleteTemplate (DELETE /management/tournament-templates/{id}) deletes a template
// with all versions – not if a tournament uses a version (409).
// From the template's page (?from=page) it goes with flash to the list; in the
// list only the row disappears (empty response, toast).
func (h *Handler) deleteTemplate(w http.ResponseWriter, r *http.Request) {
	tournamentTemplate, found := h.loadTemplate(w, r)
	if !found {
		return
	}
	err := h.service.DeleteTemplate(r.Context(), tournamentTemplate.ID)
	if errors.Is(err, ErrTemplateInUse) {
		err = errTemplateInUse
	}
	// Already deleted (e.g. second tab): the goal is reached, so no error
	if err != nil && !errors.Is(err, ErrTemplateNotFound) {
		h.render.Fail(w, r, err)
		return
	}
	message := messages.TextWith("tournaments.template_deleted", tournamentTemplate.Latest.Name)
	if r.URL.Query().Get("from") == "page" {
		web.SetFlash(w, web.KindSuccess, message)
		web.Redirect(w, r, "/management/tournament-templates")
		return
	}
	web.Toast(w, web.KindSuccess, message)
	w.WriteHeader(http.StatusOK)
}

// ---------- Helper functions ----------

// managementTemplateURL is the address of a template in the admin.
func managementTemplateURL(templateID int64) string {
	return fmt.Sprintf("/management/tournament-templates/%d", templateID)
}
