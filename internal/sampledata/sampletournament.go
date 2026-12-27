// Sample tournaments of the test party: tournament templates in all five modes
// ("Rocket League 1on1", "CS2 5on5" with two versions, "Trackmania Double
// Elimination", "FIFA Gruppen", "Schach Schweizer System", "Trackmania Zeitjagd") and one tournament
// on Saturday with first registrations. The content is built in sampleTournamentSetupFor (without
// database, so that the test can check rules and token budget);
// createSampleTournaments stores it via the store – with the same
// checks as in the interface (eligibility, tokens, team size).

package sampledata

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/tournaments"
	"respawn/internal/tournaments/competition"
)

// sampleTemplate is a sample template; each entry in Versions is
// saved one after another (the first creates the template, the others
// create version 2, 3 …).
type sampleTemplate struct {
	Versions []tournaments.TemplateInput
}

// sampleTeam is a team of a sample tournament: captain first. For
// team size 1 the name is empty and each entry in Members is its own player.
type sampleTeam struct {
	Name    string
	Members []string // email addresses
}

// sampleTournament is a sample tournament. TemplateName and
// TemplateVersion (1, 2, …) determine the template version used.
type sampleTournament struct {
	TemplateName    string
	TemplateVersion int
	Name            string
	StartsAt        time.Time
	MaxTeams        int
	TokenCost       int
	Teams           []sampleTeam
	// ChangeoverMinutes and Breaks are the schedule of the tournament (0 / none = as before)
	ChangeoverMinutes int
	Breaks            []sampleBreak
}

// sampleBreak is a break in the schedule of a sample tournament.
type sampleBreak struct {
	Name             string
	StartsAt, EndsAt time.Time
}

// sampleTournamentSetup is the complete tournament content of the test party.
type sampleTournamentSetup struct {
	Templates   []sampleTemplate
	Tournaments []sampleTournament
}

// Rules of the sample templates (Markdown).
const (
	sampleRocketLeagueRules = "Jeder gegen jeden im K.-o.-System: **Best of 3**, 5 Minuten pro Spiel. " +
		"Der Sieger meldet das Ergebnis."
	sampleCounterStrikeRules = "## Ablauf\n\n" +
		"- Best of 1, Map-Veto der Kapitäne\n" +
		"- MR12, Verlängerung MR3\n" +
		"- Pause nur zwischen den Halbzeiten\n\n" +
		"## Fair Play\n\n" +
		"- Keine Cheats, keine Skripte\n" +
		"- Der Kapitän meldet das Ergebnis"
	sampleTrackmaniaRules = "## Ablauf\n\n" +
		"- Double Elimination: wer zweimal verliert, scheidet aus\n" +
		"- Pro Spiel drei Strecken, die schnellere Zeit gewinnt die Strecke\n\n" +
		"Der Sieger meldet das Ergebnis."
	sampleFifaRules = "## Gruppenphase\n\n" +
		"- Gruppen à 4, jeder gegen jeden, ein Spiel à 2 × 5 Minuten\n" +
		"- Unentschieden zählen, die besten 2 jeder Gruppe kommen weiter\n\n" +
		"## K.-o.-Runde\n\n" +
		"- Bei Gleichstand Verlängerung, dann Elfmeterschießen"
	sampleChessRules = "## Ablauf\n\n" +
		"- Schweizer System, Bedenkzeit **10 + 5**, Remis ist erlaubt\n" +
		"- Die besten 4 nach Punkten und Buchholz spielen im K.-o. weiter\n" +
		"- Im K.-o. entscheidet bei Remis eine Blitzpartie"
	sampleTimeAttackRules = "## Ablauf\n\n" +
		"- Zwei Stunden Zeitjagd auf der Turnierstrecke, beliebig viele Versuche\n" +
		"- Zeit mit Screenshot einreichen, die Orga bestätigt\n" +
		"- Es zählt die schnellste bestätigte Runde"
)

// sampleTournamentSetupFor builds templates and tournaments for a test party that
// starts on Friday eventStart at 18:00:
//   - "Rocket League Cup" (RL 1on1 v1, Saturday 14:00, 16 teams, 2 tokens) with
//     teilnehmer01 … teilnehmer06
//   - "CS2 Clanwar" (CS2 5on5 v2, Saturday 18:00, 8 teams, 3 tokens) with
//     "Pixelpiraten" (captain teilnehmer01, 4 of 5) and "Respawn Crew"
//     (captain orga01, 5 of 5 – needs the orga permission of the event)
//   - "Trackmania Cup" (Double Elimination, Saturday 11:00, 8 teams, 1 token)
//     with teilnehmer05 … teilnehmer08, orga06 and orga07
//   - "FIFA Turnier" (groups of 4, the best 2 advance, Saturday 16:00,
//     12 teams, 1 token) with teilnehmer01, 02, 07, 08 and orga08 … orga10
//   - "Schach Open" (Swiss system, rounds automatic, then top 4 in knockout,
//     Saturday 20:00, 16 teams, 1 token) with teilnehmer03 … teilnehmer06,
//     orga01 and orga02
//   - "Trackmania Zeitjagd" (highscore on time, Saturday 13:00 to 15:00,
//     16 players, 1 token) with teilnehmer07, teilnehmer08, orga03, orga06 and
//     orga07 – all accounts that have spent little so far
//
// Only paid accounts (teilnehmer01 … 08) and orga; for nobody does it get more
// expensive than 6 of 10 tokens.
func sampleTournamentSetupFor(eventStart time.Time) sampleTournamentSetup {
	// 1. Templates; CS2 gets a second version with a shorter round time
	rocketLeagueSize, rocketLeagueMinutes := 1, 20
	counterStrikeSize, counterStrikeMinutes, counterStrikeMinutesV2 := 5, 60, 50
	setup := sampleTournamentSetup{Templates: []sampleTemplate{
		{Versions: []tournaments.TemplateInput{{Name: "Rocket League 1on1", Rules: sampleRocketLeagueRules,
			TeamSize: &rocketLeagueSize, RoundMinutes: &rocketLeagueMinutes, Format: competition.FormatSingleElimination, IsThirdPlaceBeforeFinal: true}}},
		{Versions: []tournaments.TemplateInput{
			{Name: "CS2 5on5", Rules: sampleCounterStrikeRules, TeamSize: &counterStrikeSize, RoundMinutes: &counterStrikeMinutes,
				Format: competition.FormatSingleElimination},
			{Name: "CS2 5on5", Rules: sampleCounterStrikeRules, TeamSize: &counterStrikeSize, RoundMinutes: &counterStrikeMinutesV2,
				Format: competition.FormatSingleElimination},
		}},
	}}
	oneOnOne, trackmaniaMinutes, fifaMinutes, chessMinutes, timeAttackMinutes := 1, 15, 15, 30, 120
	groupSize, advancingPerGroup, automaticSwissRounds, chessPlayoffTeams := 4, 2, 0, 4
	setup.Templates = append(setup.Templates,
		sampleTemplate{Versions: []tournaments.TemplateInput{{Name: "Trackmania Double Elimination", Rules: sampleTrackmaniaRules,
			TeamSize: &oneOnOne, RoundMinutes: &trackmaniaMinutes, Format: competition.FormatDoubleElimination}}},
		sampleTemplate{Versions: []tournaments.TemplateInput{{Name: "FIFA Gruppen", Rules: sampleFifaRules,
			TeamSize: &oneOnOne, RoundMinutes: &fifaMinutes, Format: competition.FormatGroups, AllowsDraws: true,
			GroupSize: &groupSize, AdvancingPerGroup: &advancingPerGroup}}},
		sampleTemplate{Versions: []tournaments.TemplateInput{{Name: "Schach Schweizer System", Rules: sampleChessRules,
			TeamSize: &oneOnOne, RoundMinutes: &chessMinutes, Format: competition.FormatSwiss, AllowsDraws: true,
			SwissRoundCount: &automaticSwissRounds, PlayoffTeamCount: &chessPlayoffTeams}}},
		sampleTemplate{Versions: []tournaments.TemplateInput{{Name: "Trackmania Zeitjagd", Rules: sampleTimeAttackRules,
			// Round time does not count for highscore, but is a required field of the template
			TeamSize: &oneOnOne, RoundMinutes: &timeAttackMinutes, Format: competition.FormatHighscore, ScoreKind: competition.ScoreKindTime,
			SubmissionMinutes: &timeAttackMinutes}}},
	)

	// 2. Rocket League Cup: six single players
	var rocketLeaguePlayers []sampleTeam
	for i := range 6 {
		rocketLeaguePlayers = append(rocketLeaguePlayers, sampleTeam{Members: []string{sampleEmail(fmt.Sprintf("teilnehmer%02d", i+1))}})
	}

	// 3. CS2 Clanwar: one open team and one complete orga team
	var pixelPirates, respawnCrew []string
	for i := range 4 {
		pixelPirates = append(pixelPirates, sampleEmail(fmt.Sprintf("teilnehmer%02d", i+1)))
	}
	for i := range 5 {
		respawnCrew = append(respawnCrew, sampleEmail(fmt.Sprintf("orga%02d", i+1)))
	}
	saturday := eventStart.AddDate(0, 0, 1)
	saturdayAt := func(hour int) time.Time {
		return time.Date(saturday.Year(), saturday.Month(), saturday.Day(), hour, 0, 0, 0, eventStart.Location())
	}
	setup.Tournaments = []sampleTournament{
		{TemplateName: "Rocket League 1on1", TemplateVersion: 1, Name: "Rocket League Cup", StartsAt: saturdayAt(14),
			MaxTeams: 16, TokenCost: 2, Teams: rocketLeaguePlayers, ChangeoverMinutes: 10,
			Breaks: []sampleBreak{{Name: "Abendessen", StartsAt: saturdayAt(18), EndsAt: saturdayAt(19)}}},
		{TemplateName: "CS2 5on5", TemplateVersion: 2, Name: "CS2 Clanwar", StartsAt: saturdayAt(18),
			MaxTeams: 8, TokenCost: 3, Teams: []sampleTeam{
				{Name: "Pixelpiraten", Members: pixelPirates},
				{Name: "Respawn Crew", Members: respawnCrew},
			}},
		{TemplateName: "Trackmania Double Elimination", TemplateVersion: 1, Name: "Trackmania Cup", StartsAt: saturdayAt(11),
			MaxTeams: 8, TokenCost: 1, Teams: samplePlayers("teilnehmer05", "teilnehmer06", "teilnehmer07", "teilnehmer08", "orga06", "orga07")},
		{TemplateName: "FIFA Gruppen", TemplateVersion: 1, Name: "FIFA Turnier", StartsAt: saturdayAt(16),
			MaxTeams: 12, TokenCost: 1, Teams: samplePlayers("teilnehmer01", "teilnehmer02", "teilnehmer07", "teilnehmer08", "orga08", "orga09", "orga10")},
		{TemplateName: "Schach Schweizer System", TemplateVersion: 1, Name: "Schach Open", StartsAt: saturdayAt(20),
			MaxTeams: 16, TokenCost: 1, Teams: samplePlayers("teilnehmer03", "teilnehmer04", "teilnehmer05", "teilnehmer06", "orga01", "orga02")},
		{TemplateName: "Trackmania Zeitjagd", TemplateVersion: 1, Name: "Trackmania Zeitjagd", StartsAt: saturdayAt(13),
			MaxTeams: 16, TokenCost: 1, Teams: samplePlayers("teilnehmer07", "teilnehmer08", "orga03", "orga06", "orga07")},
	}
	return setup
}

// samplePlayers returns, for a tournament with team size 1, the single players for
// the mailbox names (e.g. "teilnehmer05") – a team without a name.
func samplePlayers(mailboxes ...string) []sampleTeam {
	var playerEmails []string
	for _, mailbox := range mailboxes {
		playerEmails = append(playerEmails, sampleEmail(mailbox))
	}
	return []sampleTeam{{Members: playerEmails}}
}

// createSampleTournaments saves templates and tournaments of the test party via
// the store. The accounts must already be registered (paid or orga) and
// the event must allow orga to take part; adminID counts as author of the templates.
func createSampleTournaments(ctx context.Context, db *pgxpool.Pool, eventID int64, eventStart time.Time,
	userIDsByEmail map[string]int64, adminID int64, log *slog.Logger) error {
	tournamentService := tournaments.NewService(db, log)
	setup := sampleTournamentSetupFor(eventStart)

	// 1. Templates with all versions; remember version IDs by name and number
	versionIDs := map[string]map[int]int64{}
	for _, template := range setup.Templates {
		templateID, err := tournamentService.CreateTemplate(ctx, template.Versions[0], adminID)
		if err != nil {
			return fmt.Errorf("beispiel-turniervorlage %s: %w", template.Versions[0].Name, err)
		}
		for _, input := range template.Versions[1:] {
			saved, err := tournamentService.GetTemplate(ctx, templateID)
			if err != nil {
				return err
			}
			if _, err := tournamentService.SaveTemplateVersion(ctx, templateID, saved.Latest.CreatedAt, input, adminID); err != nil {
				return fmt.Errorf("beispiel-turniervorlage %s: %w", input.Name, err)
			}
		}
		savedTemplate, err := tournamentService.GetTemplate(ctx, templateID)
		if err != nil {
			return err
		}
		templateName := template.Versions[0].Name
		versionIDs[templateName] = map[int]int64{}
		for _, version := range savedTemplate.Versions {
			versionIDs[templateName][version.Version] = version.ID
		}
	}

	// 2. Tournaments with registrations: size 1 via Register, otherwise captain founds, rest join
	for _, sample := range setup.Tournaments {
		startsAt, maxTeams, tokenCost := sample.StartsAt, sample.MaxTeams, sample.TokenCost
		tournamentID, err := tournamentService.CreateTournament(ctx, eventID, tournaments.TournamentInput{
			TemplateVersionID: versionIDs[sample.TemplateName][sample.TemplateVersion], Name: sample.Name,
			StartsAt: &startsAt, MaxTeams: &maxTeams, TokenCost: &tokenCost})
		if err != nil {
			return fmt.Errorf("beispiel-turnier %s: %w", sample.Name, err)
		}
		if err := saveSampleSchedule(ctx, tournamentService, tournamentID, sample, adminID); err != nil {
			return fmt.Errorf("beispiel-turnier %s: %w", sample.Name, err)
		}
		for _, team := range sample.Teams {
			if err := createSampleTournamentTeam(ctx, tournamentService, tournamentID, team, userIDsByEmail); err != nil {
				return fmt.Errorf("beispiel-turnier %s: %w", sample.Name, err)
			}
		}
	}
	return nil
}

// saveSampleSchedule gives a sample tournament its changeover time and breaks (nothing to
// do for tournaments without them).
func saveSampleSchedule(ctx context.Context, tournamentService *tournaments.Service, tournamentID int64, sample sampleTournament,
	adminID int64) error {
	if sample.ChangeoverMinutes > 0 {
		changeoverMinutes := sample.ChangeoverMinutes
		input := tournaments.ScheduleSettingsInput{ChangeoverMinutes: &changeoverMinutes}
		if err := tournamentService.SaveScheduleSettings(ctx, tournamentID, input, adminID); err != nil {
			return err
		}
	}
	for _, sampleBreak := range sample.Breaks {
		startsAt, endsAt := sampleBreak.StartsAt, sampleBreak.EndsAt
		input := tournaments.BreakInput{Name: sampleBreak.Name, StartsAt: &startsAt, EndsAt: &endsAt}
		if err := tournamentService.AddBreak(ctx, tournamentID, input, adminID); err != nil {
			return err
		}
	}
	return nil
}

// createSampleTournamentTeam enters a sample team: without names each
// entry as a single player (Register), otherwise the captain founds the team
// and the others join.
func createSampleTournamentTeam(ctx context.Context, tournamentService *tournaments.Service, tournamentID int64,
	team sampleTeam, userIDsByEmail map[string]int64) error {
	if team.Name == "" {
		for _, email := range team.Members {
			if err := tournamentService.Register(ctx, tournamentID, userIDsByEmail[email]); err != nil {
				return fmt.Errorf("anmelden %s: %w", email, err)
			}
		}
		return nil
	}
	// The others join with the team password that FoundTeam generated
	teamID, joinPassword, err := tournamentService.FoundTeam(ctx, tournamentID, userIDsByEmail[team.Members[0]], team.Name)
	if err != nil {
		return fmt.Errorf("creating team %s: %w", team.Name, err)
	}
	for _, email := range team.Members[1:] {
		if err := tournamentService.JoinTeam(ctx, tournamentID, teamID, userIDsByEmail[email], joinPassword); err != nil {
			return fmt.Errorf("team %s beitreten %s: %w", team.Name, email, err)
		}
	}
	return nil
}
