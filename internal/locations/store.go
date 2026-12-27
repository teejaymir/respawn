// Database access for locations and the events that refer to them. The seating plans are in store_seating_plans.go.

package locations

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"respawn/internal/database"
)

// Store encapsulates all SQL queries for locations and seating plans.
type Store struct {
	db *pgxpool.Pool
}

// NewStore creates a store on the shared connection pool.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// locationColumns are the columns that pgx reads into Location by name
// (db tags). The counts are added by a subquery.
const locationColumns = `id, name, street, postal_code, city, website_url, created_at, updated_at,
	(SELECT count(*) FROM seating_plans WHERE location_id = locations.id)::int AS seating_plan_count,
	(SELECT count(*) FROM events WHERE location_id = locations.id)::int AS event_count`

// mapUniqueViolation translates duplicate names (indexes from migration
// 0009_locations) into ErrNameTaken; other errors stay as they are.
func mapUniqueViolation(err error) error {
	if database.IsUniqueViolation(err, "") {
		switch database.ViolatedConstraintName(err) {
		case "locations_name_key", "seating_plans_name_key":
			return ErrNameTaken
		}
	}
	return err
}

// ---------- Locations ----------

// ListLocations returns all locations alphabetically with the number of seating plans and events.
func (s *Store) ListLocations(ctx context.Context) ([]Location, error) {
	rows, err := s.db.Query(ctx, `SELECT `+locationColumns+` FROM locations ORDER BY lower(name), id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[Location])
}

// GetLocation returns a location; ErrNotFound if it does not exist.
func (s *Store) GetLocation(ctx context.Context, id int64) (Location, error) {
	rows, err := s.db.Query(ctx, `SELECT `+locationColumns+` FROM locations WHERE id = $1`, id)
	if err != nil {
		return Location{}, err
	}
	location, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Location])
	if errors.Is(err, pgx.ErrNoRows) {
		return Location{}, ErrNotFound
	}
	return location, err
}

// CreateLocation creates a location; ErrNameTaken if the name is already used.
func (s *Store) CreateLocation(ctx context.Context, input LocationInput) (Location, error) {
	rows, err := s.db.Query(ctx, `
		INSERT INTO locations (name, street, postal_code, city, website_url) VALUES ($1, $2, $3, $4, $5)
		RETURNING `+locationColumns, input.Name, input.Street, input.PostalCode, input.City, input.WebsiteURL)
	if err != nil {
		return Location{}, err
	}
	location, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Location])
	if err != nil {
		return Location{}, mapUniqueViolation(err)
	}
	return location, nil
}

// UpdateLocation saves name, address and website of a location. loadedUpdatedAt is updated_at of the
// location as the form was loaded: if somebody has saved it since then, nothing is saved and ErrChanged
// comes back. Also ErrNotFound or ErrNameTaken.
func (s *Store) UpdateLocation(ctx context.Context, id int64, loadedUpdatedAt time.Time, input LocationInput) (Location, error) {
	rows, err := s.db.Query(ctx, `
		UPDATE locations SET name = $3, street = $4, postal_code = $5, city = $6, website_url = $7, updated_at = now()
		WHERE id = $1 AND updated_at = $2
		RETURNING `+locationColumns, id, loadedUpdatedAt, input.Name, input.Street, input.PostalCode, input.City, input.WebsiteURL)
	if err != nil {
		return Location{}, err
	}
	location, err := pgx.CollectOneRow(rows, pgx.RowToStructByName[Location])
	if errors.Is(err, pgx.ErrNoRows) {
		// Saved by somebody else or deleted: only a statement of its own can tell
		if _, err := s.GetLocation(ctx, id); err != nil {
			return Location{}, err
		}
		return Location{}, ErrChanged
	}
	if err != nil {
		return Location{}, mapUniqueViolation(err)
	}
	return location, nil
}

// DeleteLocation deletes a location including its seating plans (ON DELETE CASCADE).
// If an event refers to the location or one of its seating plans, the foreign key
// (RESTRICT) prevents the deletion – then ErrInUse. The database
// checks this in the same statement, so there is no gap between the check and the deletion.
//
// The events at the location are locked first, in ascending order: an event that changes to another
// seating plan of the location holds itself while it waits for that plan. The deletion would hold the
// plans and then wait for the event, because the foreign key asks for it. An event that comes to the
// location after the lock and changes its plan at that very moment is not covered; PostgreSQL then
// ends one of the two, and nothing is lost.
func (s *Store) DeleteLocation(ctx context.Context, id int64) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM events WHERE location_id = $1 ORDER BY id FOR KEY SHARE`, id); err != nil {
			return err
		}
		result, err := tx.Exec(ctx, `DELETE FROM locations WHERE id = $1`, id)
		if err == nil && result.RowsAffected() == 0 {
			return ErrNotFound
		}
		return err
	})
	if database.IsForeignKeyViolation(err) {
		return ErrInUse
	}
	return err
}

// ListEventsAtLocation returns the events that refer to a location,
// latest start first. Directly via SQL on events, without the package events
// (which imports locations – otherwise an import cycle).
func (s *Store) ListEventsAtLocation(ctx context.Context, locationID int64) ([]EventReference, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, name, starts_at FROM events
		WHERE location_id = $1
		ORDER BY starts_at DESC, id DESC`, locationID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[EventReference])
}

// ListLocationOptions returns all locations alphabetically, only ID and name –
// for the choice in the event form.
func (s *Store) ListLocationOptions(ctx context.Context) ([]Location, error) {
	rows, err := s.db.Query(ctx, `SELECT id, name FROM locations ORDER BY lower(name), id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByNameLax[Location])
}
