// Database access for sponsors; the levels are in store_levels.go.

package sponsors

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
	"respawn/internal/media"
	"respawn/web"
)

// Store encapsulates all SQL queries for sponsors.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// sponsorColumns are the columns that pgx reads into Sponsor by name.
// Logo as text (empty instead of NULL), name of the level via join.
const sponsorColumns = `sponsors.id, sponsors.name, info, street, postal_code, city, email, contact_person, phone,
	website_url, internal_notes, COALESCE(logo_media_id::text, '') AS logo_media_id, level_id,
	COALESCE(sponsor_levels.name, '') AS level_name, is_active, sponsors.created_at, updated_at`

// sponsorTables joins sponsors with their (optional) level.
const sponsorTables = `sponsors LEFT JOIN sponsor_levels ON sponsor_levels.id = sponsors.level_id`

// mapWriteError translates a duplicate name into ErrNameTaken and an
// unknown level into ErrLevelNotFound; other errors remain as they are.
func mapWriteError(err error) error {
	switch {
	case database.IsUniqueViolation(err, "sponsors_name_key"):
		return ErrNameTaken
	case database.IsForeignKeyViolation(err) && database.ViolatedConstraintName(err) == "sponsors_level_id_fkey":
		return ErrLevelNotFound
	}
	return err
}

// ListFilter selects the sponsors of the list: status (StatusActive,
// StatusInactive, StatusAll) and search by name, contact person and city.
type ListFilter struct {
	Status string
	Query  string
}

// ListSponsors returns the sponsors for the filter, sorted by level
// (order, without level last), then name.
func (s *Store) ListSponsors(ctx context.Context, filter ListFilter) ([]Sponsor, error) {
	pattern := database.SearchPattern(filter.Query)
	rows, err := s.db.Query(ctx, `
		SELECT `+sponsorColumns+` FROM `+sponsorTables+`
		WHERE ($1 = 'all' OR is_active = ($1 = 'active'))
		  AND ($2 = '' OR sponsors.name ILIKE $2 OR contact_person ILIKE $2 OR city ILIKE $2)
		ORDER BY sponsor_levels.position NULLS LAST, lower(sponsor_levels.name), lower(sponsors.name), sponsors.id`,
		filter.Status, pattern)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Sponsor])
}

// maxPublicSponsors caps the public sidebar, so a long list of sponsors can never
// blow up every page of the site.
const maxPublicSponsors = 100

// ListPublicSponsors returns the active sponsors for the sidebar of the public pages,
// in the order of ListSponsors (level order, without level last, then name).
//
// It selects only the three columns the public may see – name, website and logo. Contact
// person, email, phone, address, info text and internal notes are never read, so they
// cannot reach a public template (CLAUDE.md: templates only get what the viewer may see).
func (s *Store) ListPublicSponsors(ctx context.Context) ([]web.PublicSponsor, error) {
	rows, err := s.db.Query(ctx, `
		SELECT sponsors.name, sponsors.website_url, COALESCE(sponsors.logo_media_id::text, '')
		FROM `+sponsorTables+`
		WHERE sponsors.is_active
		ORDER BY sponsor_levels.position NULLS LAST, lower(sponsor_levels.name), lower(sponsors.name), sponsors.id
		LIMIT $1`, maxPublicSponsors)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var publicSponsors []web.PublicSponsor
	for rows.Next() {
		var sponsor web.PublicSponsor
		var logoMediaID string
		if err := rows.Scan(&sponsor.Name, &sponsor.WebsiteURL, &logoMediaID); err != nil {
			return nil, err
		}
		// The thumbnail (480 px) is sharp enough for the sidebar, also on high-resolution screens
		if logoMediaID != "" {
			sponsor.LogoURL = media.ThumbnailURL(logoMediaID)
		}
		publicSponsors = append(publicSponsors, sponsor)
	}
	return publicSponsors, rows.Err()
}

// GetSponsor returns a sponsor; ErrNotFound if it does not exist.
func (s *Store) GetSponsor(ctx context.Context, id int64) (Sponsor, error) {
	rows, err := s.db.Query(ctx, `SELECT `+sponsorColumns+` FROM `+sponsorTables+` WHERE sponsors.id = $1`, id)
	if err != nil {
		return Sponsor{}, err
	}
	sponsor, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Sponsor])
	if errors.Is(err, pgx.ErrNoRows) {
		return Sponsor{}, ErrNotFound
	}
	return sponsor, err
}

// CreateSponsorInTx creates a sponsor and returns its ID; ErrNameTaken or ErrLevelNotFound.
func (s *Store) CreateSponsorInTx(ctx context.Context, tx pgx.Tx, input SponsorInput) (sponsorID int64, err error) {
	err = tx.QueryRow(ctx, `
		INSERT INTO sponsors (name, level_id, is_active, website_url, info, street, postal_code, city,
			contact_person, email, phone, internal_notes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING id`, input.Name, input.LevelID, input.IsActive, input.WebsiteURL, input.Info, input.Street,
		input.PostalCode, input.City, input.ContactPerson, input.Email, input.Phone, input.InternalNotes).Scan(&sponsorID)
	return sponsorID, mapWriteError(err)
}

// LockInTx holds a sponsor until the end of the transaction and returns when its details were last saved;
// ErrNotFound if it does not exist (anymore).
func (s *Store) LockInTx(ctx context.Context, tx pgx.Tx, sponsorID int64) (updatedAt time.Time, err error) {
	err = tx.QueryRow(ctx, `SELECT updated_at FROM sponsors WHERE id = $1 FOR NO KEY UPDATE`, sponsorID).Scan(&updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, ErrNotFound
	}
	return updatedAt, err
}

// UpdateSponsorInTx saves the details of a locked sponsor, the logo remains; ErrNameTaken or ErrLevelNotFound.
func (s *Store) UpdateSponsorInTx(ctx context.Context, tx pgx.Tx, sponsorID int64, input SponsorInput) error {
	_, err := tx.Exec(ctx, `
		UPDATE sponsors SET name = $2, level_id = $3, is_active = $4, website_url = $5, info = $6, street = $7,
			postal_code = $8, city = $9, contact_person = $10, email = $11, phone = $12, internal_notes = $13,
			updated_at = now()
		WHERE id = $1`, sponsorID, input.Name, input.LevelID, input.IsActive, input.WebsiteURL, input.Info, input.Street,
		input.PostalCode, input.City, input.ContactPerson, input.Email, input.Phone, input.InternalNotes)
	return mapWriteError(err)
}

// SetLogoInTx sets the logo of a locked sponsor (empty = none). updated_at stays: it is the state of the form,
// which does not contain the logo.
func (s *Store) SetLogoInTx(ctx context.Context, tx pgx.Tx, sponsorID int64, mediaID string) error {
	_, err := tx.Exec(ctx, `UPDATE sponsors SET logo_media_id = NULLIF($2, '')::uuid WHERE id = $1`, sponsorID, mediaID)
	return err
}

// DeleteSponsorInTx deletes a sponsor; ErrNotFound if it does not exist (anymore).
func (s *Store) DeleteSponsorInTx(ctx context.Context, tx pgx.Tx, sponsorID int64) error {
	result, err := tx.Exec(ctx, `DELETE FROM sponsors WHERE id = $1`, sponsorID)
	if err == nil && result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// GetUsageInTx returns what a sponsor reports to the media library: its name and its images.
func (s *Store) GetUsageInTx(ctx context.Context, tx pgx.Tx, sponsorID int64) (name string, mediaIDs []string, err error) {
	var sponsor Sponsor
	err = tx.QueryRow(ctx, `SELECT name, info, COALESCE(logo_media_id::text, '') FROM sponsors WHERE id = $1`, sponsorID).
		Scan(&sponsor.Name, &sponsor.Info, &sponsor.LogoMediaID)
	return sponsor.Name, sponsor.MediaIDs(), err
}
