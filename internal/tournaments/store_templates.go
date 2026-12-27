// Database access for tournament templates and their versions (Store in store.go).

package tournaments

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// ---------- Templates ----------

// versionColumns are the columns of a TemplateVersion (alias v, author via u). They leave out the rules.
const versionColumns = `v.id, v.template_id, v.version, v.name, v.format, v.allows_draws, v.is_third_place_before_final,
	v.group_size, v.advancing_per_group, v.swiss_round_count, v.playoff_team_count, v.score_kind,
	v.submission_minutes, v.team_size, v.round_minutes, v.created_at, COALESCE(u.nickname, '')`

// versionFrom is the FROM for versionColumns.
const versionFrom = ` FROM tournament_template_versions v LEFT JOIN users u ON u.id = v.created_by `

// versionTargets returns the scan targets for versionColumns.
func versionTargets(version *TemplateVersion) []any {
	return []any{&version.ID, &version.TemplateID, &version.Version, &version.Name,
		&version.Format, &version.AllowsDraws, &version.IsThirdPlaceBeforeFinal, &version.GroupSize, &version.AdvancingPerGroup, &version.SwissRoundCount,
		&version.PlayoffTeamCount, &version.ScoreKind, &version.SubmissionMinutes, &version.TeamSize, &version.RoundMinutes, &version.CreatedAt, &version.CreatedByNickname}
}

// versionSQL selects a TemplateVersion (read it with scanVersion), versionWithRulesSQL a VersionWithRules
// (scanVersionWithRules); the caller appends the condition.
const (
	versionSQL          = `SELECT ` + versionColumns + versionFrom
	versionWithRulesSQL = `SELECT ` + versionColumns + `, v.rules` + versionFrom
)

// latestOfTemplate is the condition for the latest version of the template $1.
const latestOfTemplate = `WHERE v.template_id = $1 ORDER BY v.version DESC LIMIT 1`

// latestVersionCondition selects only the latest version of each template.
const latestVersionCondition = ` v.version = (SELECT max(version) FROM tournament_template_versions
	WHERE template_id = v.template_id) `

// ListTemplates returns all templates alphabetically (name of the latest version)
// with the number of versions and tournaments.
func (s *Store) ListTemplates(ctx context.Context) ([]Template, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+versionColumns+`,
			(SELECT count(*) FROM tournament_template_versions WHERE template_id = v.template_id),
			(SELECT count(*) FROM tournaments t JOIN tournament_template_versions tv ON tv.id = t.template_version_id
			 WHERE tv.template_id = v.template_id)`+versionFrom+`
		WHERE`+latestVersionCondition+`ORDER BY lower(v.name), v.template_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var templates []Template
	for rows.Next() {
		var template Template
		targets := append(versionTargets(&template.Latest), &template.VersionCount, &template.TournamentCount)
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		template.ID = template.Latest.TemplateID
		templates = append(templates, template)
	}
	return templates, rows.Err()
}

// GetTemplate returns a template with the rules of its latest version and the list of all versions;
// ErrTemplateNotFound if it does not exist.
func (s *Store) GetTemplate(ctx context.Context, templateID int64) (TemplateDetails, error) {
	latest, err := getLatestVersion(ctx, s.db, templateID)
	if err != nil {
		return TemplateDetails{}, err
	}
	rows, err := s.db.Query(ctx, `SELECT v.id, v.template_id, v.version, v.created_at, COALESCE(u.nickname, '') AS created_by_nickname`+versionFrom+`
		WHERE v.template_id = $1 ORDER BY v.version DESC`, templateID)
	if err != nil {
		return TemplateDetails{}, err
	}
	versions, err := pgx.CollectRows(rows, pgx.RowToStructByName[VersionSummary])
	if err != nil {
		return TemplateDetails{}, err
	}
	template := TemplateDetails{Latest: latest, Versions: versions,
		Template: Template{ID: templateID, Latest: latest.TemplateVersion, VersionCount: len(versions)}}
	err = s.db.QueryRow(ctx, `
		SELECT count(*) FROM tournaments t JOIN tournament_template_versions v ON v.id = t.template_version_id
		WHERE v.template_id = $1`, templateID).Scan(&template.TournamentCount)
	return template, err
}

// GetTemplateVersion returns a version; ErrTemplateVersionNotFound if it does not exist.
func (s *Store) GetTemplateVersion(ctx context.Context, versionID int64) (TemplateVersion, error) {
	return getTemplateVersion(ctx, s.db, versionID)
}

// getTemplateVersion reads a version inside or outside a transaction.
func getTemplateVersion(ctx context.Context, connection database.Querier, versionID int64) (TemplateVersion, error) {
	return scanVersion(connection.QueryRow(ctx, versionSQL+`WHERE v.id = $1`, versionID), ErrTemplateVersionNotFound)
}

// GetRules returns only the rules of a version; ErrTemplateVersionNotFound if it does not exist.
func (s *Store) GetRules(ctx context.Context, versionID int64) (string, error) {
	var rules string
	err := s.db.QueryRow(ctx, `SELECT rules FROM tournament_template_versions WHERE id = $1`, versionID).Scan(&rules)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrTemplateVersionNotFound
	}
	return rules, err
}

// GetVersionOfTemplate returns the version of a template with the number, with its rules; ErrTemplateVersionNotFound.
func (s *Store) GetVersionOfTemplate(ctx context.Context, templateID int64, versionNumber int32) (VersionWithRules, error) {
	return scanVersionWithRules(s.db.QueryRow(ctx, versionWithRulesSQL+`WHERE v.template_id = $1 AND v.version = $2`,
		templateID, versionNumber), ErrTemplateVersionNotFound)
}

// scanVersion reads the one row of versionSQL; notFound if there is none.
func scanVersion(row pgx.Row, notFound error) (TemplateVersion, error) {
	var version TemplateVersion
	err := scanVersionRow(row, notFound, versionTargets(&version))
	return version, err
}

// scanVersionWithRules reads the one row of versionWithRulesSQL; notFound if there is none.
func scanVersionWithRules(row pgx.Row, notFound error) (VersionWithRules, error) {
	var version VersionWithRules
	err := scanVersionRow(row, notFound, append(versionTargets(&version.TemplateVersion), &version.Rules))
	return version, err
}

// scanVersionRow reads one row into targets; notFound if there is none.
func scanVersionRow(row pgx.Row, notFound error, targets []any) error {
	err := row.Scan(targets...)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound
	}
	return err
}

// getLatestVersion reads the latest version of a template with its rules; ErrTemplateNotFound if the template does not
// exist.
func getLatestVersion(ctx context.Context, connection database.Querier, templateID int64) (VersionWithRules, error) {
	return scanVersionWithRules(connection.QueryRow(ctx, versionWithRulesSQL+latestOfTemplate, templateID), ErrTemplateNotFound)
}

// FindNewerVersion returns the latest version of the template of used if it is newer than used, otherwise nil.
func (s *Store) FindNewerVersion(ctx context.Context, used TemplateVersion) (*NewerVersion, error) {
	rows, err := s.db.Query(ctx, `SELECT version, team_size FROM tournament_template_versions
		WHERE template_id = $1 AND version > $2 ORDER BY version DESC LIMIT 1`, used.TemplateID, used.Version)
	if err != nil {
		return nil, err
	}
	newer, err := pgx.CollectOneRow(rows, pgx.RowToAddrOfStructByName[NewerVersion])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return newer, err
}

// ListRulesWithImagesInTx returns the rules of all versions of a template that can show an image of the media library.
func (s *Store) ListRulesWithImagesInTx(ctx context.Context, tx pgx.Tx, templateID int64) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT rules FROM tournament_template_versions
		WHERE template_id = $1 AND strpos(rules, '/media/') > 0`, templateID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ListLatestVersions returns the latest version of each template alphabetically (selection in the tournament form).
func (s *Store) ListLatestVersions(ctx context.Context) ([]TemplateVersion, error) {
	return collectVersions(s.db.Query(ctx, versionSQL+`
		WHERE`+latestVersionCondition+`ORDER BY lower(v.name), v.template_id`))
}

// collectVersions reads rows with versionColumns (pass the result of Query directly).
func collectVersions(rows pgx.Rows, err error) ([]TemplateVersion, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var versions []TemplateVersion
	for rows.Next() {
		var version TemplateVersion
		if err := rows.Scan(versionTargets(&version)...); err != nil {
			return nil, err
		}
		versions = append(versions, version)
	}
	return versions, rows.Err()
}

// lockTemplateNames locks the check "Name eindeutig" until the end of the
// transaction. An index cannot secure it (it applies only to the latest
// version), so a table lock serializes concurrent saves.
func lockTemplateNames(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `LOCK TABLE tournament_templates IN SHARE ROW EXCLUSIVE MODE`)
	return err
}

// isTemplateNameTaken reports whether another template than exceptTemplateID
// (0 = none) has that name in its latest version (case-insensitive).
func isTemplateNameTaken(ctx context.Context, tx pgx.Tx, name string, exceptTemplateID int64) (bool, error) {
	var isTaken bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tournament_template_versions v
		WHERE`+latestVersionCondition+`AND lower(v.name) = lower($1) AND v.template_id <> $2)`,
		name, exceptTemplateID).Scan(&isTaken)
	return isTaken, err
}

// insertVersion creates a version with number versionNumber (input checked)
// – with mode and mode parameters from input.FormatSettings().
func insertVersion(ctx context.Context, tx pgx.Tx, templateID int64, versionNumber int, input TemplateInput, userID int64) error {
	settings := input.FormatSettings()
	_, err := tx.Exec(ctx, `
		INSERT INTO tournament_template_versions (template_id, version, name, rules, team_size, round_minutes, created_by,
			format, allows_draws, is_third_place_before_final, group_size, advancing_per_group, swiss_round_count, playoff_team_count,
			score_kind, submission_minutes)
		VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, 0), $8, $9, $10, $11, $12, $13, $14, $15, $16)`,
		templateID, versionNumber, input.Name, input.Rules, *input.TeamSize, *input.RoundMinutes, userID,
		settings.Format, settings.AllowsDraws, settings.IsThirdPlaceBeforeFinal, settings.GroupSize, settings.AdvancingPerGroup,
		settings.SwissRoundCount, settings.PlayoffTeamCount, settings.ScoreKind, settings.SubmissionMinutes)
	return err
}

// CreateTemplateInTx creates a template with version 1 (check input beforehand with Validate)
// and returns its ID; ErrNameTaken for a duplicate name.
func (s *Store) CreateTemplateInTx(ctx context.Context, tx pgx.Tx, input TemplateInput, userID int64) (int64, error) {
	if err := lockTemplateNames(ctx, tx); err != nil {
		return 0, err
	}
	isTaken, err := isTemplateNameTaken(ctx, tx, input.Name, 0)
	if err != nil {
		return 0, err
	}
	if isTaken {
		return 0, ErrNameTaken
	}
	var templateID int64
	if err := tx.QueryRow(ctx, `INSERT INTO tournament_templates DEFAULT VALUES RETURNING id`).Scan(&templateID); err != nil {
		return 0, err
	}
	return templateID, insertVersion(ctx, tx, templateID, 1, input, userID)
}

// SaveTemplateVersionInTx creates a new version (number + 1) if something
// changed compared with the latest; isCreated reports whether that happened. loadedAt is created_at of the
// latest version as the caller loaded it. Of two simultaneous saves the second one waits for the table lock
// and then gets ErrTemplateChanged. Other errors: ErrTemplateNotFound, ErrNameTaken.
func (s *Store) SaveTemplateVersionInTx(ctx context.Context, tx pgx.Tx, templateID int64, loadedAt time.Time, input TemplateInput, userID int64) (isCreated bool, err error) {
	if err := lockTemplateNames(ctx, tx); err != nil {
		return false, err
	}
	latest, err := getLatestVersion(ctx, tx, templateID)
	if err != nil {
		return false, err
	}
	if !latest.CreatedAt.Equal(loadedAt) {
		return false, ErrTemplateChanged
	}
	if latest.Name == input.Name && latest.Rules == input.Rules &&
		latest.TeamSize == *input.TeamSize && latest.RoundMinutes == *input.RoundMinutes &&
		latest.FormatSettings == input.FormatSettings() {
		return false, nil
	}
	isTaken, err := isTemplateNameTaken(ctx, tx, input.Name, templateID)
	if err != nil {
		return false, err
	}
	if isTaken {
		return false, ErrNameTaken
	}
	return true, insertVersion(ctx, tx, templateID, latest.Version+1, input, userID)
}

// DeleteTemplateInTx deletes a template with all versions. ErrTemplateInUse
// if a tournament refers to a version; ErrTemplateNotFound.
//
// A used template is refused before the DELETE, not only by the foreign key: the DELETE holds
// the versions and then waits for the tournament, while a tournament that switches to a newer
// version of the same template holds itself and waits for that version – a deadlock. The
// foreign key (RESTRICT) remains for a tournament created in between.
func (s *Store) DeleteTemplateInTx(ctx context.Context, tx pgx.Tx, templateID int64) error {
	var isInUse bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tournaments t
		JOIN tournament_template_versions v ON v.id = t.template_version_id WHERE v.template_id = $1)`, templateID).Scan(&isInUse)
	if err != nil {
		return err
	}
	if isInUse {
		return ErrTemplateInUse
	}
	tag, err := tx.Exec(ctx, `DELETE FROM tournament_templates WHERE id = $1`, templateID)
	if database.IsForeignKeyViolation(err) {
		return ErrTemplateInUse
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrTemplateNotFound
	}
	return nil
}

// ListTournamentsOfTemplate returns the tournaments that refer to a version of the
// template (newest first), with event names.
func (s *Store) ListTournamentsOfTemplate(ctx context.Context, templateID int64) ([]TemplateTournament, error) {
	rows, err := s.db.Query(ctx, `SELECT `+tournamentColumns+`, e.name`+tournamentFrom+`
		JOIN events e ON e.id = t.event_id
		WHERE v.template_id = $1 ORDER BY t.starts_at DESC, t.id`, templateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var templateTournaments []TemplateTournament
	for rows.Next() {
		var templateTournament TemplateTournament
		targets := append(tournamentTargets(&templateTournament.Tournament), &templateTournament.EventName)
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		templateTournaments = append(templateTournaments, templateTournament)
	}
	return templateTournaments, rows.Err()
}
