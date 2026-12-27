// Database access for the sponsorship levels.

package sponsors

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"respawn/internal/database"
)

// ListLevels returns all sponsorship levels in their order – for the
// selection in the form.
func (s *Store) ListLevels(ctx context.Context) ([]Level, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name, position FROM sponsor_levels ORDER BY position, lower(name), id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Level])
}

// ListLevelsWithSponsorCounts returns all levels in their order
// (order, then name) including the number of their sponsors (active and inactive) –
// for the page Verwaltung → Sponsoren → Stufen.
func (s *Store) ListLevelsWithSponsorCounts(ctx context.Context) ([]LevelSummary, error) {
	rows, err := s.db.Query(ctx, `
		SELECT sponsor_levels.id, sponsor_levels.name, sponsor_levels.position, count(sponsors.id) AS sponsor_count
		FROM sponsor_levels LEFT JOIN sponsors ON sponsors.level_id = sponsor_levels.id
		GROUP BY sponsor_levels.id
		ORDER BY sponsor_levels.position, lower(sponsor_levels.name), sponsor_levels.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var levelSummaries []LevelSummary
	for rows.Next() {
		var summary LevelSummary
		if err := rows.Scan(&summary.ID, &summary.Name, &summary.Position, &summary.SponsorCount); err != nil {
			return nil, err
		}
		levelSummaries = append(levelSummaries, summary)
	}
	return levelSummaries, rows.Err()
}

// mapLevelWriteError translates a duplicate level name into ErrLevelNameTaken.
func mapLevelWriteError(err error) error {
	if database.IsUniqueViolation(err, "sponsor_levels_name_key") {
		return ErrLevelNameTaken
	}
	return err
}

// CreateLevel creates a level; ErrLevelNameTaken on a duplicate name.
func (s *Store) CreateLevel(ctx context.Context, input LevelInput) error {
	_, err := s.db.Exec(ctx, `INSERT INTO sponsor_levels (name, position) VALUES ($1, $2)`, input.Name, *input.Position)
	return mapLevelWriteError(err)
}

// UpdateLevel renames a level or changes its order; ErrLevelNotFound or ErrLevelNameTaken.
func (s *Store) UpdateLevel(ctx context.Context, id int64, input LevelInput) error {
	result, err := s.db.Exec(ctx, `UPDATE sponsor_levels SET name = $2, position = $3 WHERE id = $1`, id, input.Name, *input.Position)
	if err == nil && result.RowsAffected() == 0 {
		return ErrLevelNotFound
	}
	return mapLevelWriteError(err)
}

// DeleteLevel deletes a level; its sponsors remain and afterwards have
// no level anymore (ON DELETE SET NULL in migration 0013_sponsors).
// ErrLevelNotFound if the level does not exist.
func (s *Store) DeleteLevel(ctx context.Context, id int64) (Level, error) {
	var level Level
	err := s.db.QueryRow(ctx, `DELETE FROM sponsor_levels WHERE id = $1 RETURNING id, name, position`, id).
		Scan(&level.ID, &level.Name, &level.Position)
	if errors.Is(err, pgx.ErrNoRows) {
		return Level{}, ErrLevelNotFound
	}
	return level, err
}
