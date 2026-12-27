// View of a team in the section "Teilnahme" of the public tournament page: what everybody may
// know about it, plus what the viewer may do and – only for the captain – the team password.

package tournaments

// participationTeam is a team from the viewer's point of view. It lists its fields one by one
// instead of embedding Team: seeding, draw number and group are the orga's business until the
// start, and a template – also one of a theme – can print everything that is in its data.
type participationTeam struct {
	ID             int64
	Label          string // team name, or nickname for team size 1
	CaptainUserID  int64
	Members        []participationMember // captain first
	IsComplete     bool                  // as many members as the team size
	IsDisqualified bool
	// JoinPassword is the team password, filled only for the captain (IsPasswordVisible)
	JoinPassword      string
	IsPasswordVisible bool

	IsViewerTeam          bool // the viewer belongs to it
	CanRemoveMembers      bool // the viewer is captain and registration is open
	CanRegeneratePassword bool // captain and registration open
	CanHandOverCaptain    bool // captain, team size > 1 and registration open: others can become captain
}

// participationMember is a person in a participationTeam.
type participationMember struct {
	UserID   int64
	Nickname string
}

// newParticipationTeam builds the view of team for the viewer viewerID (0 = not
// logged in). The team password stays only in the captain's view: templates get
// only what the viewer may see, hiding it with an {{if}} would not be enough,
// because a changed template could still print it.
func newParticipationTeam(team Team, viewerID int64, isRegistrationOpen bool) participationTeam {
	view := participationTeam{ID: team.ID, Label: team.Label(), CaptainUserID: team.CaptainUserID,
		IsComplete: team.IsComplete, IsDisqualified: team.IsDisqualified}
	for _, member := range team.Members {
		view.Members = append(view.Members, participationMember{UserID: member.UserID, Nickname: member.Nickname})
	}
	if viewerID == 0 {
		return view
	}
	view.IsViewerTeam = team.HasMember(viewerID)
	if !view.isCaptainOf(viewerID) {
		return view
	}
	view.JoinPassword = team.JoinPassword
	view.IsPasswordVisible = team.JoinPassword != ""
	view.CanRemoveMembers = isRegistrationOpen
	view.CanRegeneratePassword = view.IsPasswordVisible && isRegistrationOpen
	view.CanHandOverCaptain = isRegistrationOpen && len(team.Members) > 1
	return view
}

// isCaptainOf reports whether viewerID (0 = not logged in) is the captain of the team.
// Unexported, so templates cannot call it.
func (view participationTeam) isCaptainOf(viewerID int64) bool {
	return viewerID != 0 && view.CaptainUserID == viewerID
}
