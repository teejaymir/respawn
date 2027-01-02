// HTTP: public tournament page (/events/{id}/tournaments/{tid}) and the
// actions of the participants: register and withdraw (team size 1), found a team,
// join, leave, remove members as captain, report the result of one's
// own match and submit a value for highscore.
//
// Viewing is public (also without login): key data, rules, teams and bracket.
// Every action requires a login (anonymous → login via the guard). The rules
// are checked by the store in transactions; the page shows beforehand only what
// will probably work, and otherwise briefly names the reason.

package tournaments

import (
	"fmt"
	"net/http"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/messages"
	"respawn/internal/tournaments/competition"
	"respawn/web"
)

// registerPublic serves the public tournament page and the actions of the
// participants (actions only with login, no particular permission).
func (h *Handler) registerPublic(mux web.Router) {
	requireLogin := h.guard.RequireLogin
	mux.HandleFunc("GET /events/{id}/tournaments/{tid}", h.showPublicTournament)
	mux.HandleFunc("POST /events/{id}/tournaments/{tid}/registration", requireLogin(h.registerSelf))
	mux.HandleFunc("DELETE /events/{id}/tournaments/{tid}/registration", requireLogin(h.cancelRegistration))
	mux.HandleFunc("POST /events/{id}/tournaments/{tid}/teams", requireLogin(h.foundTeam))
	mux.HandleFunc("POST /events/{id}/tournaments/{tid}/teams/{teamID}/members", requireLogin(h.joinTeam))
	mux.HandleFunc("POST /events/{id}/tournaments/{tid}/teams/{teamID}/password", requireLogin(h.regenerateTeamPassword))
	mux.HandleFunc("POST /events/{id}/tournaments/{tid}/teams/{teamID}/captain", requireLogin(h.handOverCaptain))
	mux.HandleFunc("DELETE /events/{id}/tournaments/{tid}/teams/{teamID}/members/{userID}", requireLogin(h.removeTeamMember))
	mux.HandleFunc("POST /events/{id}/tournaments/{tid}/matches/{matchID}/report", requireLogin(h.reportScore))
	mux.HandleFunc("POST /events/{id}/tournaments/{tid}/highscores", requireLogin(h.submitHighscore))
}

// ---------- Data for the templates ----------

// publicTournamentPageData feeds the page tournament_show.
type publicTournamentPageData struct {
	Event         EventInfo
	Tournament    tournamentWithRules
	StartsAtLabel string
	Participation participationData
	Bracket       *publicBracketData // nil before the start
}

// tournamentWithRules is the tournament of the page tournament_show. Only this page shows the rules; for its template,
// also one of a theme, .Tournament.Version is the version with them.
type tournamentWithRules struct {
	Tournament
	Version VersionWithRules // hides Tournament.Version, the same version without the rules
}

// participationData feeds the section "Teilnahme" (fragment
// tournament_participation): teams or participants and – depending on the
// viewer's situation – register, found a team, join, leave or the reason
// why it is not possible. After each action the server delivers the section anew.
type participationData struct {
	EventID            int64
	Tournament         Tournament // freshly loaded (number of teams)
	Teams              []participationTeam
	IsRegistrationOpen bool // registration phase and start time not reached yet
	IsLoggedIn         bool
	ViewerID           int64 // 0 without login
	LoginURL           string
	IsEntered          bool // the viewer is in a team of this tournament
	IsCaptain          bool // … and captain there
	// Team actions at the top of the section (teams of more than one person, registration
	// open): a member can leave, the captain can dissolve the team. The server decides, the
	// template only shows the buttons.
	CanLeaveTeam       bool
	CanDissolveTeam    bool
	ViewerTeamID       int64  // the viewer's team; 0 = none
	ViewerTeamLabel    string // its name for the confirmation questions
	OtherMemberCount   int    // members of the viewer's team besides the viewer
	EntryBlockedReason string // why they cannot enter; empty = possible (or already entered)
	IsFull             bool   // max. teams reached: no more registering or founding, joining still works

	// Forms after an error: "Team gründen" (field name) or "Beitreten"
	// (field team_password at team JoinTeamID)
	TeamName   string
	JoinTeamID int64
	Errors     map[string]string
}

// IsSinglePlayer reports whether the tournament runs without teams (team size 1).
func (data participationData) IsSinglePlayer() bool { return data.Tournament.Version.TeamSize == 1 }

// TeamPasswordLength returns the length of a team password for maxlength in the join form.
func (data participationData) TeamPasswordLength() int { return teamPasswordLength }

// CanJoin reports whether the viewer can join open teams.
func (data participationData) CanJoin() bool {
	return data.IsRegistrationOpen && data.IsLoggedIn && !data.IsEntered && data.EntryBlockedReason == ""
}

// publicBracketData feeds the section "Turnierbaum" (fragment
// tournament_public_bracket): the bracket without orga forms and, if the
// viewer is captain in open matches, for each match the form "Ergebnis
// melden". In a knockout bracket there is at most one match; in group mode
// there can be several.
type publicBracketData struct {
	EventID      int64
	TournamentID int64
	Bracket      Bracket
	OwnMatches   []*ownMatchView // empty if the viewer cannot report a result right now
	// Highscore: own submissions and "Wert einreichen"; nil if the
	// viewer is not in the tournament (or for other modes)
	OwnHighscore *ownHighscoreView
}

// ownMatchView is an open match of the viewer from their point of view: own
// team first, the points turned accordingly (the store saves score1/score2
// for team 1/team 2 of the match).
type ownMatchView struct {
	MatchID               int64
	RoundLabel            string
	OwnLabel              string
	OpponentLabel         string
	IsReported            bool
	ReportedOwnScore      *int
	ReportedOpponentScore *int
	ReportedByNickname    string
	ExpectedTeams         ExpectedTeams // the pairing shown here, sent along by the form (team1_id, team2_id)

	// Form after an error: messages per field (own_score, opponent_score) and inputs
	Errors             map[string]string
	OwnScoreValue      string
	OpponentScoreValue string
}

// ---------- Reasons ----------

// Reasons why someone cannot register (short, next to the missing button).
var (
	reasonRegistrationClosed = messages.Text("tournaments.reason_registration_closed")
	reasonNotPaid            = messages.Text("tournaments.reason_not_paid")
	reasonNotRegistered      = messages.Text("tournaments.reason_not_registered")
	reasonOrgaNotAllowed     = messages.Text("tournaments.reason_orga_not_allowed")
	reasonNotEnoughTokens    = messages.Text("tournaments.reason_not_enough_tokens")
)

// entryBlockedReason names the reason why a logged-in user who has not yet
// registered cannot register – the same checks as
// checkCanEnter in the store; empty = possible. "Turnier voll" is checked by the caller
// separately, because it does not prevent joining open teams.
func entryBlockedReason(attendeeStatus string, rules attendance.Rules, freeTokens, tokenCost int) string {
	switch {
	case attendeeStatus == attendance.StatusOrga && !rules.CanPlay(attendeeStatus):
		return reasonOrgaNotAllowed
	case !rules.CanPlay(attendeeStatus) && rules.IsFree:
		return reasonNotRegistered
	case !rules.CanPlay(attendeeStatus):
		return reasonNotPaid
	case freeTokens < tokenCost:
		return reasonNotEnoughTokens
	}
	return ""
}

// ---------- Loading ----------

// isRegistrationOpen reports whether someone can register or withdraw:
// registration phase and start time not reached yet (like beginRegistration in the store).
func isRegistrationOpen(tournament Tournament) bool {
	return tournament.IsInRegistration() && time.Now().Before(tournament.StartsAt)
}

// loadFreshParticipation reloads tournament (the number of teams may have just
// changed) and teams after an action and works out the section "Teilnahme".
func (h *Handler) loadFreshParticipation(r *http.Request, event EventInfo, tournament Tournament) (participationData, error) {
	freshTournament, err := h.service.GetTournament(r.Context(), tournament.ID)
	if err != nil {
		return participationData{}, err
	}
	teams, err := h.service.ListTeams(r.Context(), tournament.ID)
	if err != nil {
		return participationData{}, err
	}
	return h.loadParticipation(r, event, freshTournament, teams)
}

// loadParticipation works out from the viewer's point of view which actions are
// possible; tournament and teams are loaded by the caller (in the same request).
func (h *Handler) loadParticipation(r *http.Request, event EventInfo, tournament Tournament, teams []Team) (participationData, error) {
	// 1. Key data of the registration
	data := participationData{
		EventID:            event.ID,
		Tournament:         tournament,
		IsRegistrationOpen: isRegistrationOpen(tournament),
		LoginURL:           "/login?return_to=" + publicTournamentURL(event.ID, tournament.ID),
		IsFull:             tournament.TeamCount >= tournament.MaxTeams,
	}

	// 2. Teams from the viewer's point of view
	currentUser := auth.CurrentUserFrom(r.Context())
	data.IsLoggedIn = currentUser != nil
	if currentUser != nil {
		data.ViewerID = currentUser.ID
	}
	for _, team := range teams {
		view := newParticipationTeam(team, data.ViewerID, data.IsRegistrationOpen)
		data.IsEntered = data.IsEntered || view.IsViewerTeam
		data.IsCaptain = data.IsCaptain || view.isCaptainOf(data.ViewerID)
		if view.IsViewerTeam && tournament.Version.TeamSize > 1 {
			data.ViewerTeamID, data.ViewerTeamLabel = team.ID, team.Label()
			data.OtherMemberCount = len(team.Members) - 1
			data.CanDissolveTeam = data.IsRegistrationOpen && view.isCaptainOf(data.ViewerID)
			data.CanLeaveTeam = data.IsRegistrationOpen && !data.CanDissolveTeam
		}
		data.Teams = append(data.Teams, view)
	}

	// 3. Reason if registering is not possible (only if it is an option at all)
	switch {
	case !data.IsRegistrationOpen:
		data.EntryBlockedReason = reasonRegistrationClosed
	case currentUser != nil && !data.IsEntered:
		attendeeStatus, err := h.service.ViewerStatus(r.Context(), event.ID, currentUser.ID)
		if err != nil {
			return participationData{}, err
		}
		spentTokens, maxTokens, err := h.service.TokenBalance(r.Context(), event.ID, currentUser.ID)
		if err != nil {
			return participationData{}, err
		}
		data.EntryBlockedReason = entryBlockedReason(attendeeStatus, event.Rules, maxTokens-spentTokens, tournament.TokenCost)
	}
	return data, nil
}

// loadFreshPublicBracket loads the teams after an action and the section
// "Turnierbaum" (loadPublicBracket).
func (h *Handler) loadFreshPublicBracket(r *http.Request, tournament Tournament) (*publicBracketData, error) {
	teams, err := h.service.ListTeams(r.Context(), tournament.ID)
	if err != nil {
		return nil, err
	}
	return h.loadPublicBracket(r, tournament, teams)
}

// loadPublicBracket loads the bracket of a started tournament (without forms
// of the orga) and the open matches of the viewer if they are captain there
// – for highscore, instead the leaderboard and the own submissions; before
// the start nil – also while the tournament is only drawn: the draw stays secret until the
// start, so no pairing or time slot reaches a public template. teams are the teams of the
// tournament, loaded by the caller.
func (h *Handler) loadPublicBracket(r *http.Request, tournament Tournament, teams []Team) (*publicBracketData, error) {
	if tournament.IsInRegistration() || tournament.IsDrawn() {
		return nil, nil
	}
	bracket, matches, err := h.buildBracket(r, tournament, teams, false)
	if err != nil {
		return nil, err
	}
	data := &publicBracketData{EventID: tournament.EventID, TournamentID: tournament.ID, Bracket: bracket}

	// Highscore: the viewer's own submissions instead of open matches
	currentUser := auth.CurrentUserFrom(r.Context())
	if data.Bracket.Highscore != nil {
		if currentUser != nil {
			data.OwnHighscore, err = h.loadOwnHighscore(r, tournament, teams, data.Bracket.Highscore, currentUser.ID)
		}
		return data, err
	}

	// Only a running tournament has open matches; the captain may report
	if currentUser == nil || tournament.Status != StatusRunning {
		return data, nil
	}
	ownTeamID := captainTeamID(teams, currentUser.ID)
	if ownTeamID == 0 {
		return data, nil
	}
	for _, match := range matches {
		// In a knockout bracket a team has at most one open match with an opponent, in
		// groups several. Matches awarded as walkover are not open; a
		// disqualified team reports nothing (it cannot win, the store
		// rejects it).
		if canReportMatch(match, ownTeamID) {
			data.OwnMatches = append(data.OwnMatches, newOwnMatchView(match, ownTeamID, roundCountOfStage(matches, match)))
		}
	}
	return data, nil
}

// loadOwnHighscore returns the submissions of the team that userID is in,
// and whether they may submit (captain, not disqualified, submitting
// open); nil if they are not in the tournament.
func (h *Handler) loadOwnHighscore(r *http.Request, tournament Tournament, teams []Team, stage *HighscoreStage,
	userID int64) (*ownHighscoreView, error) {
	team, isInTeam := teamOfUser(teams, userID)
	if !isInTeam {
		return nil, nil
	}
	entries, hasMoreEntries, err := h.service.ListHighscoreEntriesOfTeam(r.Context(), tournament.ID, team.ID)
	if err != nil {
		return nil, err
	}
	view := newOwnHighscoreView(tournament, team, stage, userID)
	view.Entries = withoutReviewDetails(newHighscoreEntryViews(entries, teams, tournament.Version.ScoreKind, h.location))
	view.EntriesShownLimit = shownLimitOf(hasMoreEntries)
	return view, nil
}

// captainTeamID returns the team whose captain the user is among the teams of a tournament (0 = none).
func captainTeamID(teams []Team, userID int64) int64 {
	for _, team := range teams {
		if team.CaptainUserID == userID {
			return team.ID
		}
	}
	return 0
}

// roundCountOfStage returns the number of rounds in the stage (and the group)
// of the match – for round names like "Halbfinale".
func roundCountOfStage(matches []Match, match Match) int {
	roundCount := 0
	for _, other := range matches {
		if other.Stage == match.Stage && other.GroupNumber == match.GroupNumber {
			roundCount = max(roundCount, other.Round)
		}
	}
	return roundCount
}

// ownRoundLabel names a match for the team that plays it: the round ("Halbfinale"), in group
// mode group, round and match ("Gruppe A · Runde 2 · Spiel 1") – a team has several open
// matches there, "Runde 2" alone would not tell them apart. roundCount is the number of rounds
// of the match's stage (roundCountOfStage). Shared by the tournament page and "Meine LAN".
func ownRoundLabel(match Match, roundCount int) string {
	if match.Stage == competition.StageGroup {
		return matchLabel(match.Stage, match.GroupNumber, match.Round, match.Position, roundCount)
	}
	return stageRoundLabel(match.Stage, match.Round, roundCount)
}

// newOwnMatchView presents the match from the point of view of team ownTeamID; roundCount
// is the number of rounds of its stage (roundCountOfStage).
func newOwnMatchView(match Match, ownTeamID int64, roundCount int) *ownMatchView {
	view := &ownMatchView{MatchID: match.ID, RoundLabel: ownRoundLabel(match, roundCount),
		ExpectedTeams: ExpectedTeams{Team1ID: &match.Team1.ID, Team2ID: &match.Team2.ID, IsGiven: true},
		IsReported:    match.Status == competition.MatchReported, ReportedByNickname: match.ReportedByNickname}
	if match.Team1.ID == ownTeamID {
		view.OwnLabel, view.OpponentLabel = match.Team1.Label, match.Team2.Label
		view.ReportedOwnScore, view.ReportedOpponentScore = match.Score1, match.Score2
	} else {
		view.OwnLabel, view.OpponentLabel = match.Team2.Label, match.Team1.Label
		view.ReportedOwnScore, view.ReportedOpponentScore = match.Score2, match.Score1
	}
	return view
}

// ---------- Page ----------

// showPublicTournament (GET /events/{id}/tournaments/{tid}, public) shows
// a tournament: key data, after the start the bracket (with "Ergebnis melden" for
// one's own open match), teams or participants with the possible actions
// and the rules. Unknown event or tournament of another event → 404.
func (h *Handler) showPublicTournament(w http.ResponseWriter, r *http.Request) {
	event, tournament, found := h.loadTournament(w, r)
	if !found {
		return
	}
	h.renderPublicPage(w, r, http.StatusOK, event, tournament, nil)
}

// renderPublicPage loads rules, participation and bracket and renders the page. prepare may
// change the data beforehand (enter form errors); nil = nothing.
func (h *Handler) renderPublicPage(w http.ResponseWriter, r *http.Request, status int, event EventInfo, tournament Tournament,
	prepare func(*publicTournamentPageData)) {
	version, err := h.service.GetTournamentRules(r.Context(), tournament)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	data := publicTournamentPageData{Event: event, Tournament: tournamentWithRules{Tournament: tournament, Version: version},
		StartsAtLabel: web.FormatWeekdayTime(tournament.StartsAt, h.location)}
	// The tournament is from this request; participation and bracket share the teams
	teams, err := h.service.ListTeams(r.Context(), tournament.ID)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if data.Participation, err = h.loadParticipation(r, event, tournament, teams); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if data.Bracket, err = h.loadPublicBracket(r, tournament, teams); err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if prepare != nil {
		prepare(&data)
	}
	h.render.Page(w, r, status, "tournament_show", web.PageData{Title: tournament.Name, MenuItem: "events", Data: data})
}

// respondWithParticipation responds after an action on the participation: with
// HTMX the reloaded section (fragment tournament_participation) and a
// toast, without HTMX flash and redirect to the tournament page.
func (h *Handler) respondWithParticipation(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament, message string) {
	respondWithSection(h, w, r, publicTournamentURL(event.ID, tournament.ID), message, "tournament_participation",
		func() (participationData, error) { return h.loadFreshParticipation(r, event, tournament) })
}

// renderParticipationErrors shows the section "Teilnahme" with the errors and
// input that prepare enters: with HTMX only the fragment tournament_participation
// (200, since HTMX does not swap 4xx), otherwise the whole page with 422.
func (h *Handler) renderParticipationErrors(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament,
	prepare func(*participationData)) {
	if !web.IsHTMX(r) {
		h.renderPublicPage(w, r, http.StatusUnprocessableEntity, event, tournament, func(data *publicTournamentPageData) {
			prepare(&data.Participation)
		})
		return
	}
	data, err := h.loadFreshParticipation(r, event, tournament)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	prepare(&data)
	h.render.Partial(w, http.StatusOK, "tournament_participation", data)
}

// respondWithPublicBracket responds after a report or submission: with HTMX the
// reloaded section "Turnierbaum" (fragment tournament_public_bracket) and a
// toast, without HTMX flash and redirect to the tournament page.
func (h *Handler) respondWithPublicBracket(w http.ResponseWriter, r *http.Request, event EventInfo, tournament Tournament, message string) {
	respondWithSection(h, w, r, publicTournamentURL(event.ID, tournament.ID), message, "tournament_public_bracket",
		func() (*publicBracketData, error) { return h.loadFreshPublicBracket(r, tournament) })
}

// renderPublicBracketErrors shows the section "Turnierbaum" with the errors and
// input of a form: with HTMX only the fragment tournament_public_bracket (200,
// since HTMX does not swap 4xx), otherwise the whole page with pageStatus (422, or 429 for a
// limit). prepare enters them and reports whether the form is on the page at all (bracket may be nil
// before the start); if not, the response is formMissingError instead – errors on
// a form the viewer cannot see would let the action fizzle out without a word.
func (h *Handler) renderPublicBracketErrors(w http.ResponseWriter, r *http.Request, pageStatus int, event EventInfo,
	tournament Tournament, formMissingError error, prepare func(*publicBracketData) bool) {
	bracket, err := h.loadFreshPublicBracket(r, tournament)
	if err != nil {
		h.render.Fail(w, r, translateError(err))
		return
	}
	if !prepare(bracket) {
		h.render.Fail(w, r, formMissingError)
		return
	}
	if !web.IsHTMX(r) {
		h.renderPublicPage(w, r, pageStatus, event, tournament, func(data *publicTournamentPageData) {
			prepare(data.Bracket)
		})
		return
	}
	h.render.Partial(w, http.StatusOK, "tournament_public_bracket", bracket)
}

// ---------- Helper functions ----------

// publicTournamentURL is the public address of a tournament.
func publicTournamentURL(eventID, tournamentID int64) string {
	return fmt.Sprintf("/events/%d/tournaments/%d", eventID, tournamentID)
}
