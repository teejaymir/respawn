package sampledata

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"respawn/internal/attendance"
	"respawn/internal/auth"
	"respawn/internal/circulars"
	"respawn/internal/locations"
	"respawn/internal/sponsors"
	"respawn/internal/support"
	"respawn/internal/teamplan"
	"respawn/internal/tournaments"
	"respawn/internal/tournaments/competition"
)

func TestSampleAccounts(t *testing.T) {
	accountsPerRole := map[string]int{}
	emails := map[string]bool{}
	for _, account := range sampleAccounts() {
		accountsPerRole[account.RoleName]++
		if emails[account.Email] {
			t.Errorf("email address %q duplicated", account.Email)
		}
		emails[account.Email] = true
		// Same check as when creating via the user interface
		input := auth.UserInput{Profile: account.Profile, Password: SamplePassword, IsActive: true}
		if fieldErrors := input.Validate(true); len(fieldErrors) > 0 {
			t.Errorf("%s invalid: %v", account.Email, fieldErrors)
		}
	}
	want := map[string]int{roleAdministrator: 1, roleOrga: 10, roleParticipant: 20}
	for roleName, wantCount := range want {
		if accountsPerRole[roleName] != wantCount {
			t.Errorf("%s: %d accounts, want %d", roleName, accountsPerRole[roleName], wantCount)
		}
	}
	if !emails["orga10@respawn.test"] || !emails["teilnehmer20@respawn.test"] {
		t.Error("expected numbering orga01…orga10 and teilnehmer01…teilnehmer20")
	}
}

func TestSampleCirculars(t *testing.T) {
	group := circulars.GroupInput{Name: sampleCircularGroupName}
	if fieldErrors := group.Validate(); len(fieldErrors) > 0 {
		t.Errorf("group invalid: %v", fieldErrors)
	}
	accounts := map[string]bool{}
	for _, account := range sampleAccounts() {
		accounts[account.Email] = true
	}
	for _, mailbox := range append(sampleCircularGroupMailboxes(), sampleCircularAuthorMailbox) {
		if !accounts[sampleEmail(mailbox)] {
			t.Errorf("%s is not a sample account", mailbox)
		}
	}
	// the account without circular mails would be a recipient of the sent mail
	statusOfOptOut := ""
	for _, attendee := range sampleEventAttendees() {
		if attendee.Email == sampleEmail(sampleCircularOptOutMailbox) {
			statusOfOptOut = attendee.Status
		}
	}
	if !slices.Contains(sampleSentCircular().EventStatuses, statusOfOptOut) {
		t.Errorf("%s has status %q and gets the sent mail by no source", sampleCircularOptOutMailbox, statusOfOptOut)
	}
	for _, sample := range []sampleCircular{sampleSentCircular(), samplePlannedCircular()} {
		input := circulars.Input{Subject: sample.Subject, Body: fmt.Sprintf(sample.Body, 7)}
		input.Normalize()
		if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
			t.Errorf("%q invalid: %v", sample.Subject, fieldErrors)
		}
		if !strings.Contains(input.Body, "(/events/7)") || strings.Contains(input.Body, "%!") {
			t.Errorf("%q: link to the test party is wrong: %s", sample.Subject, input.Body)
		}
		source := circulars.SourceInput{Kind: circulars.SourceEvent, EventID: 7, Statuses: slices.Clone(sample.EventStatuses)}
		source.Normalize()
		if len(source.Statuses) != len(sample.EventStatuses) {
			t.Errorf("%q: unknown attendance status in %v", sample.Subject, sample.EventStatuses)
		}
	}
}

func TestWelcomeBody(t *testing.T) {
	access := describeDatabaseAccess("postgres://respawn:geheim@db:5432/respawn?sslmode=disable")
	if access != (databaseAccess{Server: "db", Port: "5432", User: "respawn", Password: "geheim", Database: "respawn"}) {
		t.Fatalf("login data read wrongly: %+v", access)
	}
	body := buildWelcomeBody(access, false)
	for _, expected := range []string{SamplePassword, "`admin@respawn.test`", "`orga07@respawn.test`", "`teilnehmer13@respawn.test`", "Lena Hoffmann", adminerURL, "`geheim`", "`db`", sampleLocationName, "/management/locations", "/management/circulars", sampleCircularGroupName, "`A-01` … `D-20`", "Teamplanung", "Turniere", "10 Tokens"} {
		if !strings.Contains(body, expected) {
			t.Errorf("guide does not contain %q", expected)
		}
	}
	if describeDatabaseAccess("kein url %%").User != "" {
		t.Error("invalid address should yield empty details")
	}
}

// TestWelcomeBodyKeycloak checks that the guide explains the Keycloak accounts only on a system with the
// connection, and that this section stands before the one about the database and changes nothing else.
func TestWelcomeBodyKeycloak(t *testing.T) {
	access := databaseAccess{Server: "db", Port: "5432"}
	withoutKeycloak, withKeycloak := buildWelcomeBody(access, false), buildWelcomeBody(access, true)
	if strings.Contains(withoutKeycloak, "Keycloak") {
		t.Error("guide mentions Keycloak without the connection")
	}
	start, end := strings.Index(withKeycloak, "## Keycloak\n"), strings.Index(withKeycloak, "## Datenbank\n")
	if start < 0 || end < start {
		t.Fatalf("section Keycloak at %d, section Datenbank at %d", start, end)
	}
	for _, expected := range []string{keycloakAdminConsoleURL, SamplePassword, "`orga06@…` … `orga10@…`", "`keycloak01@…` … `keycloak05@…`"} {
		if !strings.Contains(withKeycloak[start:end], expected) {
			t.Errorf("section Keycloak does not contain %q", expected)
		}
	}
	if withKeycloak[:start]+withKeycloak[end:] != withoutKeycloak {
		t.Error("the connection to Keycloak changes other sections of the guide")
	}
}

// TestSampleEventPeriod checks that the sample event starts on a Friday at
// 18:00, ends on Sunday at 14:00 and lies in the future.
func TestSampleEventPeriod(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for day := range 7 {
		now := time.Date(2026, 11, 1+day, 21, 0, 0, 0, berlin) // 01.11.2026 is a Sunday
		start, end := sampleEventPeriod(now, berlin, 2)
		if start.Weekday() != time.Friday || start.Hour() != 18 || end.Weekday() != time.Sunday || end.Hour() != 14 {
			t.Errorf("%s: period %s – %s", now.Format("Mon 02.01."), start, end)
		}
		if days := start.Sub(now).Hours() / 24; days < 13 || days > 21 {
			t.Errorf("%s: start in %.1f days, want 13–21", now.Format("Mon 02.01."), days)
		}
	}
	if attendees := sampleEventAttendees(); len(attendees) != len(orgaPeople)+sampleEventAttendingParticipants {
		t.Errorf("%d attendees, want %d", len(attendees), len(orgaPeople)+sampleEventAttendingParticipants)
	}
	statusCounts := map[string]int{}
	for _, attendance := range sampleEventAttendees() {
		statusCounts[attendance.Status]++
	}
	if statusCounts[attendance.StatusOrga] != 10 || statusCounts[attendance.StatusPaid] != 8 || statusCounts[attendance.StatusRegistered] != 4 {
		t.Errorf("attendance status: %v, want orga 10, paid 8, registered 4", statusCounts)
	}
}

// TestSampleMinors checks that exactly teilnehmer19 and teilnehmer20 are younger than
// 18 at the start of the test party.
func TestSampleMinors(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	start, _ := sampleEventPeriod(time.Date(2026, 11, 1, 12, 0, 0, 0, berlin), berlin, 2)
	var minors []string
	for _, account := range sampleAccounts() {
		if auth.AgeOn(account.BirthDate, start) < 18 {
			minors = append(minors, account.Email)
		}
	}
	if strings.Join(minors, ",") != "teilnehmer19@respawn.test,teilnehmer20@respawn.test" {
		t.Errorf("minors: %v", minors)
	}
}

// TestSampleNicknamesUnique checks that every nickname occurs only once –
// without distinguishing upper and lower case, like the index
// users_nickname_key (migration 0001_accounts).
func TestSampleNicknamesUnique(t *testing.T) {
	seenNicknames := map[string]bool{}
	for _, account := range sampleAccounts() {
		nickname := strings.ToLower(account.Nickname)
		if seenNicknames[nickname] {
			t.Errorf("nickname %q duplicated", account.Nickname)
		}
		seenNicknames[nickname] = true
	}
}

// TestSampleHallCells checks that the seating plan "Halle" including groups passes the
// editor's validation (locations.ParseSeatGroups, locations.ParseCells), has exactly
// sampleHallSeatCount seats and that every seat is in one of the four groups
// – 20 seats each with unique labels A-01 … D-20.
func TestSampleHallCells(t *testing.T) {
	// 1. Check groups and cells as the editor does
	seatGroupsJSON, err := json.Marshal(buildSampleHallSeatGroups())
	if err != nil {
		t.Fatal(err)
	}
	parsedSeatGroups, err := locations.ParseSeatGroups(string(seatGroupsJSON))
	if err != nil {
		t.Fatalf("ParseSeatGroups rejects the hall groups: %v", err)
	}
	if len(parsedSeatGroups) != 4 {
		t.Fatalf("%d groups, want 4", len(parsedSeatGroups))
	}
	cells := buildSampleHallCells()
	cellsJSON, err := json.Marshal(cells)
	if err != nil {
		t.Fatal(err)
	}
	parsedCells, err := locations.ParseCells(string(cellsJSON), sampleHallWidth, sampleHallHeight, parsedSeatGroups)
	if err != nil {
		t.Fatalf("ParseCells rejects the hall: %v", err)
	}
	if !slices.Equal(parsedCells, cells) {
		t.Error("fields not sorted like ParseCells")
	}

	// 2. Count seats: 20 per group, none without group, labels unique
	seatCount := 0
	seatsPerGroup := map[string]int{}
	seenSeatLabels := map[string]bool{}
	for _, cell := range parsedCells {
		if cell.Type != "seat" {
			continue
		}
		seatCount++
		if cell.Group == "" {
			t.Errorf("seat (%d, %d) without group", cell.X, cell.Y)
			continue
		}
		seatsPerGroup[cell.Group]++
		seatLabel := locations.SeatLabel(cell.Group, cell.Number)
		if seenSeatLabels[seatLabel] {
			t.Errorf("seat label %s duplicated", seatLabel)
		}
		seenSeatLabels[seatLabel] = true
	}
	for _, seatGroup := range parsedSeatGroups {
		if seatsPerGroup[seatGroup.Name] != 20 {
			t.Errorf("group %s has %d seats, want 20", seatGroup.Name, seatsPerGroup[seatGroup.Name])
		}
		for number := 1; number <= 20; number++ {
			if !seenSeatLabels[locations.SeatLabel(seatGroup.Name, number)] {
				t.Errorf("seat %s missing", locations.SeatLabel(seatGroup.Name, number))
			}
		}
	}
	if seatCount != 80 {
		t.Errorf("%d seats, want 80", seatCount)
	}
	if seatCount != sampleHallSeatCount {
		t.Errorf("sampleHallSeatCount (welcome news) is %d, counted %d", sampleHallSeatCount, seatCount)
	}
}

// TestSampleTeamPlan checks the sample team plan with the rules from
// internal/teamplan: windows and shift types valid, every shift in the window,
// every entry in an existing shift, team member, present in all
// touched blocks, no overlap and at most as many as people.
func TestSampleTeamPlan(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	start, end := sampleEventPeriod(time.Date(2026, 11, 1, 12, 0, 0, 0, berlin), berlin, 2)
	teamPlan := sampleTeamPlanFor(start, end)

	// 1. Window: Thursday 10:00 to Monday 12:00, valid as in the form
	plan := teamPlan.Plan
	windowStart, windowEnd := plan.PresenceStartsAt.In(berlin), plan.PresenceEndsAt.In(berlin)
	if windowStart.Weekday() != time.Thursday || windowStart.Hour() != 10 || windowEnd.Weekday() != time.Monday || windowEnd.Hour() != 12 {
		t.Errorf("window %s – %s", windowStart, windowEnd)
	}
	blockHours := plan.BlockHours
	if fieldErrors := (teamplan.PlanInput{StartsAt: &plan.PresenceStartsAt, EndsAt: &plan.PresenceEndsAt, BlockHours: &blockHours}).Validate(); len(fieldErrors) > 0 {
		t.Fatalf("window invalid: %v", fieldErrors)
	}
	blocks := plan.Blocks()

	// 2. Shift types valid, shifts in the window
	shiftsByTypeName := map[string][]teamplan.Shift{}
	for _, shiftType := range teamPlan.ShiftTypes {
		durationHours, capacity, count := shiftType.Duration.Hours(), shiftType.Capacity, shiftType.Count
		input := teamplan.ShiftTypeInput{Name: shiftType.Name, ShiftBatchInput: teamplan.ShiftBatchInput{
			DurationHours: &durationHours, Capacity: &capacity, StartsAt: &shiftType.StartsAt, Count: &count}}
		if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
			t.Errorf("shift type %s invalid: %v", shiftType.Name, fieldErrors)
		}
		if shiftType.FirstShiftCapacity != 0 && !teamplan.IsValidCapacity(&shiftType.FirstShiftCapacity) {
			t.Errorf("%s: head count of the first shift %d invalid", shiftType.Name, shiftType.FirstShiftCapacity)
		}
		for i, times := range shiftType.shiftTimes() {
			shiftCapacity := capacity
			if i == 0 && shiftType.FirstShiftCapacity != 0 {
				shiftCapacity = shiftType.FirstShiftCapacity
			}
			if times[0].Before(plan.PresenceStartsAt) || times[1].After(plan.PresenceEndsAt) {
				t.Errorf("%s: shift %s outside the window", shiftType.Name, times[0])
			}
			shiftsByTypeName[shiftType.Name] = append(shiftsByTypeName[shiftType.Name],
				teamplan.Shift{ShiftTypeID: int64(len(shiftsByTypeName)), TypeName: shiftType.Name, StartsAt: times[0], EndsAt: times[1], Capacity: shiftCapacity})
		}
	}
	if shiftsByTypeName["Theke"][0].Capacity != 3 || shiftsByTypeName["Theke"][1].Capacity != 2 {
		t.Errorf("bar: people in the first shifts %d, %d (want 3, 2)",
			shiftsByTypeName["Theke"][0].Capacity, shiftsByTypeName["Theke"][1].Capacity)
	}
	if len(shiftsByTypeName) != 3 || len(shiftsByTypeName["Aufbau"]) != 8 || len(shiftsByTypeName["Einlass"]) != 4 || len(shiftsByTypeName["Theke"]) != 11 {
		t.Errorf("shifts per type: setup %d, entrance %d, bar %d (want 8, 4, 11)",
			len(shiftsByTypeName["Aufbau"]), len(shiftsByTypeName["Einlass"]), len(shiftsByTypeName["Theke"]))
	}

	// 3. Attendance: all ten orga accounts (who are registered), each on the grid
	teamEmails := map[string]bool{}
	for _, attendee := range sampleEventAttendees() {
		if attendee.Status == attendance.StatusOrga {
			teamEmails[attendee.Email] = true
		}
	}
	if len(teamPlan.PresenceByEmail) != 10 {
		t.Errorf("%d accounts with attendance, want 10", len(teamPlan.PresenceByEmail))
	}
	presentBlockStartsByEmail := map[string]map[time.Time]bool{}
	for email, presence := range teamPlan.PresenceByEmail {
		if !teamEmails[email] {
			t.Errorf("%s has attendance but is not Orga", email)
		}
		presentBlockStartsByEmail[email] = map[time.Time]bool{}
		for _, blockStart := range teamPlan.presentBlockStarts(presence) {
			if !plan.IsBlockStart(blockStart) {
				t.Errorf("%s: %s is not a block start", email, blockStart)
			}
			presentBlockStartsByEmail[email][blockStart] = true
		}
	}

	// 4. Entries according to the rules of Store.Assign
	if len(teamPlan.ShiftAssignments) == 0 {
		t.Fatal("no shift entries")
	}
	occupancy := map[string]int{}
	shiftsByEmail := map[string][]teamplan.Shift{}
	for _, assignment := range teamPlan.ShiftAssignments {
		shiftsOfType := shiftsByTypeName[assignment.TypeName]
		if assignment.ShiftIndex >= len(shiftsOfType) {
			t.Errorf("%s: shift %d of %s does not exist", assignment.Email, assignment.ShiftIndex, assignment.TypeName)
			continue
		}
		shift := shiftsOfType[assignment.ShiftIndex]
		shiftKey := fmt.Sprintf("%s/%d", assignment.TypeName, assignment.ShiftIndex)
		occupancy[shiftKey]++
		if occupancy[shiftKey] > shift.Capacity {
			t.Errorf("%s: shift %s overbooked", assignment.Email, shiftKey)
		}
		if !teamEmails[assignment.Email] {
			t.Errorf("%s is not a team member", assignment.Email)
		}
		if !teamplan.IsCovered(presentBlockStartsByEmail[assignment.Email], blocks, shift) {
			t.Errorf("%s: not present in shift %s", assignment.Email, shiftKey)
		}
		for _, ownShift := range shiftsByEmail[assignment.Email] {
			if teamplan.Overlaps(ownShift, shift) {
				t.Errorf("%s: shift %s overlaps with an own shift", assignment.Email, shiftKey)
			}
		}
		shiftsByEmail[assignment.Email] = append(shiftsByEmail[assignment.Email], shift)
	}
}

// TestSampleTournaments checks the sample tournaments with the rules from
// internal/tournaments: templates and tournaments valid, start within the event, teams
// not too large, only eligible people (paid or orga; the event allows orga),
// nobody twice in a tournament and no token budget (10) exceeded.
func TestSampleTournaments(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	start, end := sampleEventPeriod(time.Date(2026, 11, 1, 12, 0, 0, 0, berlin), berlin, 2)
	setup := sampleTournamentSetupFor(start)
	const sampleMaxTournamentTokens = 10

	// 1. Templates: all versions valid, the last one counts for the version number
	teamSizes := map[string]map[int]int{}
	submissionMinutes := map[string]int{} // highscore: duration of submitting per template
	for _, template := range setup.Templates {
		for versionIndex, input := range template.Versions {
			if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
				t.Fatalf("template %s invalid: %v", input.Name, fieldErrors)
			}
			if teamSizes[input.Name] == nil {
				teamSizes[input.Name] = map[int]int{}
			}
			teamSizes[input.Name][versionIndex+1] = *input.TeamSize
			if input.SubmissionMinutes != nil {
				submissionMinutes[input.Name] = *input.SubmissionMinutes
			}
		}
	}
	if len(teamSizes["CS2 5on5"]) != 2 {
		t.Errorf("CS2 5on5 should have two versions, has %d", len(teamSizes["CS2 5on5"]))
	}
	formatsInUse := map[string]bool{}
	for _, template := range setup.Templates {
		formatsInUse[template.Versions[0].Format] = true
	}
	for _, format := range []string{competition.FormatSingleElimination, competition.FormatDoubleElimination,
		competition.FormatGroups, competition.FormatSwiss, competition.FormatHighscore} {
		if !formatsInUse[format] {
			t.Errorf("no sample template in mode %s", format)
		}
	}

	// 2. Tournaments and registrations
	statusByEmail := map[string]string{}
	for _, attendance := range sampleEventAttendees() {
		statusByEmail[attendance.Email] = attendance.Status
	}
	testPartyRules := attendance.Rules{CanOrgaJoinTournaments: true}
	tokensByEmail := map[string]int{}
	for _, sample := range setup.Tournaments {
		startsAt, maxTeams, tokenCost := sample.StartsAt, sample.MaxTeams, sample.TokenCost
		input := tournaments.TournamentInput{TemplateVersionID: 1, Name: sample.Name, StartsAt: &startsAt, MaxTeams: &maxTeams, TokenCost: &tokenCost}
		if fieldErrors := input.Validate(); len(fieldErrors) > 0 {
			t.Fatalf("tournament %s invalid: %v", sample.Name, fieldErrors)
		}
		if startsAt.Before(start) || startsAt.After(end) || startsAt.Weekday() != time.Saturday {
			t.Errorf("tournament %s does not start on Saturday in the event: %v", sample.Name, startsAt)
		}
		// Highscore: the end of submitting must also lie within the event
		if minutes := submissionMinutes[sample.TemplateName]; minutes > 0 && startsAt.Add(time.Duration(minutes)*time.Minute).After(end) {
			t.Errorf("tournament %s: submissions end after the event", sample.Name)
		}
		// Schedule: the breaks pass the same checks as the store applies
		for _, sampleBreak := range sample.Breaks {
			startsAt, endsAt := sampleBreak.StartsAt, sampleBreak.EndsAt
			breakInput := tournaments.BreakInput{Name: sampleBreak.Name, StartsAt: &startsAt, EndsAt: &endsAt}
			if fieldErrors := breakInput.Validate(tournaments.EventInfo{StartsAt: start, EndsAt: end}); len(fieldErrors) > 0 {
				t.Errorf("tournament %s: break %q invalid: %v", sample.Name, sampleBreak.Name, fieldErrors)
			}
		}
		teamSize, exists := teamSizes[sample.TemplateName][sample.TemplateVersion]
		if !exists {
			t.Fatalf("tournament %s: template %s version %d missing", sample.Name, sample.TemplateName, sample.TemplateVersion)
		}
		teamCount, entered := 0, map[string]bool{}
		for _, team := range sample.Teams {
			if teamSize == 1 {
				teamCount += len(team.Members)
			} else {
				teamCount++
				if team.Name == "" || len(team.Members) > teamSize {
					t.Errorf("tournament %s: team %q without name or too large", sample.Name, team.Name)
				}
			}
			for _, email := range team.Members {
				if !testPartyRules.CanPlay(statusByEmail[email]) {
					t.Errorf("tournament %s: %s is not eligible (status %q)", sample.Name, email, statusByEmail[email])
				}
				if entered[email] {
					t.Errorf("tournament %s: %s entered twice", sample.Name, email)
				}
				entered[email] = true
				tokensByEmail[email] += sample.TokenCost
			}
		}
		if teamCount > sample.MaxTeams {
			t.Errorf("tournament %s: %d teams, allowed %d", sample.Name, teamCount, sample.MaxTeams)
		}
	}
	for email, tokens := range tokensByEmail {
		if tokens > sampleMaxTournamentTokens {
			t.Errorf("%s spends %d tokens, allowed are %d", email, tokens, sampleMaxTournamentTokens)
		}
	}
}

// TestSampleSponsors checks the sample sponsors: three levels, four valid
// sponsors with a known level, exactly one without level and exactly one inactive.
func TestSampleSponsors(t *testing.T) {
	if len(sampleSponsorLevels) != 3 {
		t.Errorf("%d levels, want 3", len(sampleSponsorLevels))
	}
	levelNames := map[string]bool{}
	for _, level := range sampleSponsorLevels {
		position := level.Position
		if fieldErrors := (sponsors.LevelInput{Name: level.Name, Position: &position}).Validate(); len(fieldErrors) > 0 {
			t.Errorf("level %s invalid: %v", level.Name, fieldErrors)
		}
		levelNames[level.Name] = true
	}
	samples := sampleSponsors()
	if len(samples) != 4 {
		t.Errorf("%d sponsors, want 4", len(samples))
	}
	withoutLevel, inactive := 0, 0
	for _, sample := range samples {
		if fieldErrors := sample.Validate(); len(fieldErrors) > 0 {
			t.Errorf("%s invalid: %v", sample.Name, fieldErrors)
		}
		switch {
		case sample.LevelName == "":
			withoutLevel++
		case !levelNames[sample.LevelName]:
			t.Errorf("%s: unknown level %q", sample.Name, sample.LevelName)
		}
		if !sample.IsActive {
			inactive++
		}
	}
	if withoutLevel != 1 || inactive != 1 {
		t.Errorf("without level %d, inactive %d – want 1 each", withoutLevel, inactive)
	}
}

// TestRealmFileMatchesSampleData keeps deploy/keycloak/realm-dev.json and the sample data
// constants in sync.
func TestRealmFileMatchesSampleData(t *testing.T) {
	content, err := os.ReadFile("../../deploy/keycloak/realm-dev.json")
	if err != nil {
		t.Fatal(err)
	}
	var realm struct {
		Clients []struct {
			ClientID string `json:"clientId"`
			Secret   string `json:"secret"`
		} `json:"clients"`
		// Must stay absent: a realm import that lists client scopes creates only those, so
		// Keycloak's built-in scopes (profile, email …) would be missing and every login with
		// "openid email profile" – Respawn's included – fails with invalid_scope.
		ClientScopes                []json.RawMessage `json:"clientScopes"`
		DefaultOptionalClientScopes []string          `json:"defaultOptionalClientScopes"`
		DefaultDefaultClientScopes  []string          `json:"defaultDefaultClientScopes"`
		Users                       []struct {
			ID             string              `json:"id"`
			Email          string              `json:"email"`
			EmailVerified  bool                `json:"emailVerified"`
			ServiceAccount string              `json:"serviceAccountClientId"`
			ClientRoles    map[string][]string `json:"clientRoles"`
		} `json:"users"`
	}
	if err := json.Unmarshal(content, &realm); err != nil {
		t.Fatal(err)
	}

	// Client id and secret
	if len(realm.Clients) != 1 || realm.Clients[0].ClientID != SampleKeycloakClientID || realm.Clients[0].Secret != SampleKeycloakClientSecret {
		t.Errorf("client in realm file does not match the sample constants: %+v", realm.Clients)
	}

	// The realm keeps Keycloak's built-in client scopes (see the comment on ClientScopes)
	if len(realm.ClientScopes) > 0 || len(realm.DefaultOptionalClientScopes) > 0 || len(realm.DefaultDefaultClientScopes) > 0 {
		t.Error("realm file must not define client scopes: the import would drop Keycloak's built-in scopes")
	}

	// Users by e-mail address
	type realmUser struct {
		id       string
		verified bool
	}
	usersByEmail := map[string]realmUser{}
	for _, user := range realm.Users {
		usersByEmail[user.Email] = realmUser{user.ID, user.EmailVerified}
		if user.ServiceAccount == SampleKeycloakClientID {
			for _, role := range []string{"view-users", "query-users", "manage-users"} {
				if !slices.Contains(user.ClientRoles["realm-management"], role) {
					t.Errorf("service account lacks realm-management role %s", role)
				}
			}
		}
	}
	for _, linked := range linkedOrgaMembers {
		user, exists := usersByEmail[linked.Email]
		if !exists || user.id != linked.Subject || !user.verified {
			t.Errorf("linked orga account %s missing or different in realm file: %+v", linked.Email, user)
		}
	}
	for _, mailbox := range keycloakOnlyMailboxes {
		if _, exists := usersByEmail[sampleEmail(mailbox)]; !exists {
			t.Errorf("%s missing in realm file", mailbox)
		}
	}
	serviceAccountFound := false
	for _, user := range realm.Users {
		serviceAccountFound = serviceAccountFound || user.ServiceAccount == SampleKeycloakClientID
	}
	if !serviceAccountFound {
		t.Error("service account user missing in realm file")
	}
}

// TestSampleTickets checks the sample tickets: valid inputs, start categories of migration
// 0016_support, authors among teilnehmer01 … 05, valid answers, and the closed ticket has an
// assignee who closes it.
func TestSampleTickets(t *testing.T) {
	startCategories := map[string]bool{"Technik & Netzwerk": true, "Anmeldung & Bezahlung": true, "Turniere": true, "Sonstiges": true}
	accountEmails := map[string]bool{}
	for _, account := range sampleAccounts() {
		accountEmails[account.Email] = true
	}
	closedCount, noteCount := 0, 0
	for _, sample := range sampleTickets() {
		input := support.TicketInput{Subject: sample.Subject, Body: sample.Body}
		input.Normalize()
		if fieldErrors := input.Validate(false); len(fieldErrors) > 0 {
			t.Errorf("%s invalid: %v", sample.Subject, fieldErrors)
		}
		if !startCategories[sample.CategoryName] {
			t.Errorf("%s: unknown category %q", sample.Subject, sample.CategoryName)
		}
		for _, mailbox := range []string{sample.AuthorMailbox, sample.AssigneeMailbox} {
			if mailbox != "" && !accountEmails[sampleEmail(mailbox)] {
				t.Errorf("%s: unknown account %q", sample.Subject, mailbox)
			}
		}
		for _, post := range sample.Posts {
			if fieldErrors := (support.PostInput{Body: post.Body}).Validate(); len(fieldErrors) > 0 {
				t.Errorf("%s: post invalid: %v", sample.Subject, fieldErrors)
			}
			if post.Kind == support.PostInternalNote {
				noteCount++
			}
		}
		if sample.IsClosed {
			closedCount++
			if sample.AssigneeMailbox == "" {
				t.Errorf("%s: closed without assignee", sample.Subject)
			}
		}
	}
	if closedCount != 1 || noteCount < 1 {
		t.Errorf("closed %d, internal notes %d – want 1 closed and at least one note", closedCount, noteCount)
	}
}

// TestSampleSeats checks that every sample seat exists in the hall plan, no seat and nobody is
// used twice, and only accounts sit there that may hold a seat (paid or orga at the test party).
func TestSampleSeats(t *testing.T) {
	hallCells := buildSampleHallCells()
	statusByEmail := map[string]string{}
	for _, attendance := range sampleEventAttendees() {
		statusByEmail[attendance.Email] = attendance.Status
	}
	isSeatTaken, isPersonSeated := map[string]bool{}, map[string]bool{}
	for _, sample := range sampleSeatsOfTestParty() {
		label := sample.Seat.Label()
		if !locations.HasSeat(hallCells, sample.Seat.Group, sample.Seat.Number) {
			t.Errorf("%s: not in the hall plan", label)
		}
		if cell, _ := locations.FindSeat(hallCells, sample.Seat.Group, sample.Seat.Number); cell.Blocked {
			t.Errorf("%s: sample participant sits on a seat the plan blocks", label)
		}
		if isSeatTaken[label] || isPersonSeated[sample.Email] {
			t.Errorf("%s / %s used twice", label, sample.Email)
		}
		isSeatTaken[label], isPersonSeated[sample.Email] = true, true
		if !(attendance.Rules{}).CanHoldSeat(statusByEmail[sample.Email]) {
			t.Errorf("%s may not hold a seat (status %q)", sample.Email, statusByEmail[sample.Email])
		}
	}
}

// TestSampleCheckIns checks that only accounts are checked in that the desk would let in
// (paid or orga at the test party) and that one card belongs to somebody who is not registered.
func TestSampleCheckIns(t *testing.T) {
	statusByEmail := map[string]string{}
	for _, attendance := range sampleEventAttendees() {
		statusByEmail[attendance.Email] = attendance.Status
	}
	for _, mailbox := range sampleCheckedInMailboxes() {
		status := statusByEmail[sampleEmail(mailbox)]
		if status != attendance.StatusPaid && status != attendance.StatusOrga {
			t.Errorf("%s is checked in with status %q", mailbox, status)
		}
	}
	accountEmails := map[string]bool{}
	for _, account := range sampleAccounts() {
		accountEmails[account.Email] = true
	}
	hasUnregisteredCard := false
	for email := range sampleLANCards() {
		if !accountEmails[email] {
			t.Errorf("card for unknown account %s", email)
		}
		if _, isRegistered := statusByEmail[email]; !isRegistered {
			hasUnregisteredCard = true
		}
	}
	if !hasUnregisteredCard {
		t.Error("no card of an unregistered account")
	}
}
